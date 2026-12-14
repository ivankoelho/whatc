package handlers_test

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/handlers"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zerodha/fastglue"
)

type sipEnv struct {
	t     *testing.T
	app   *handlers.App
	org   *models.Organization
	agent *models.User
}

func (e *sipEnv) user(perms ...string) *models.User {
	e.t.Helper()
	role := testutil.CreateTestRoleWithKeys(e.t, e.app.DB, e.org.ID, "sip-"+uuid.NewString(), perms)
	return testutil.CreateTestUser(e.t, e.app.DB, e.org.ID, testutil.WithRoleID(&role.ID))
}

func (e *sipEnv) extension(u *models.User) {
	e.t.Helper()
	require.NoError(e.t, e.app.DB.Create(&models.SIPExtension{
		OrganizationID: e.org.ID, UserID: u.ID,
		Username: "r" + uuid.NewString()[:8], Password: "x", Enabled: true,
	}).Error)
}

func newSIPEnv(t *testing.T) *sipEnv {
	t.Helper()
	app := newTestApp(t)
	e := &sipEnv{t: t, app: app, org: testutil.CreateTestOrganization(t, app.DB)}
	e.agent = e.user("sip_calls:read", "sip_calls:write")
	e.extension(e.agent)
	return e
}

// call runs a handler as the given user and returns the status code and the "data" object.
func (e *sipEnv) call(h func(*fastglue.Request) error, u *models.User, id string, body any) (int, map[string]any) {
	e.t.Helper()
	req := testutil.NewJSONRequest(e.t, body)
	testutil.SetAuthContext(req, e.org.ID, u.ID)
	if id != "" {
		testutil.SetPathParam(req, "id", id)
	}
	require.NoError(e.t, h(req))
	var out struct {
		Data map[string]any `json:"data"`
	}
	require.NoError(e.t, json.Unmarshal(testutil.GetResponseBody(req), &out))
	return testutil.GetResponseStatusCode(req), out.Data
}

func (e *sipEnv) start(u *models.User, direction string) string {
	e.t.Helper()
	code, data := e.call(e.app.CreateSIPCall, u, "", map[string]any{
		"client_call_ref": uuid.NewString(), "direction": direction, "phone": "73999990000",
	})
	require.Equal(e.t, 200, code)
	return data["id"].(string)
}

func (e *sipEnv) event(id string, body map[string]any) int {
	e.t.Helper()
	code, _ := e.call(e.app.UpdateSIPCall, e.agent, id, body)
	return code
}

func (e *sipEnv) row(id string) models.CallLog {
	e.t.Helper()
	var c models.CallLog
	require.NoError(e.t, e.app.DB.First(&c, "id = ?", id).Error)
	return c
}

// silence ages the last sign of life past the timeout and runs the reaper.
func (e *sipEnv) silence(id string) {
	e.t.Helper()
	require.NoError(e.t, e.app.DB.Model(&models.CallLog{}).Where("id = ?", id).
		Update("last_seen_at", time.Now().Add(-10*time.Minute)).Error)
	e.app.ReapSIPCalls(time.Now())
	require.Equal(e.t, models.CallOutcomeClientTimeout, e.row(id).OutcomeReason)
}

func TestSIPCall_CreateIsIdempotentPerAgent(t *testing.T) {
	e := newSIPEnv(t)
	other := e.user("sip_calls:read", "sip_calls:write")
	e.extension(other)
	body := map[string]any{"client_call_ref": uuid.NewString(), "direction": "outgoing", "phone": "73999990000", "provider_call_id": "leg"}

	_, first := e.call(e.app.CreateSIPCall, e.agent, "", body)
	_, again := e.call(e.app.CreateSIPCall, e.agent, "", body)
	code, theirs := e.call(e.app.CreateSIPCall, other, "", body)
	assert.Equal(t, first["id"], again["id"])
	assert.Equal(t, 200, code)
	assert.NotEqual(t, first["id"], theirs["id"], "never the record of another agent, even with the same refs")

	body["direction"] = "incoming"
	code, _ = e.call(e.app.CreateSIPCall, e.agent, "", body)
	assert.Equal(t, 422, code)

	c := e.row(first["id"].(string))
	assert.Equal(t, models.CallChannelSIP, c.Channel)
	assert.Empty(t, c.WhatsAppAccount)
	assert.Equal(t, uuid.Nil, c.ContactID)
}

func TestSIPCall_CreateValidation(t *testing.T) {
	e := newSIPEnv(t)
	contact := testutil.CreateTestContact(t, e.app.DB, e.org.ID)
	foreign := testutil.CreateTestContact(t, e.app.DB, testutil.CreateTestOrganization(t, e.app.DB).ID)
	body := func(k string, v any) map[string]any {
		b := map[string]any{"client_call_ref": uuid.NewString(), "direction": "outgoing", "phone": "7399"}
		b[k] = v
		return b
	}
	for name, c := range map[string]struct {
		body map[string]any
		code int
	}{
		"contact":         {body("contact_id", contact.ID), 200},
		"foreign contact": {body("contact_id", foreign.ID), 404},
		"phone":           {body("phone", "<script>"), 400},
		"no ref":          {body("client_call_ref", uuid.Nil), 400},
		"direction":       {body("direction", "sideways"), 400},
	} {
		code, _ := e.call(e.app.CreateSIPCall, e.agent, "", c.body)
		assert.Equal(t, c.code, code, name)
	}
	code, _ := e.call(e.app.CreateSIPCall, e.user("sip_calls:read", "sip_calls:write"), "", body("phone", "1"))
	assert.Equal(t, 409, code, "no extension")
}

func TestSIPCall_PermissionFollowsStoredDirection(t *testing.T) {
	e := newSIPEnv(t)
	receiver := e.user("sip_calls:read")
	e.extension(receiver)

	code, _ := e.call(e.app.CreateSIPCall, receiver, "", map[string]any{
		"client_call_ref": uuid.NewString(), "direction": "outgoing", "phone": "73"})
	assert.Equal(t, 403, code, "dialing needs write")
	in := e.start(receiver, "incoming")
	code, _ = e.call(e.app.UpdateSIPCall, receiver, in, map[string]any{"status": "answered"})
	assert.Equal(t, 200, code, "receiving does not")

	// An outgoing row owned by somebody who lost write: claiming "incoming" does not help.
	out := e.start(e.agent, "outgoing")
	require.NoError(t, e.app.DB.Model(&models.CallLog{}).Where("id = ?", out).Update("agent_id", receiver.ID).Error)
	code, _ = e.call(e.app.UpdateSIPCall, receiver, out, map[string]any{"status": "answered", "direction": "incoming"})
	assert.Equal(t, 403, code)
	code, _ = e.call(e.app.HeartbeatSIPCall, receiver, out, map[string]any{})
	assert.Equal(t, 403, code)

	mine := e.start(e.agent, "outgoing")
	assert.Equal(t, 422, e.event(mine, map[string]any{"status": "answered", "direction": "incoming"}))
	assert.Equal(t, models.CallStatusInitiating, e.row(mine).Status)
}

func TestSIPCall_OthersGet404(t *testing.T) {
	e := newSIPEnv(t)
	id := e.start(e.agent, "outgoing")

	code, _ := e.call(e.app.UpdateSIPCall, e.user("sip_calls:read", "sip_calls:write"), id, map[string]any{"status": "answered"})
	assert.Equal(t, 404, code, "another agent")

	foreign := &sipEnv{t: t, app: e.app, org: testutil.CreateTestOrganization(t, e.app.DB)}
	code, _ = foreign.call(e.app.HeartbeatSIPCall, foreign.user("sip_calls:read", "sip_calls:write"), id, map[string]any{})
	assert.Equal(t, 404, code, "another organization")

	require.NoError(t, e.app.DB.Model(&models.CallLog{}).Where("id = ?", id).Update("channel", "whatsapp").Error)
	assert.Equal(t, 404, e.event(id, map[string]any{"status": "answered"}), "a WhatsApp call is out of reach")
}

func TestSIPCall_StateMachine(t *testing.T) {
	e := newSIPEnv(t)
	type ev = map[string]any
	cancelled := ev{"status": "completed", "disconnected_by": "agent", "outcome_reason": "cancelled"}
	for name, c := range map[string]struct {
		direction string
		events    []ev
		want      models.CallStatus
		answered  bool
		known     bool
	}{
		"ringing then answered":         {"outgoing", []ev{{"status": "ringing"}, {"status": "answered"}, {"status": "completed"}}, "completed", true, true},
		"answered without ringing":      {"outgoing", []ev{{"status": "answered"}}, "answered", true, true},
		"agent cancels":                 {"outgoing", []ev{{"status": "ringing"}, cancelled}, "completed", false, true},
		"answer event lost":             {"outgoing", []ev{{"status": "completed"}}, "completed", false, false},
		"destination refuses":           {"outgoing", []ev{{"status": "rejected"}}, "rejected", false, true},
		"agent refuses":                 {"incoming", []ev{{"status": "rejected", "disconnected_by": "agent"}}, "rejected", false, true},
		"nobody answers":                {"incoming", []ev{{"status": "missed"}}, "missed", false, true},
		"busy":                          {"incoming", []ev{{"status": "missed", "outcome_reason": "busy"}}, "missed", false, true},
		"network error":                 {"outgoing", []ev{{"status": "answered"}, {"status": "failed"}}, "failed", true, true},
		"late events are ignored":       {"incoming", []ev{{"status": "missed"}, {"status": "answered"}, {"status": "completed"}}, "missed", false, true},
		"ringing after answered":        {"outgoing", []ev{{"status": "answered"}, {"status": "ringing"}, {"status": "missed"}}, "answered", true, true},
		"repeated event changes little": {"outgoing", []ev{{"status": "answered"}, {"status": "answered"}}, "answered", true, true},
	} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, e.app.DB.Unscoped().Where("agent_id = ?", e.agent.ID).Delete(&models.CallLog{}).Error) // not a leg of the previous case
			id := e.start(e.agent, c.direction)
			for _, b := range c.events {
				require.Equal(t, 200, e.event(id, b))
			}
			got := e.row(id)
			assert.Equal(t, c.want, got.Status)
			assert.Equal(t, c.answered, got.AnsweredAt != nil)
			assert.Equal(t, c.known, got.DurationKnown)
			assert.Equal(t, c.want == "answered", got.EndedAt == nil)
		})
	}

	id := e.start(e.agent, "outgoing")
	assert.Equal(t, 400, e.event(id, ev{"status": "transferring"}))
	assert.Equal(t, 400, e.event(id, ev{"status": "failed", "outcome_reason": "client_timeout"}), "only the server declares a timeout")
}

func TestSIPCall_DurationComesFromTheAnswer(t *testing.T) {
	e := newSIPEnv(t)
	id := e.start(e.agent, "outgoing")
	e.event(id, map[string]any{"status": "answered"})
	require.NoError(t, e.app.DB.Model(&models.CallLog{}).Where("id = ?", id).Update("answered_at", time.Now().Add(-90*time.Second)).Error)
	e.event(id, map[string]any{"status": "completed", "disconnected_by": "client"})
	assert.InDelta(t, 90, e.row(id).Duration, 2)
}

func TestSIPCall_ConcurrentEndingsKeepOne(t *testing.T) {
	e := newSIPEnv(t)
	id := e.start(e.agent, "incoming")
	var wg sync.WaitGroup
	for _, s := range []string{"missed", "rejected", "failed", "missed", "rejected"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := testutil.NewJSONRequest(t, map[string]any{"status": s, "error_message": s})
			testutil.SetAuthContext(req, e.org.ID, e.agent.ID)
			testutil.SetPathParam(req, "id", id)
			assert.NoError(t, e.app.UpdateSIPCall(req))
		}()
	}
	wg.Wait()
	got := e.row(id)
	assert.Equal(t, string(got.Status), got.ErrorMessage, "the winner's fields were not mixed with a loser's")
}

// The same extension connected in two browsers: the provider rings both.
func TestSIPCall_TwoBrowsersLeaveOneRecord(t *testing.T) {
	e := newSIPEnv(t)
	for name, c := range map[string]struct {
		first, second string // reported by browser A and then by browser B
		want          models.CallStatus
	}{
		"answered, then the other leg ends": {"answered", "missed", "answered"},
		"the other leg ends first":          {"missed", "answered", "answered"},
		"nobody answers":                    {"missed", "missed", "missed"},
		"refused in one":                    {"rejected", "missed", "rejected"},
	} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, e.app.DB.Unscoped().Where("agent_id = ?", e.agent.ID).Delete(&models.CallLog{}).Error)
			a, b := e.start(e.agent, "incoming"), e.start(e.agent, "incoming")
			require.Equal(t, 200, e.event(a, map[string]any{"status": c.first}))
			require.Equal(t, 200, e.event(b, map[string]any{"status": c.second}))
			var rows []models.CallLog
			require.NoError(t, e.app.DB.Where("agent_id = ?", e.agent.ID).Find(&rows).Error)
			require.Len(t, rows, 1)
			assert.Equal(t, c.want, rows[0].Status)
		})
	}

	// Two real calls from the same number are two records.
	require.NoError(t, e.app.DB.Unscoped().Where("agent_id = ?", e.agent.ID).Delete(&models.CallLog{}).Error)
	old := e.start(e.agent, "incoming")
	e.event(old, map[string]any{"status": "missed"})
	require.NoError(t, e.app.DB.Model(&models.CallLog{}).Where("id = ?", old).Update("started_at", time.Now().Add(-10*time.Second)).Error)
	e.event(e.start(e.agent, "incoming"), map[string]any{"status": "missed"})
	var n int64
	e.app.DB.Model(&models.CallLog{}).Where("agent_id = ?", e.agent.ID).Count(&n)
	assert.EqualValues(t, 2, n)
}

func TestSIPCall_TimeoutIsCorrectedPerEpisode(t *testing.T) {
	e := newSIPEnv(t)
	id := e.start(e.agent, "outgoing")
	e.event(id, map[string]any{"status": "answered"})

	e.silence(id)
	got := e.row(id)
	assert.Equal(t, models.CallStatusFailed, got.Status)
	assert.Equal(t, models.DisconnectedBySystem, got.DisconnectedBy)
	assert.False(t, got.DurationKnown)

	code, _ := e.call(e.app.HeartbeatSIPCall, e.agent, id, map[string]any{})
	require.Equal(t, 200, code)
	got = e.row(id)
	assert.Equal(t, models.CallStatusAnswered, got.Status)
	assert.Nil(t, got.EndedAt)
	assert.Empty(t, got.OutcomeReason)
	assert.Empty(t, got.DisconnectedBy)
	assert.True(t, got.DurationKnown)
	assert.Zero(t, e.app.ReapSIPCalls(time.Now()), "the heartbeat renewed the sign of life")

	e.silence(id)
	require.Equal(t, 200, e.event(id, map[string]any{"status": "completed", "disconnected_by": "client"}))
	got = e.row(id)
	assert.Equal(t, models.CallStatusCompleted, got.Status)
	assert.Len(t, got.Corrections, 2, "one per episode")

	// A late answer is accepted, but its start is a guess.
	id = e.start(e.agent, "outgoing")
	e.silence(id)
	e.event(id, map[string]any{"status": "answered"})
	got = e.row(id)
	assert.Equal(t, models.CallStatusAnswered, got.Status)
	assert.False(t, got.DurationKnown)
}

func TestSIPCall_ReaperLeavesHeartbeatAndWhatsAppAlone(t *testing.T) {
	e := newSIPEnv(t)
	id := e.start(e.agent, "outgoing")
	old := time.Now().Add(-10 * time.Minute)
	wa := models.CallLog{OrganizationID: e.org.ID, WhatsAppAccount: "acc", CallerPhone: "1", Status: models.CallStatusAnswered, LastSeenAt: &old}
	require.NoError(t, e.app.DB.Omit("ContactID").Create(&wa).Error)
	require.NoError(t, e.app.DB.Model(&models.CallLog{}).Where("id = ?", id).Update("last_seen_at", old).Error)

	// A heartbeat holds the row lock when the reaper arrives: the reaper must re-check after it.
	tx := e.app.DB.Begin()
	require.NoError(t, tx.Model(&models.CallLog{}).Where("id = ?", id).Update("last_seen_at", time.Now()).Error)
	done := make(chan struct{})
	go func() { e.app.ReapSIPCalls(time.Now()); close(done) }()
	time.Sleep(200 * time.Millisecond)
	require.NoError(t, tx.Commit().Error)
	<-done

	assert.Equal(t, models.CallStatusInitiating, e.row(id).Status)
	assert.Equal(t, models.CallStatusAnswered, e.row(wa.ID.String()).Status)
	assert.Equal(t, models.CallChannelWhatsApp, e.row(wa.ID.String()).Channel, "default channel")
}

func TestSIPExtension_PasswordIsWriteOnlyAndOwnersOnly(t *testing.T) {
	e := newSIPEnv(t)
	admin := e.user("sip_extensions:read", "sip_extensions:write", "sip_extensions:delete")
	owner := e.user("sip_calls:read")
	body := map[string]any{
		"user_id": owner.ID, "username": "1001", "password": "s3nha-Secreta", "enabled": true,
	}
	raw := func(h func(*fastglue.Request) error, u *models.User, id string, b any) (int, string, *fastglue.Request) {
		req := testutil.NewJSONRequest(t, b)
		testutil.SetAuthContext(req, e.org.ID, u.ID)
		testutil.SetPathParam(req, "id", id)
		require.NoError(t, h(req))
		return testutil.GetResponseStatusCode(req), string(testutil.GetResponseBody(req)), req
	}

	code, _, _ := raw(e.app.CreateSIPExtension, admin, "", body)
	require.Equal(t, 409, code, "the server comes first")
	server := map[string]any{"wss_url": "wss://pbx.example.com:8082", "domain": "pbx.example.com"}
	code, _, _ = raw(e.app.UpdateSIPServer, admin, "", server)
	require.Equal(t, 200, code)
	code, created, _ := raw(e.app.CreateSIPExtension, admin, "", body)
	require.Equal(t, 200, code, created)
	var ext models.SIPExtension
	require.NoError(t, e.app.DB.First(&ext, "user_id = ?", owner.ID).Error)
	assert.True(t, strings.HasPrefix(ext.Password, "enc:"))
	_, listed, _ := raw(e.app.ListSIPExtensions, admin, "", nil)
	for _, out := range []string{created, listed} {
		assert.NotContains(t, out, "s3nha-Secreta")
		assert.NotContains(t, out, "enc:")
		assert.NotContains(t, out, `"password"`)
	}

	code, config, req := raw(e.app.GetSIPConfig, owner, "", nil)
	assert.Equal(t, 200, code)
	assert.Contains(t, config, "s3nha-Secreta")
	assert.Contains(t, config, "wss://pbx.example.com:8082")
	assert.Contains(t, config, owner.FullName)
	assert.Equal(t, "no-store", string(req.RequestCtx.Response.Header.Peek("Cache-Control")))
	_, mine, _ := raw(e.app.GetSIPConfig, e.user("sip_calls:read"), "", nil)
	assert.Contains(t, mine, `"configured":false`)
	code, _, _ = raw(e.app.GetSIPConfig, admin, "", nil)
	assert.Equal(t, 403, code, "managing extensions does not reveal a password")

	// Without the password, only what cannot redirect it may change.
	delete(body, "password")
	code, _, _ = raw(e.app.UpdateSIPExtension, admin, ext.ID.String(), body)
	assert.Equal(t, 200, code)
	for k, v := range map[string]any{"user_id": admin.ID, "username": "9"} {
		b := map[string]any{}
		for bk, bv := range body {
			b[bk] = bv
		}
		b[k] = v
		code, _, _ = raw(e.app.UpdateSIPExtension, admin, ext.ID.String(), b)
		assert.Equal(t, 400, code, k)
	}
	_, config, _ = raw(e.app.GetSIPConfig, owner, "", nil)
	assert.Contains(t, config, "s3nha-Secreta", "the stored password survived")

	// Saving the same server keeps the passwords; pointing to another one erases them.
	code, _, _ = raw(e.app.UpdateSIPServer, admin, "", server)
	assert.Equal(t, 200, code)
	_, config, _ = raw(e.app.GetSIPConfig, owner, "", nil)
	assert.Contains(t, config, "s3nha-Secreta")
	server["wss_url"] = "wss://evil.example"
	_, out, _ := raw(e.app.UpdateSIPServer, admin, "", server)
	assert.Contains(t, out, `"passwords_erased":1`)
	_, config, _ = raw(e.app.GetSIPConfig, owner, "", nil)
	assert.Contains(t, config, `"configured":false`)
	_, listed, _ = raw(e.app.ListSIPExtensions, admin, "", nil)
	assert.Contains(t, listed, `"has_password":false`)

	body["password"] = "outra"
	code, _, _ = raw(e.app.UpdateSIPExtension, admin, ext.ID.String(), body)
	assert.Equal(t, 200, code)
	_, config, _ = raw(e.app.GetSIPConfig, owner, "", nil)
	assert.Contains(t, config, "outra")
	code, _, _ = raw(e.app.CreateSIPExtension, admin, "", body)
	assert.Equal(t, 409, code, "one extension per user")

	// The audit trail is written in the background.
	var logs []models.AuditLog
	require.Eventually(t, func() bool {
		logs = nil
		return e.app.DB.Where("resource_id = ?", ext.ID).Find(&logs).Error == nil && len(logs) >= 2
	}, 5*time.Second, 50*time.Millisecond)
	for _, l := range logs {
		j, err := json.Marshal(l.Changes)
		require.NoError(t, err)
		assert.NotContains(t, string(j), "s3nha-Secreta")
		assert.NotContains(t, string(j), "enc:")
	}

	foreign := &sipEnv{t: t, app: e.app, org: testutil.CreateTestOrganization(t, e.app.DB)}
	code, _ = foreign.call(e.app.DeleteSIPExtension, foreign.user("sip_extensions:delete"), ext.ID.String(), map[string]any{})
	assert.Equal(t, 404, code)
	code, _, _ = raw(e.app.DeleteSIPExtension, admin, ext.ID.String(), nil)
	assert.Equal(t, 200, code)
}

func TestSIPExtension_Validation(t *testing.T) {
	e := newSIPEnv(t)
	admin := e.user("sip_extensions:write")
	outsider := testutil.CreateTestUser(t, e.app.DB, testutil.CreateTestOrganization(t, e.app.DB).ID)
	for k, v := range map[string]any{"wss_url": "ws://pbx.example.com", "domain": "a b"} {
		body := map[string]any{"wss_url": "wss://pbx.example.com", "domain": "pbx.example.com"}
		body[k] = v
		code, _ := e.call(e.app.UpdateSIPServer, admin, "", body)
		assert.Equal(t, 400, code, k)
	}
	code, _ := e.call(e.app.UpdateSIPServer, e.agent, "", map[string]any{"wss_url": "wss://x.example", "domain": "x.example"})
	assert.Equal(t, 403, code)
	// Other settings of the organization survive.
	require.NoError(t, e.app.DB.Model(e.org).Update("settings", models.JSONB{"timezone": "America/Bahia"}).Error)
	code, _ = e.call(e.app.UpdateSIPServer, admin, "", map[string]any{"wss_url": "wss://pbx.example.com", "domain": "pbx.example.com"})
	assert.Equal(t, 200, code)
	var org models.Organization
	require.NoError(t, e.app.DB.First(&org, "id = ?", e.org.ID).Error)
	assert.Equal(t, "America/Bahia", org.Settings["timezone"])

	for k, v := range map[string]any{"username": "1001@x", "password": "", "user_id": outsider.ID} {
		body := map[string]any{"user_id": admin.ID, "username": "1", "password": "p", "enabled": true}
		body[k] = v
		code, _ := e.call(e.app.CreateSIPExtension, admin, "", body)
		assert.Equal(t, 400, code, k)
	}
	e.app.Config.App.EncryptionKey = ""
	code, _ = e.call(e.app.CreateSIPExtension, admin, "", map[string]any{
		"user_id": admin.ID, "username": "1", "password": "p", "enabled": true})
	assert.Equal(t, 422, code, "never stored in plain text")
}

func TestSIPContacts(t *testing.T) {
	e := newSIPEnv(t)
	unit := models.Unit{OrganizationID: e.org.ID, Name: "Loja Centro"}
	require.NoError(t, e.app.DB.Create(&unit).Error)
	place := func(u *models.User) { require.NoError(t, e.app.DB.Model(u).Update("unit_id", unit.ID).Error) }
	place(e.agent)

	neighbour, elsewhere, noExtension, inactive, off := e.user(), e.user(), e.user(), e.user(), e.user()
	place(neighbour)
	for _, u := range []*models.User{neighbour, elsewhere, inactive, off} {
		e.extension(u)
	}
	require.NoError(t, e.app.DB.Model(inactive).Update("is_active", false).Error)
	require.NoError(t, e.app.DB.Model(&models.SIPExtension{}).Where("user_id = ?", off.ID).Update("enabled", false).Error)
	foreign := &sipEnv{t: t, app: e.app, org: testutil.CreateTestOrganization(t, e.app.DB)}
	foreign.extension(foreign.user())

	code, data := e.call(e.app.ListSIPContacts, e.agent, "", nil)
	require.Equal(t, 200, code)
	assert.Equal(t, unit.ID.String(), data["unit_id"])
	got := map[string]any{}
	for _, c := range data["contacts"].([]any) {
		m := c.(map[string]any)
		got[m["user_id"].(string)] = m["unit"]
		assert.NotEmpty(t, m["extension"])
		assert.NotContains(t, m, "password")
	}
	assert.Equal(t, map[string]any{neighbour.ID.String(): "Loja Centro", elsewhere.ID.String(): ""}, got)
	assert.NotContains(t, got, noExtension.ID.String())

	code, _ = e.call(e.app.ListSIPContacts, e.user("chat:read"), "", nil)
	assert.Equal(t, 403, code)
}
