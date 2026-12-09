package handlers_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/valyala/fasthttp"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// Consolidation T7 (M3): PUT /api/crm/stages/:id changes only the fields it receives, in the database too, so two
// admins editing different fields of the same stage never undo each other. Same field: the last write wins, and
// both writes are in the audit.

type stageChange struct {
	Field string `json:"field"`
	Old   any    `json:"old_value"`
	New   any    `json:"new_value"`
}

func stageChanges(t *testing.T, logs []models.AuditLog) [][]stageChange {
	t.Helper()
	out := make([][]stageChange, len(logs))
	for i, l := range logs {
		raw, err := json.Marshal(l.Changes)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &out[i]))
	}
	return out
}

func (s *stageAPI) stage(t *testing.T, id uuid.UUID) models.CRMStage {
	t.Helper()
	var st models.CRMStage
	require.NoError(t, s.app.DB.First(&st, "id = ?", id).Error)
	return st
}

// auditLog is the stage's audit in write order.
func (s *stageAPI) auditLog(t *testing.T, id uuid.UUID) []models.AuditLog {
	t.Helper()
	var logs []models.AuditLog
	require.NoError(t, s.app.DB.Where("organization_id = ? AND resource_id = ?", s.org.ID, id).Order("created_at").Find(&logs).Error)
	return logs
}

func (s *stageAPI) put(t *testing.T, user *models.User, id uuid.UUID, body map[string]any) (int, models.CRMStage, string) {
	t.Helper()
	req := s.do(t, s.app.UpdateCRMStage, call{user: user, id: id.String(), body: body})
	var st models.CRMStage
	if status(req) == fasthttp.StatusOK {
		testutil.ParseEnvelopeResponse(t, req, &st)
	}
	return status(req), st, string(req.RequestCtx.Response.Body())
}

func (s *stageAPI) secondManager(t *testing.T) *models.User {
	t.Helper()
	role := testutil.CreateTestRoleWithKeys(t, s.app.DB, s.org.ID, "manager-b", []string{
		"sales_opportunities:read", "crm.stages:read", "crm.stages:write",
	})
	return testutil.CreateTestUser(t, s.app.DB, s.org.ID, testutil.WithRoleID(&role.ID))
}

// sqlCapture records every statement GORM runs.
type sqlCapture struct {
	logger.Interface
	mu   sync.Mutex
	sqls []string
}

func (c *sqlCapture) LogMode(logger.LogLevel) logger.Interface { return c }
func (c *sqlCapture) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	sql, _ := fc()
	c.mu.Lock()
	c.sqls = append(c.sqls, sql)
	c.mu.Unlock()
}

func (c *sqlCapture) updates() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, s := range c.sqls {
		if strings.HasPrefix(s, `UPDATE "crm_stages"`) {
			out = append(out, s)
		}
	}
	return out
}

func TestCRMStagePartial_OnlyTheFieldsSentChange(t *testing.T) {
	s := newStageAPI(t)
	id := s.stages[1].ID
	code, _, body := s.put(t, nil, id, map[string]any{"name": "Orçamento", "color": "#112233", "requires_direcionamento": true, "sla_days": 7})
	require.Equal(t, fasthttp.StatusOK, code, body)

	capture := &sqlCapture{Interface: logger.Discard}
	db := s.app.DB
	s.app.DB = db.Session(&gorm.Session{Logger: capture})
	code, got, body := s.put(t, nil, id, map[string]any{"name": "Proposta"})
	s.app.DB = db
	require.Equal(t, fasthttp.StatusOK, code, body)
	st := s.stage(t, id)
	assert.Equal(t, "Proposta", st.Name)
	assert.Equal(t, "#112233", st.Color, "color kept")
	assert.True(t, st.RequiresDirecionamento, "direcionamento kept")
	require.NotNil(t, st.SLADays, "SLA kept")
	assert.Equal(t, 7, *st.SLADays)
	assert.Equal(t, st.Name, got.Name, "the response is the stage as stored")
	require.NotNil(t, got.SLADays)
	assert.Equal(t, 7, *got.SLADays)
	ups := capture.updates()
	require.Len(t, ups, 1, "one UPDATE")
	t.Logf("UPDATE for {name}: %s", ups[0])
	assert.Contains(t, ups[0], `"name"=`)
	for _, col := range []string{`"color"`, `"requires_direcionamento"`, `"sla_days"`, `"position"`} {
		assert.NotContains(t, ups[0], col, "the UPDATE names only the column sent: %s", ups[0])
	}

	// sla_days: absent keeps, a number sets, null clears.
	code, _, _ = s.put(t, nil, id, map[string]any{"color": "#445566"})
	require.Equal(t, fasthttp.StatusOK, code)
	require.NotNil(t, s.stage(t, id).SLADays)
	code, _, _ = s.put(t, nil, id, map[string]any{"sla_days": 3})
	require.Equal(t, fasthttp.StatusOK, code)
	assert.Equal(t, 3, *s.stage(t, id).SLADays)
	code, _, _ = s.put(t, nil, id, map[string]any{"sla_days": nil})
	require.Equal(t, fasthttp.StatusOK, code)
	st = s.stage(t, id)
	assert.Nil(t, st.SLADays, "null clears the SLA")
	assert.Equal(t, "Proposta", st.Name)
	assert.Equal(t, "#445566", st.Color)
	assert.True(t, st.RequiresDirecionamento)
	code, _, _ = s.put(t, nil, id, map[string]any{"requires_direcionamento": false})
	require.Equal(t, fasthttp.StatusOK, code)
	assert.False(t, s.stage(t, id).RequiresDirecionamento)
}

func TestCRMStagePartial_ValidationsAndEmptyBody(t *testing.T) {
	s := newStageAPI(t)
	id := s.stages[1].ID
	before := s.stage(t, id)
	auditsBefore := len(s.auditLog(t, id))
	for _, c := range []struct {
		body map[string]any
		want int
	}{
		{map[string]any{}, fasthttp.StatusBadRequest},
		{map[string]any{"position": 0}, fasthttp.StatusBadRequest}, // no updatable field
		{map[string]any{"sla_days": 0}, fasthttp.StatusBadRequest},
		{map[string]any{"sla_days": -1}, fasthttp.StatusBadRequest},
		{map[string]any{"sla_days": 366}, fasthttp.StatusBadRequest},
		{map[string]any{"sla_days": "5"}, fasthttp.StatusBadRequest},
		{map[string]any{"name": "   "}, fasthttp.StatusBadRequest},
		{map[string]any{"name": strings.Repeat("a", 101)}, fasthttp.StatusBadRequest},
		{map[string]any{"name": nil}, fasthttp.StatusBadRequest},
		{map[string]any{"color": "red"}, fasthttp.StatusBadRequest},
		{map[string]any{"color": nil}, fasthttp.StatusBadRequest},
		{map[string]any{"requires_direcionamento": nil}, fasthttp.StatusBadRequest},
		{map[string]any{"name": "potencial"}, fasthttp.StatusConflict}, // another stage's name, any case
		{map[string]any{"name": "Fechamento", "sla_days": 0}, fasthttp.StatusBadRequest},
	} {
		code, _, body := s.put(t, nil, id, c.body)
		assert.Equal(t, c.want, code, "%v → %s", c.body, body)
	}
	after := s.stage(t, id)
	assert.Equal(t, before.Name, after.Name)
	assert.Equal(t, before.Color, after.Color)
	assert.Equal(t, before.SLADays, after.SLADays)
	assert.Len(t, s.auditLog(t, id), auditsBefore, "a refused update writes no audit")

	// The full body (what the UI sent before) still works.
	code, _, body := s.put(t, nil, id, map[string]any{"name": "Fechamento", "color": "#abcdef", "requires_direcionamento": false, "sla_days": nil})
	assert.Equal(t, fasthttp.StatusOK, code, body)
}

func TestCRMStagePartial_AuditHasOnlyWhatChanged(t *testing.T) {
	s := newStageAPI(t)
	id := s.stages[1].ID
	start := len(s.auditLog(t, id))
	cur := s.stage(t, id)
	code, _, _ := s.put(t, nil, id, map[string]any{"name": cur.Name, "sla_days": 4}) // name sent but unchanged
	require.Equal(t, fasthttp.StatusOK, code)
	logs := s.auditLog(t, id)[start:]
	require.Len(t, logs, 1)
	ch := stageChanges(t, logs)[0]
	require.Len(t, ch, 1, "%+v", ch)
	assert.Equal(t, "sla_days", ch[0].Field)
	assert.Nil(t, ch[0].Old)
	assert.EqualValues(t, 4, ch[0].New)

	code, _, _ = s.put(t, nil, id, map[string]any{"sla_days": 4, "color": cur.Color})
	require.Equal(t, fasthttp.StatusOK, code)
	assert.Len(t, s.auditLog(t, id), start+1, "nothing changed: no audit")

	code, _, _ = s.put(t, nil, id, map[string]any{"sla_days": nil})
	require.Equal(t, fasthttp.StatusOK, code)
	ch = stageChanges(t, s.auditLog(t, id)[start+1:])[0]
	require.Len(t, ch, 1)
	assert.Equal(t, "sla_days", ch[0].Field)
	assert.EqualValues(t, 4, ch[0].Old)
	assert.Nil(t, ch[0].New)
}

// The deterministic interleaving: admin A holds the stage row (an open transaction that changed sla_days) while
// admin B's {name} request arrives and waits on the lock. When A commits, B goes on: both values stay, and B's
// response already shows A's SLA.
func TestCRMStagePartial_WaitingWriterDoesNotUndoTheOther(t *testing.T) {
	s := newStageAPI(t)
	b := s.secondManager(t)
	id := s.stages[1].ID
	require.Nil(t, s.stage(t, id).SLADays)

	txA := s.app.DB.Begin()
	var locked models.CRMStage
	require.NoError(t, txA.Clauses(clause.Locking{Strength: "UPDATE"}).First(&locked, "id = ?", id).Error)
	require.NoError(t, txA.Model(&models.CRMStage{}).Where("id = ?", id).Update("sla_days", 9).Error)

	type result struct {
		code int
		st   models.CRMStage
		body string
	}
	done := make(chan result, 1)
	go func() {
		code, st, body := s.put(t, b, id, map[string]any{"name": "Proposta enviada"})
		done <- result{code, st, body}
	}()
	// B is really waiting on A's lock before A commits.
	require.Eventually(t, func() bool {
		var waiting int64
		s.app.DB.Raw(`SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND datname = current_database()`).Scan(&waiting)
		return waiting > 0
	}, 10*time.Second, 20*time.Millisecond, "B never waited on the stage lock")
	select {
	case r := <-done:
		t.Fatalf("B finished while A held the lock: %d %s", r.code, r.body)
	default:
	}
	require.NoError(t, txA.Commit().Error)

	r := <-done
	require.Equal(t, fasthttp.StatusOK, r.code, r.body)
	st := s.stage(t, id)
	assert.Equal(t, "Proposta enviada", st.Name, "B's name")
	require.NotNil(t, st.SLADays, "A's SLA survived B's update")
	assert.Equal(t, 9, *st.SLADays)
	require.NotNil(t, r.st.SLADays, "B's response shows what A saved")
	assert.Equal(t, 9, *r.st.SLADays)
	ch := stageChanges(t, s.auditLog(t, id))
	require.Len(t, ch, 1)
	require.Len(t, ch[0], 1, "B audits only its own field")
	assert.Equal(t, "name", ch[0][0].Field)
}

// Two (here three) admins at once on different fields of the same stage, 20 rounds: every value always stays, and
// each audit entry carries exactly its own field.
func TestCRMStagePartial_ConcurrentDifferentFieldsAllStay(t *testing.T) {
	s := newStageAPI(t)
	b := s.secondManager(t)
	c := s.secondManager(t)
	id := s.stages[1].ID
	for i := 0; i < 20; i++ {
		start := len(s.auditLog(t, id))
		sla := i + 1
		color := fmt.Sprintf("#0000%02x", i+1)
		dir := i%2 == 0
		bodies := []struct {
			user *models.User
			body map[string]any
		}{
			{s.manager, map[string]any{"sla_days": sla}},
			{b, map[string]any{"color": color}},
			{c, map[string]any{"requires_direcionamento": dir}},
		}
		gate := make(chan struct{})
		var wg sync.WaitGroup
		codes := make([]int, len(bodies))
		for j, x := range bodies {
			wg.Add(1)
			go func(j int, user *models.User, body map[string]any) {
				defer wg.Done()
				<-gate
				codes[j], _, _ = s.put(t, user, id, body)
			}(j, x.user, x.body)
		}
		close(gate)
		wg.Wait()
		require.Equal(t, []int{200, 200, 200}, codes, "round %d", i)
		st := s.stage(t, id)
		require.NotNil(t, st.SLADays, "round %d", i)
		assert.Equal(t, sla, *st.SLADays, "round %d: SLA", i)
		assert.Equal(t, color, st.Color, "round %d: color", i)
		assert.Equal(t, dir, st.RequiresDirecionamento, "round %d: direcionamento", i)

		fields := map[string]int{}
		for _, ch := range stageChanges(t, s.auditLog(t, id)[start:]) {
			require.Len(t, ch, 1, "round %d: one field per audit entry", i)
			fields[ch[0].Field]++
		}
		// Every round changes all three (the flag alternates, SLA and color are new), so each is audited once.
		assert.Equal(t, map[string]int{"sla_days": 1, "color": 1, "requires_direcionamento": 1}, fields, "round %d", i)
	}
}

// Same field at once: the last write wins, both writes are audited, and the audit chain matches the final value.
func TestCRMStagePartial_SameFieldLastWriteWins(t *testing.T) {
	s := newStageAPI(t)
	b := s.secondManager(t)
	id := s.stages[1].ID
	for i := 0; i < 10; i++ {
		start := len(s.auditLog(t, id))
		orig := s.stage(t, id).Name
		names := []string{fmt.Sprintf("Etapa A %d", i), fmt.Sprintf("Etapa B %d", i)}
		gate := make(chan struct{})
		var wg sync.WaitGroup
		for j, u := range []*models.User{s.manager, b} {
			wg.Add(1)
			go func(j int, u *models.User) {
				defer wg.Done()
				<-gate
				code, _, body := s.put(t, u, id, map[string]any{"name": names[j]})
				assert.Equal(t, fasthttp.StatusOK, code, body)
			}(j, u)
		}
		close(gate)
		wg.Wait()
		final := s.stage(t, id).Name
		require.Contains(t, names, final, "round %d", i)
		ch := stageChanges(t, s.auditLog(t, id)[start:])
		require.Len(t, ch, 2, "round %d: both writes audited", i)
		assert.Equal(t, orig, ch[0][0].Old, "round %d", i)
		assert.Equal(t, ch[0][0].New, ch[1][0].Old, "round %d: the second write saw the first", i)
		assert.Equal(t, final, ch[1][0].New, "round %d: the last audited value is the stored one", i)
	}
}
