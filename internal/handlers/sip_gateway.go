package handlers

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/fasthttp/websocket"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/shridarpatil/whatomate/internal/crypto"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/internal/push"
	"github.com/shridarpatil/whatomate/internal/verto"
)

const (
	sipLockTTL  = time.Minute
	sipPushTTL  = 30 * time.Second // longer than this and whoever called has given up
	sipLostCall = time.Minute      // a call survives this long without the connection that controls it
)

var (
	errSIPCallOver  = errors.New("the call is over")
	errSIPElsewhere = errors.New("answered on another device")

	// Same cleaning the browser does, so both legs of a call carry the same number.
	sipPhoneJunk = regexp.MustCompile(`[^0-9A-Za-z+*#._-]`)

	sipLockRenew   = redis.NewScript(`if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('PEXPIRE', KEYS[1], ARGV[2]) end return 0`)
	sipLockRelease = redis.NewScript(`if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('DEL', KEYS[1]) end return 0`)
)

func sipLockKey(ext uuid.UUID) string { return "sip:gateway:" + ext.String() }

// SIPGateway keeps registered the extensions of the users who have the Android app, so that a
// call can wake a phone whose app is closed. It relays the signalling; the voice goes straight
// from the phone to the provider.
//
// ponytail: the requests of the phone must reach the instance that holds the extension. With
// more than one API instance, route them by the Redis lock.
type SIPGateway struct {
	app    *App
	push   push.Sender
	dialer *websocket.Dialer // nil = verto.PublicDialer
	id     string            // who holds the Redis locks
	kick   chan struct{}

	mu    sync.Mutex
	lines map[uuid.UUID]*sipLine // by extension
}

// NewSIPGateway builds the gateway. dialer is nil outside tests.
func NewSIPGateway(a *App, sender push.Sender, dialer *websocket.Dialer) *SIPGateway {
	return &SIPGateway{app: a, push: sender, dialer: dialer, id: uuid.NewString(), kick: make(chan struct{}, 1), lines: map[uuid.UUID]*sipLine{}}
}

// Kick asks for an early Reconcile: a phone or an extension has changed. Safe on nil.
func (g *SIPGateway) Kick() {
	if g == nil {
		return
	}
	select {
	case g.kick <- struct{}{}:
	default:
	}
}

// Run keeps the gateway in step with the database until ctx ends, and then lets everything go.
func (g *SIPGateway) Run(ctx context.Context) {
	t := time.NewTicker(sipLockTTL / 3)
	defer t.Stop()
	for {
		g.Reconcile(ctx)
		select {
		case <-ctx.Done():
			g.Stop()
			return
		case <-t.C:
		case <-g.kick:
		}
	}
}

// Stop ends every registration.
func (g *SIPGateway) Stop() {
	g.mu.Lock()
	lines := g.lines
	g.lines = map[uuid.UUID]*sipLine{}
	g.mu.Unlock()
	for _, l := range lines {
		l.stop()
	}
}

type sipWanted struct {
	models.SIPExtension
	server sipServer
	name   string
}

func (w *sipWanted) account() string { // a change in any of these needs a new registration
	return w.server.WSSURL + "\n" + w.server.Domain + "\n" + w.Username + "\n" + w.Password + "\n" + w.UserID.String()
}

// wanted lists the extensions to hold: in use, of an active member who may use the phone and
// has the app on a phone that was seen while its login is still good.
func (g *SIPGateway) wanted() ([]sipWanted, error) {
	a := g.app
	var exts []models.SIPExtension
	if err := a.DB.Preload("User").
		Where("enabled AND password <> ''").
		Where("EXISTS (SELECT 1 FROM users u WHERE u.id = sip_extensions.user_id AND u.is_active AND u.deleted_at IS NULL)").
		Where("EXISTS (SELECT 1 FROM user_organizations uo WHERE uo.user_id = sip_extensions.user_id AND uo.organization_id = sip_extensions.organization_id AND uo.deleted_at IS NULL)").
		Where("EXISTS (SELECT 1 FROM sip_devices d WHERE d.user_id = sip_extensions.user_id AND d.organization_id = sip_extensions.organization_id AND d.deleted_at IS NULL AND d.last_seen_at > ?)", a.sipDeviceSince()).
		Find(&exts).Error; err != nil {
		return nil, err
	}
	servers := map[uuid.UUID]sipServer{}
	var out []sipWanted
	for _, e := range exts {
		server, ok := servers[e.OrganizationID]
		if !ok {
			var err error
			if server, err = a.loadSIPServer(e.OrganizationID); err != nil {
				return nil, err
			}
			servers[e.OrganizationID] = server
		}
		if server.WSSURL == "" || !a.HasPermission(e.UserID, models.ResourceSIPCalls, models.ActionRead, e.OrganizationID) {
			continue
		}
		w := sipWanted{SIPExtension: e, server: server}
		if e.User != nil {
			w.name = e.User.FullName
		}
		out = append(out, w)
	}
	return out, nil
}

// Reconcile starts and stops registrations, renews the locks and gives the calls in progress
// their proof of life.
func (g *SIPGateway) Reconcile(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	wanted, err := g.wanted()
	if err != nil { // a database hiccup must not drop the calls
		g.app.Log.Error("Softphone gateway: failed to load the extensions", "error", err)
		return
	}
	g.mu.Lock()
	gone := map[uuid.UUID]*sipLine{}
	for id, l := range g.lines {
		gone[id] = l
	}
	g.mu.Unlock()

	var missing []*sipWanted
	for i := range wanted {
		w := &wanted[i]
		line := gone[w.ID]
		if line != nil && line.account == w.account() {
			held, err := sipLockRenew.Run(ctx, g.app.Redis, []string{sipLockKey(w.ID)}, g.id, sipLockTTL.Milliseconds()).Int()
			if err != nil || held == 1 { // without Redis nobody else can take it either
				delete(gone, w.ID)
				line.heartbeat()
				continue
			}
		}
		missing = append(missing, w)
	}
	for id, l := range gone {
		g.mu.Lock()
		delete(g.lines, id)
		g.mu.Unlock()
		l.stop()
	}
	for _, w := range missing {
		won, err := g.app.Redis.SetNX(ctx, sipLockKey(w.ID), g.id, sipLockTTL).Result()
		if err != nil || !won { // another instance has it
			continue
		}
		password, err := crypto.Decrypt(w.Password, g.app.Config.App.EncryptionKey)
		if err != nil || crypto.IsEncrypted(password) {
			g.app.Log.Error("Softphone gateway: failed to decrypt the password (was app.encryption_key changed?)", "extension_id", w.ID)
			continue
		}
		g.start(w, password)
	}
}

func (g *SIPGateway) start(w *sipWanted, password string) {
	ctx, cancel := context.WithCancel(context.Background())
	l := &sipLine{
		g: g, account: w.account(), extID: w.ID, orgID: w.OrganizationID, userID: w.UserID,
		cancel: cancel, done: make(chan struct{}), pushes: make(chan sipPush, 32),
	}
	l.session = &verto.Session{
		Account: verto.Account{URL: w.server.WSSURL, Domain: w.server.Domain, Username: w.Username, Password: password, Name: w.name},
		Dialer:  g.dialer,
		Events:  verto.Events{Invite: l.invite, Bye: l.bye, Ready: l.ready, Down: l.down},
	}
	g.mu.Lock()
	g.lines[w.ID] = l
	g.mu.Unlock()
	go l.sendPushes()
	go func() {
		defer close(l.done)
		// A refused login leaves the line here, dead, so that nothing tries it again until the
		// extension or the server changes.
		if err := l.session.Run(ctx); errors.Is(err, verto.ErrRefused) {
			g.app.Log.Error("Softphone gateway: the provider refused the extension", "extension_id", w.ID)
		}
	}()
}

// lineOf returns the registration of a user, or nil.
func (g *SIPGateway) lineOf(orgID, userID uuid.UUID) *sipLine {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, l := range g.lines {
		if l.orgID == orgID && l.userID == userID {
			return l
		}
	}
	return nil
}

// sipLine is one registered extension and the call it has, if any.
type sipLine struct {
	g                    *SIPGateway
	account              string
	extID, orgID, userID uuid.UUID
	session              *verto.Session
	cancel               context.CancelFunc
	done                 chan struct{}
	pushes               chan sipPush

	mu      sync.Mutex
	call    *sipLeg
	stopped bool
}

type sipLeg struct {
	id, number, name, sdp string
	logID                 uuid.UUID
	device                uuid.UUID   // who took it; only that one may hang up
	answered              bool        // and the provider agreed
	lost                  *time.Timer // running while the connection is down
}

type sipPush struct {
	data   map[string]string
	except uuid.UUID
}

// ---- what the provider says ------------------------------------------------

func (l *sipLine) invite(id, number, name, sdp string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopped || (l.call != nil && l.call.id == id) {
		return
	}
	c := &sipLeg{id: id, number: number, name: name, sdp: sdp}
	if l.call != nil { // the same as the browser: one call at a time
		l.session.Bye(id, number, "USER_BUSY", 17)
		c.logID = l.record(id, number)
		l.log(c, sipCallEvent{Status: models.CallStatusMissed, OutcomeReason: models.CallOutcomeBusy, DisconnectedBy: models.DisconnectedBySystem})
		return
	}
	l.call = c
	l.notify(map[string]string{"type": "incoming_call", "call_id": id, "caller_number": number, "caller_name": name}, uuid.Nil)
	c.logID = l.record(id, number)
}

func (l *sipLine) bye(id, cause string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.call != nil && l.call.id == id {
		l.end(cause, models.DisconnectedByClient)
	}
}

// ready runs after each login: a call the provider did not keep is over.
func (l *sipLine) ready(kept []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.call == nil || l.call.lost == nil { // none, or it arrived through this connection
		return
	}
	if slices.Contains(kept, l.call.id) {
		l.call.lost.Stop()
		l.call.lost = nil
		return
	}
	l.end("CONNECTION_LOST", models.DisconnectedBySystem)
}

func (l *sipLine) down() {
	l.mu.Lock()
	defer l.mu.Unlock()
	c := l.call
	if c == nil || c.lost != nil {
		return
	}
	if !c.answered { // it cannot be answered any more
		l.end("CONNECTION_LOST", models.DisconnectedBySystem)
		return
	}
	// The voice does not depend on this connection: give it time to come back.
	c.lost = time.AfterFunc(sipLostCall, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.call == c && c.lost != nil {
			l.end("CONNECTION_LOST", models.DisconnectedBySystem)
		}
	})
}

// ---- what the phone asks ---------------------------------------------------

// offer returns the call to a device that may still answer it.
func (l *sipLine) offer(callID string, device uuid.UUID) (sipLeg, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case l.call == nil || l.call.id != callID:
		return sipLeg{}, errSIPCallOver
	case l.call.device != uuid.Nil && l.call.device != device:
		return sipLeg{}, errSIPElsewhere
	}
	return *l.call, nil
}

// answer gives the call to the first device that asks for it.
func (l *sipLine) answer(callID string, device uuid.UUID, sdp string) error {
	l.mu.Lock()
	c := l.call
	switch {
	case c == nil || c.id != callID:
		l.mu.Unlock()
		return errSIPCallOver
	case c.device == device && c.answered: // a repeated request
		l.mu.Unlock()
		return nil
	case c.device != uuid.Nil:
		l.mu.Unlock()
		return errSIPElsewhere
	}
	c.device = device
	l.mu.Unlock()

	err := l.session.Answer(c.id, c.number, sdp) // waits for the provider: not under the lock

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.call != c {
		return errSIPCallOver
	}
	if err != nil {
		l.session.Bye(c.id, c.number, "NORMAL_TEMPORARY_FAILURE", 41)
		l.end("ANSWER_FAILED", models.DisconnectedBySystem)
		return err
	}
	c.answered = true
	l.log(c, sipCallEvent{Status: models.CallStatusAnswered})
	l.notify(map[string]string{"type": "call_ended", "call_id": c.id, "reason": "answered_elsewhere"}, device)
	return nil
}

// hangup refuses a ringing call or ends the one this device has.
func (l *sipLine) hangup(callID string, device uuid.UUID) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	c := l.call
	if c == nil || c.id != callID {
		return nil // already over: what was asked for
	}
	if c.device != uuid.Nil && c.device != device {
		return errSIPElsewhere
	}
	cause, code := "CALL_REJECTED", 21
	if c.device != uuid.Nil {
		cause, code = "NORMAL_CLEARING", 16
	}
	l.session.Bye(c.id, c.number, cause, code)
	l.end(cause, models.DisconnectedByAgent)
	return nil
}

// ---- the call --------------------------------------------------------------

// end closes the call everywhere but at the provider. The lock must be held.
func (l *sipLine) end(cause string, by models.DisconnectedBy) {
	c := l.call
	l.call = nil
	if c.lost != nil {
		c.lost.Stop()
	}
	l.notify(map[string]string{"type": "call_ended", "call_id": c.id, "reason": "ended"}, uuid.Nil)
	ev := sipCallEvent{Status: models.CallStatusMissed, DisconnectedBy: by}
	switch {
	case c.answered:
		ev.Status = models.CallStatusCompleted
	case cause == "CALL_REJECTED" && by == models.DisconnectedByAgent:
		ev.Status = models.CallStatusRejected
	case cause == "ANSWER_FAILED":
		ev.Status = models.CallStatusFailed
	}
	if by == models.DisconnectedBySystem {
		ev.ErrorMessage = cause
	}
	l.log(c, ev)
}

func (l *sipLine) stop() {
	l.mu.Lock()
	l.stopped = true
	if c := l.call; c != nil {
		if c.answered {
			l.session.Bye(c.id, c.number, "NORMAL_CLEARING", 16)
		}
		l.end("CONNECTION_LOST", models.DisconnectedBySystem)
	}
	close(l.pushes)
	l.mu.Unlock()
	l.cancel()
	<-l.done
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := sipLockRelease.Run(ctx, l.g.app.Redis, []string{sipLockKey(l.extID)}, l.g.id).Err(); err != nil {
		l.g.app.Log.Warn("Softphone gateway: failed to release the lock", "error", err)
	}
}

// record opens the history row; the server writes it because no browser may be there to do it.
func (l *sipLine) record(callID, number string) uuid.UUID {
	phone := sipPhoneJunk.ReplaceAllString(number, "")
	if phone = phone[:min(len(phone), 50)]; phone == "" {
		phone = "anonymous"
	}
	now, ref := time.Now(), uuid.New()
	row := models.CallLog{
		OrganizationID: l.orgID, AgentID: &l.userID, Channel: models.CallChannelSIP,
		CallerPhone: phone, Direction: models.CallDirectionIncoming, Status: models.CallStatusRinging,
		ProviderCallID: callID[:min(len(callID), 255)], ClientCallRef: &ref,
		StartedAt: &now, LastSeenAt: &now, DurationKnown: true,
	}
	if err := l.g.app.DB.Omit("Contact", "Agent", "IVRFlow", "ContactID").Create(&row).Error; err != nil {
		l.g.app.Log.Error("Softphone gateway: failed to record the call", "error", err)
		return uuid.Nil
	}
	return row.ID
}

func (l *sipLine) log(c *sipLeg, ev sipCallEvent) {
	l.change(c, func(row *models.CallLog, now time.Time) bool { return applySIPEvent(row, ev, now) })
}

func (l *sipLine) change(c *sipLeg, change func(*models.CallLog, time.Time) bool) {
	if c.logID == uuid.Nil {
		return
	}
	_, _, _, err := l.g.app.saveSIPCall(l.orgID, l.userID, c.logID, func(row *models.CallLog, now time.Time) (bool, int, string) {
		return change(row, now), 0, ""
	})
	if err != nil {
		l.g.app.Log.Error("Softphone gateway: failed to update the call", "error", err)
	}
}

func (l *sipLine) heartbeat() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.call != nil {
		l.change(l.call, touchSIPCall)
	}
}

// ---- push ------------------------------------------------------------------

// notify queues a message for the phones of the user. The lock must be held.
func (l *sipLine) notify(data map[string]string, except uuid.UUID) {
	select {
	case l.pushes <- sipPush{data, except}:
	default:
		l.g.app.Log.Warn("Softphone gateway: push queue is full")
	}
}

// sendPushes sends in order: a phone must not be told that a call ended before it rings.
func (l *sipLine) sendPushes() {
	a := l.g.app
	for p := range l.pushes {
		var devices []models.SIPDevice
		if err := a.DB.Where("organization_id = ? AND user_id = ? AND id <> ? AND last_seen_at > ?", l.orgID, l.userID, p.except, a.sipDeviceSince()).
			Find(&devices).Error; err != nil {
			a.Log.Error("Softphone gateway: failed to load the devices", "error", err)
			continue
		}
		var wg sync.WaitGroup
		for _, d := range devices {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				err := l.g.push.Send(ctx, d.Token, p.data, sipPushTTL)
				if errors.Is(err, push.ErrUnregistered) {
					err = a.DB.Unscoped().Where("token = ?", d.Token).Delete(&models.SIPDevice{}).Error
					l.g.Kick()
				}
				if err != nil {
					a.Log.Error("Softphone gateway: push failed", "device_id", d.ID, "error", err)
				}
			}()
		}
		wg.Wait()
	}
}
