package handlers_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fasthttp/websocket"
	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/handlers"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/internal/push"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zerodha/fastglue"
)

type vertoMsg struct {
	ID     int            `json:"id"`
	Method string         `json:"method"`
	Params map[string]any `json:"params"`
}

// fakeProvider speaks enough Verto to register extensions, ring them and hear the answer.
type fakeProvider struct {
	t      *testing.T
	url    string
	logins chan string
	got    chan vertoMsg // what the server asks, but logins and keep-alives
	refuse string        // method answered with an error
	code   int

	mu   sync.Mutex
	ws   *websocket.Conn
	kept []string
}

func newFakeProvider(t *testing.T) *fakeProvider {
	p := &fakeProvider{t: t, logins: make(chan string, 16), got: make(chan vertoMsg, 16)}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close() //nolint:errcheck
		for {
			var m vertoMsg
			if ws.ReadJSON(&m) != nil {
				return
			}
			if m.Method == "" {
				continue
			}
			p.mu.Lock()
			if m.Method == p.refuse {
				_ = ws.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": p.code, "message": "no"}})
			} else {
				_ = ws.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{}})
			}
			if m.Method == "login" {
				p.ws = ws
				_ = ws.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "verto.clientReady", "params": map[string]any{"reattached_sessions": p.kept}})
			}
			p.mu.Unlock()
			if m.Method == "login" {
				p.logins <- m.Params["login"].(string)
			} else if m.Method != "echo" {
				p.got <- m
			}
		}
	}))
	t.Cleanup(srv.Close)
	p.url = "wss" + strings.TrimPrefix(srv.URL, "https")
	return p
}

func (p *fakeProvider) send(method string, params map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	require.NoError(p.t, p.ws.WriteJSON(map[string]any{"jsonrpc": "2.0", "id": 77, "method": method, "params": params}))
}

func (p *fakeProvider) ring(id string) {
	p.send("verto.invite", map[string]any{"callID": id, "sdp": "v=0 offer " + id, "caller_id_number": "7333330000", "caller_id_name": "Bia"})
}

func (p *fakeProvider) drop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	_ = p.ws.Close()
}

func next[T any](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(5 * time.Second):
		t.Fatal("nothing arrived")
		panic("unreachable")
	}
}

func quiet[T any](t *testing.T, c <-chan T) {
	t.Helper()
	select {
	case v := <-c:
		t.Fatalf("unexpected: %+v", v)
	case <-time.After(200 * time.Millisecond):
	}
}

type sentPush struct {
	token string
	data  map[string]string
}

type fakePush struct {
	sent chan sentPush
	gone string // token of an uninstalled app
}

func (f *fakePush) Send(_ context.Context, token string, data map[string]string, _ time.Duration) error {
	if token == f.gone {
		return push.ErrUnregistered
	}
	f.sent <- sentPush{token, data}
	return nil
}

type gatewayEnv struct {
	*sipEnv
	provider *fakeProvider
	push     *fakePush
	gw       *handlers.SIPGateway
}

func insecureDialer() *websocket.Dialer {
	return &websocket.Dialer{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}} //nolint:gosec // test server
}

func newGatewayEnv(t *testing.T) *gatewayEnv {
	e := &gatewayEnv{sipEnv: newSIPEnv(t), provider: newFakeProvider(t), push: &fakePush{sent: make(chan sentPush, 32)}}
	require.NoError(t, e.app.DB.Model(e.org).Update("settings", models.JSONB{"sip_wss_url": e.provider.url, "sip_domain": "pbx.test"}).Error)
	e.gw = handlers.NewSIPGateway(e.app, e.push, insecureDialer())
	e.app.SIPGateway = e.gw
	t.Cleanup(e.gw.Stop)
	return e
}

func (e *gatewayEnv) phone(u *models.User, token string) string {
	e.t.Helper()
	code, data := e.call(e.app.RegisterSIPDevice, u, "", map[string]any{"token": token, "name": "Moto"})
	require.Equal(e.t, 200, code)
	require.Equal(e.t, true, data["push_enabled"])
	return data["id"].(string)
}

// registered waits for the agent's extension to be held by the server.
func (e *gatewayEnv) registered() {
	e.t.Helper()
	e.gw.Reconcile(context.Background())
	next(e.t, e.provider.logins)
}

func (e *gatewayEnv) offer(u *models.User, call, device string) (int, map[string]any) {
	e.t.Helper()
	req := testutil.NewGETRequest(e.t)
	testutil.SetAuthContext(req, e.org.ID, u.ID)
	testutil.SetPathParam(req, "id", call)
	testutil.SetQueryParam(req, "device_id", device)
	require.NoError(e.t, e.app.GetSIPOffer(req))
	var out struct {
		Data map[string]any `json:"data"`
	}
	require.NoError(e.t, json.Unmarshal(testutil.GetResponseBody(req), &out))
	return testutil.GetResponseStatusCode(req), out.Data
}

func (e *gatewayEnv) answer(u *models.User, call, device string) int {
	e.t.Helper()
	code, _ := e.call(e.app.AnswerSIPOffer, u, call, map[string]any{"device_id": device, "sdp": "v=0 answer"})
	return code
}

func (e *gatewayEnv) hangup(u *models.User, call, device string) int {
	e.t.Helper()
	code, _ := e.call(e.app.HangupSIPOffer, u, call, map[string]any{"device_id": device})
	return code
}

// history waits for the only record of the agent to reach the status.
func (e *gatewayEnv) history(want models.CallStatus) models.CallLog {
	e.t.Helper()
	var rows []models.CallLog
	require.Eventually(e.t, func() bool {
		rows = nil
		return e.app.DB.Where("agent_id = ?", e.agent.ID).Find(&rows).Error == nil && len(rows) == 1 && rows[0].Status == want
	}, 5*time.Second, 20*time.Millisecond, "records: %+v", rows)
	return rows[0]
}

func TestSIPGateway_HoldsOnlyWhoHasThePhone(t *testing.T) {
	e := newGatewayEnv(t)
	ctx := context.Background()
	e.gw.Reconcile(ctx)
	quiet(t, e.provider.logins)

	id := e.phone(e.agent, "tok-"+uuid.NewString())
	e.registered()
	e.gw.Reconcile(ctx)
	quiet(t, e.provider.logins) // one registration is enough

	// Another instance of the server does not register the same extension.
	other := handlers.NewSIPGateway(e.app, e.push, insecureDialer())
	t.Cleanup(other.Stop)
	other.Reconcile(ctx)
	quiet(t, e.provider.logins)

	reaches := func() bool { // a call that is over, instead of an extension that is not there
		code, _ := e.call(e.app.HangupSIPOffer, e.agent, "x", map[string]any{"device_id": id})
		return code == 200
	}
	require.True(t, reaches())
	for name, c := range map[string]struct{ off, on func() error }{
		"inactive user": {
			func() error { return e.app.DB.Model(e.agent).Update("is_active", false).Error },
			func() error { return e.app.DB.Model(e.agent).Update("is_active", true).Error },
		},
		"disabled extension": {
			func() error {
				return e.app.DB.Model(&models.SIPExtension{}).Where("user_id = ?", e.agent.ID).Update("enabled", false).Error
			},
			func() error {
				return e.app.DB.Model(&models.SIPExtension{}).Where("user_id = ?", e.agent.ID).Update("enabled", true).Error
			},
		},
		"phone with an expired login": {
			func() error {
				return e.app.DB.Model(&models.SIPDevice{}).Where("id = ?", id).Update("last_seen_at", time.Now().Add(-8*24*time.Hour)).Error
			},
			func() error {
				return e.app.DB.Model(&models.SIPDevice{}).Where("id = ?", id).Update("last_seen_at", time.Now()).Error
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, c.off())
			e.gw.Reconcile(ctx)
			require.NoError(t, c.on())
			require.False(t, reaches())
			e.gw.Reconcile(ctx)
			next(t, e.provider.logins)
			require.True(t, reaches())
		})
	}

	code, _ := e.call(e.app.DeleteSIPDevice, e.agent, id, nil)
	require.Equal(t, 200, code)
	e.gw.Reconcile(ctx)
	other.Reconcile(ctx) // the lock was released, but nobody wants it
	quiet(t, e.provider.logins)
}

func TestSIPGateway_AnsweredByOnePhone(t *testing.T) {
	e := newGatewayEnv(t)
	tokA, tokB := "a-"+uuid.NewString(), "b-"+uuid.NewString()
	a, b := e.phone(e.agent, tokA), e.phone(e.agent, tokB)
	stranger := e.user("sip_calls:read")
	theirs := e.phone(stranger, "c-"+uuid.NewString())
	e.registered()

	// A browser of the same agent rings too.
	browser := func() string {
		_, data := e.call(e.app.CreateSIPCall, e.agent, "", map[string]any{"client_call_ref": uuid.NewString(), "direction": "incoming", "phone": "7333330000"})
		return data["id"].(string)
	}()
	e.provider.ring("c1")
	for range 2 {
		p := next(t, e.push.sent)
		assert.Equal(t, map[string]string{"type": "incoming_call", "call_id": "c1", "caller_number": "7333330000", "caller_name": "Bia"}, p.data, "no SDP and no credential in the push")
	}

	code, data := e.offer(e.agent, "c1", a)
	require.Equal(t, 200, code)
	assert.Equal(t, "v=0 offer c1", data["sdp"])
	code, _ = e.offer(e.agent, "other-call", a)
	assert.Equal(t, 404, code)
	code, _ = e.offer(stranger, "c1", theirs)
	assert.Equal(t, 404, code, "not the owner of the extension")
	assert.Equal(t, 403, e.answer(stranger, "c1", a), "not their phone")
	assert.Equal(t, 403, e.answer(e.user("chat:read"), "c1", a), "no permission")

	require.Equal(t, 200, e.answer(e.agent, "c1", a))
	m := next(t, e.provider.got)
	assert.Equal(t, "verto.answer", m.Method)
	assert.Equal(t, "v=0 answer", m.Params["sdp"])
	assert.Equal(t, "c1", m.Params["dialogParams"].(map[string]any)["callID"])
	stop := next(t, e.push.sent)
	assert.Equal(t, tokB, stop.token, "only the other phone stops ringing")
	assert.Equal(t, "answered_elsewhere", stop.data["reason"])

	assert.Equal(t, 200, e.answer(e.agent, "c1", a), "a repeated request is harmless")
	assert.Equal(t, 409, e.answer(e.agent, "c1", b))
	assert.Equal(t, 409, e.hangup(e.agent, "c1", b), "who lost the race must not end the call")
	code, _ = e.offer(e.agent, "c1", b)
	assert.Equal(t, 409, code)
	quiet(t, e.provider.got)

	require.Equal(t, 200, e.event(browser, map[string]any{"status": "missed"})) // the provider cancels that leg
	assert.NotNil(t, e.history(models.CallStatusAnswered).AnsweredAt)

	e.provider.send("verto.bye", map[string]any{"callID": "c1", "cause": "NORMAL_CLEARING"})
	assert.Equal(t, "ended", next(t, e.push.sent).data["reason"])
	assert.Equal(t, models.DisconnectedByClient, e.history(models.CallStatusCompleted).DisconnectedBy)
	assert.Equal(t, 404, e.answer(e.agent, "c1", a))
}

func TestSIPGateway_OnlyOneWinsTheRace(t *testing.T) {
	e := newGatewayEnv(t)
	devices := []string{e.phone(e.agent, uuid.NewString()), e.phone(e.agent, uuid.NewString()), e.phone(e.agent, uuid.NewString())}
	e.registered()
	e.provider.ring("c1")
	next(t, e.push.sent)
	codes := make(chan int, len(devices))
	for _, d := range devices {
		go func() { codes <- e.answer(e.agent, "c1", d) }()
	}
	count := map[int]int{}
	for range devices {
		count[next(t, codes)]++
	}
	assert.Equal(t, map[int]int{200: 1, 409: 2}, count)
	next(t, e.provider.got)
	quiet(t, e.provider.got)
	e.history(models.CallStatusAnswered)
}

func TestSIPGateway_Endings(t *testing.T) {
	for name, c := range map[string]struct {
		run    func(e *gatewayEnv, phone string)
		status models.CallStatus
		by     models.DisconnectedBy
	}{
		"refused on the phone": {func(e *gatewayEnv, phone string) {
			require.Equal(e.t, 200, e.hangup(e.agent, "c1", phone))
			m := next(e.t, e.provider.got)
			assert.Equal(e.t, "verto.bye", m.Method)
			assert.Equal(e.t, "CALL_REJECTED", m.Params["cause"])
		}, models.CallStatusRejected, models.DisconnectedByAgent},
		"ended on the phone": {func(e *gatewayEnv, phone string) {
			require.Equal(e.t, 200, e.answer(e.agent, "c1", phone))
			next(e.t, e.provider.got)
			require.Equal(e.t, 200, e.hangup(e.agent, "c1", phone))
			assert.Equal(e.t, "NORMAL_CLEARING", next(e.t, e.provider.got).Params["cause"])
		}, models.CallStatusCompleted, models.DisconnectedByAgent},
		"the caller gives up": {func(e *gatewayEnv, _ string) {
			e.provider.send("verto.bye", map[string]any{"callID": "c1", "cause": "ORIGINATOR_CANCEL"})
		}, models.CallStatusMissed, models.DisconnectedByClient},
		"the provider refuses the answer": {func(e *gatewayEnv, phone string) {
			e.provider.mu.Lock()
			e.provider.refuse, e.provider.code = "verto.answer", -32002
			e.provider.mu.Unlock()
			assert.Equal(e.t, 502, e.answer(e.agent, "c1", phone))
		}, models.CallStatusFailed, models.DisconnectedBySystem},
		"the connection drops while ringing": {func(e *gatewayEnv, _ string) {
			e.provider.drop()
		}, models.CallStatusMissed, models.DisconnectedBySystem},
		"the server stops during the call": {func(e *gatewayEnv, phone string) {
			require.Equal(e.t, 200, e.answer(e.agent, "c1", phone))
			next(e.t, e.provider.got)
			e.gw.Stop()
			assert.Equal(e.t, "verto.bye", next(e.t, e.provider.got).Method)
		}, models.CallStatusCompleted, models.DisconnectedBySystem},
	} {
		t.Run(name, func(t *testing.T) {
			e := newGatewayEnv(t)
			phone := e.phone(e.agent, uuid.NewString())
			e.registered()
			e.provider.ring("c1")
			assert.Equal(t, "incoming_call", next(t, e.push.sent).data["type"])
			c.run(e, phone)
			assert.Equal(t, "call_ended", next(t, e.push.sent).data["type"], "the phone stops ringing")
			assert.Equal(t, c.by, e.history(c.status).DisconnectedBy)
		})
	}
}

func TestSIPGateway_AnsweredCallSurvivesAReconnection(t *testing.T) {
	for _, kept := range []bool{true, false} {
		e := newGatewayEnv(t)
		phone := e.phone(e.agent, uuid.NewString())
		e.registered()
		e.provider.ring("c1")
		next(t, e.push.sent)
		require.Equal(t, 200, e.answer(e.agent, "c1", phone))
		next(t, e.provider.got)
		if kept {
			e.provider.mu.Lock()
			e.provider.kept = []string{"c1"}
			e.provider.mu.Unlock()
		}
		e.provider.drop()
		next(t, e.provider.logins)
		if !kept {
			e.history(models.CallStatusCompleted)
			continue
		}
		quiet(t, e.push.sent)
		e.history(models.CallStatusAnswered)
		require.Equal(t, 200, e.hangup(e.agent, "c1", phone))
		assert.Equal(t, "verto.bye", next(t, e.provider.got).Method)
	}
}

func TestSIPGateway_SecondCallGetsBusy(t *testing.T) {
	e := newGatewayEnv(t)
	phone := e.phone(e.agent, uuid.NewString())
	e.registered()
	e.provider.ring("c1")
	next(t, e.push.sent)
	require.Equal(t, 200, e.answer(e.agent, "c1", phone))
	next(t, e.provider.got)
	e.provider.ring("c2")
	m := next(t, e.provider.got)
	assert.Equal(t, "USER_BUSY", m.Params["cause"])
	assert.Equal(t, "c2", m.Params["dialogParams"].(map[string]any)["callID"])
	quiet(t, e.push.sent)
	require.Equal(t, 200, e.hangup(e.agent, "c1", phone), "the first call is untouched")
}

func TestSIPGateway_RefusedLoginWaitsForAChange(t *testing.T) {
	e := newGatewayEnv(t)
	e.provider.mu.Lock()
	e.provider.refuse, e.provider.code = "login", -32001
	e.provider.mu.Unlock()
	e.phone(e.agent, uuid.NewString())
	e.registered()
	e.gw.Reconcile(context.Background())
	quiet(t, e.provider.logins) // insisting would get the address blocked

	e.provider.mu.Lock()
	e.provider.refuse = ""
	e.provider.mu.Unlock()
	require.NoError(t, e.app.DB.Model(&models.SIPExtension{}).Where("user_id = ?", e.agent.ID).Update("password", "new").Error)
	e.registered()
}

func TestSIPDevice_Lifecycle(t *testing.T) {
	e := newGatewayEnv(t)
	count := func(u *models.User) (n int64) {
		require.NoError(t, e.app.DB.Model(&models.SIPDevice{}).Where("user_id = ?", u.ID).Count(&n).Error)
		return n
	}
	other := e.user("sip_calls:read")
	token := uuid.NewString()
	first := e.phone(e.agent, token)
	assert.Equal(t, first, e.phone(e.agent, token), "opening the app again keeps the phone")
	e.phone(other, token)
	assert.Zero(t, count(e.agent), "the phone belongs to who logged in last")
	assert.EqualValues(t, 1, count(other))

	mine := e.phone(e.agent, uuid.NewString())
	code, _ := e.call(e.app.DeleteSIPDevice, other, mine, nil)
	assert.Equal(t, 404, code)
	for range 7 {
		e.phone(e.agent, uuid.NewString())
	}
	assert.EqualValues(t, 5, count(e.agent))

	code, _ = e.call(e.app.RegisterSIPDevice, e.agent, "", map[string]any{"token": " "})
	assert.Equal(t, 400, code)
	code, _ = e.call(e.app.RegisterSIPDevice, e.user("chat:read"), "", map[string]any{"token": "x"})
	assert.Equal(t, 403, code)

	// An uninstalled app is forgotten at the first push.
	require.NoError(t, e.app.DB.Unscoped().Where("user_id = ?", e.agent.ID).Delete(&models.SIPDevice{}).Error)
	e.push.gone = token
	e.extension(other)
	e.registered()
	e.provider.ring("c1")
	require.Eventually(t, func() bool { return count(other) == 0 }, 5*time.Second, 20*time.Millisecond)
}

func TestSIPDevice_LogoutStopsTheRinging(t *testing.T) {
	e := newGatewayEnv(t)
	email := uuid.NewString() + "@example.com"
	u := testutil.CreateTestUser(t, e.app.DB, e.org.ID, testutil.WithEmail(email), testutil.WithPassword("pw-12345"), testutil.WithRoleID(e.agent.RoleID))
	login := func() map[string]string {
		req := testutil.NewJSONRequest(t, map[string]string{"email": email, "password": "pw-12345"})
		require.NoError(t, e.app.Login(req))
		return map[string]string{"whm_sid": testutil.GetResponseCookie(req, "whm_sid"), "whm_access": testutil.GetResponseCookie(req, "whm_access")}
	}
	with := func(cookies map[string]string, body any) *fastglue.Request {
		req := testutil.NewJSONRequest(t, body)
		testutil.SetAuthContext(req, e.org.ID, u.ID)
		for k, v := range cookies {
			req.RequestCtx.Request.Header.SetCookie(k, v)
		}
		return req
	}
	phone, tablet := login(), login()
	for name, c := range map[string]map[string]string{"phone": phone, "tablet": tablet} {
		require.NoError(t, e.app.RegisterSIPDevice(with(c, map[string]any{"token": uuid.NewString(), "name": name})))
	}
	require.NoError(t, e.app.Logout(with(phone, map[string]any{})))
	var left []models.SIPDevice
	require.NoError(t, e.app.DB.Where("user_id = ?", u.ID).Find(&left).Error)
	require.Len(t, left, 1, "only the device that logged out")
	assert.Equal(t, "tablet", left[0].Name)
}
