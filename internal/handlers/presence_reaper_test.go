package handlers_test

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/assignment"
	"github.com/shridarpatil/whatomate/internal/handlers"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/test/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakePresence is a mutable connectivity source standing in for the hub.
// Agents are connected unless a test marks them offline, so leftovers from
// other tests sharing the database are never swept by accident.
type fakePresence struct {
	mu      sync.Mutex
	offline map[uuid.UUID]bool
}

func newFakePresence() *fakePresence { return &fakePresence{offline: map[uuid.UUID]bool{}} }
func (f *fakePresence) set(id uuid.UUID, online bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.offline[id] = !online
}
func (f *fakePresence) is(_, id uuid.UUID) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.offline[id]
}

func assignedTo(t *testing.T, app *handlers.App, id uuid.UUID) *uuid.UUID {
	t.Helper()
	var tr models.AgentTransfer
	require.NoError(t, app.DB.First(&tr, "id = ?", id).Error)
	return tr.AgentID
}

// waitingTransfer is an active attendance of the agent in which the customer is
// waiting for a reply (their message is the last one): the only kind the offline
// release moves.
func waitingTransfer(t *testing.T, app *handlers.App, orgID uuid.UUID, accountName string, agentID uuid.UUID) *models.AgentTransfer {
	t.Helper()
	contact := testutil.CreateTestContact(t, app.DB, orgID)
	createTestMessage(t, app, orgID, contact.ID, models.DirectionIncoming, time.Now().Add(-time.Minute))
	return createTestTransfer(t, app, orgID, contact.ID, accountName, models.TransferStatusActive, &agentID)
}

// quietTransfer is an active attendance in which the agent replied last: the
// agent is the one waiting for the customer.
func quietTransfer(t *testing.T, app *handlers.App, orgID uuid.UUID, accountName string, agentID uuid.UUID) *models.AgentTransfer {
	t.Helper()
	contact := testutil.CreateTestContact(t, app.DB, orgID)
	createTestMessage(t, app, orgID, contact.ID, models.DirectionIncoming, time.Now().Add(-10*time.Minute))
	reply := createTestMessage(t, app, orgID, contact.ID, models.DirectionOutgoing, time.Now().Add(-5*time.Minute))
	require.NoError(t, app.DB.Model(&models.Message{}).Where("id = ?", reply.ID).Update("sent_by_user_id", agentID).Error)
	return createTestTransfer(t, app, orgID, contact.ID, accountName, models.TransferStatusActive, &agentID)
}

// queueTeam puts the agent in a team whose attendances wait in the queue for whoever
// picks them (manual strategy), with a colleague online to pick them: the only
// situation in which the offline release returns an attendance to the queue.
func queueTeam(t *testing.T, app *handlers.App, orgID, agentID uuid.UUID) *models.Team {
	t.Helper()
	if app.Assigner == nil {
		app.Assigner = assignment.New(app.DB, app.Redis, app.Log)
	}
	team := createTestTeam(t, app, orgID, agentID, createTestAgent(t, app, orgID).ID)
	require.NoError(t, app.DB.Model(team).Update("assignment_strategy", models.AssignmentStrategyManual).Error)
	return team
}

func TestPresenceReaper_ReleasesOnlyAfterGracePeriod(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	account := testutil.CreateTestWhatsAppAccount(t, app.DB, org.ID)
	agent := createTestAgent(t, app, org.ID)
	queueTeam(t, app, org.ID, agent.ID)
	tr := waitingTransfer(t, app, org.ID, account.Name, agent.ID)

	presence := newFakePresence()
	presence.set(agent.ID, false) // not connected
	reaper := handlers.NewPresenceReaper(app, 60*time.Second, time.Second)
	reaper.SetConnectedForTest(presence.is)

	t0 := time.Now()
	assert.Zero(t, reaper.Sweep(t0), "first sighting only starts the clock")
	assert.NotNil(t, assignedTo(t, app, tr.ID))

	assert.Zero(t, reaper.Sweep(t0.Add(59*time.Second)), "still inside the grace period")
	assert.NotNil(t, assignedTo(t, app, tr.ID))

	assert.Equal(t, 1, reaper.Sweep(t0.Add(61*time.Second)), "grace expired: released")
	assert.Nil(t, assignedTo(t, app, tr.ID))
}

func TestPresenceReaper_ReconnectWithinGraceKeepsAssignmentsAndRestartsClock(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	account := testutil.CreateTestWhatsAppAccount(t, app.DB, org.ID)
	agent := createTestAgent(t, app, org.ID)
	queueTeam(t, app, org.ID, agent.ID)
	tr := waitingTransfer(t, app, org.ID, account.Name, agent.ID)

	presence := newFakePresence()
	presence.set(agent.ID, false)
	reaper := handlers.NewPresenceReaper(app, 60*time.Second, time.Second)
	reaper.SetConnectedForTest(presence.is)

	t0 := time.Now()
	reaper.Sweep(t0) // disconnected, clock starts

	presence.set(agent.ID, true) // refresh finished
	assert.Zero(t, reaper.Sweep(t0.Add(30*time.Second)))
	assert.NotNil(t, assignedTo(t, app, tr.ID), "reconnect inside the window preserves the assignment")

	// Drops again later: the clock must restart, not inherit the old one.
	presence.set(agent.ID, false)
	assert.Zero(t, reaper.Sweep(t0.Add(70*time.Second)), "old disconnect time must not carry over")
	assert.Zero(t, reaper.Sweep(t0.Add(100*time.Second)))
	assert.NotNil(t, assignedTo(t, app, tr.ID))
	assert.Equal(t, 1, reaper.Sweep(t0.Add(131*time.Second)))
	assert.Nil(t, assignedTo(t, app, tr.ID))
}

func TestPresenceReaper_NeverTouchesConnectedAgentsOrOtherAgentsTransfers(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	account := testutil.CreateTestWhatsAppAccount(t, app.DB, org.ID)
	gone, here := createTestAgent(t, app, org.ID), createTestAgent(t, app, org.ID)
	queueTeam(t, app, org.ID, gone.ID)
	goneTr := waitingTransfer(t, app, org.ID, account.Name, gone.ID)
	hereTr := waitingTransfer(t, app, org.ID, account.Name, here.ID)

	presence := newFakePresence()
	presence.set(gone.ID, false)
	reaper := handlers.NewPresenceReaper(app, 60*time.Second, time.Second)
	reaper.SetConnectedForTest(presence.is)

	t0 := time.Now()
	reaper.Sweep(t0)
	assert.Equal(t, 1, reaper.Sweep(t0.Add(2*time.Minute)))

	assert.Nil(t, assignedTo(t, app, goneTr.ID))
	got := assignedTo(t, app, hereTr.ID)
	require.NotNil(t, got)
	assert.Equal(t, here.ID, *got)
}

func TestPresenceReaper_SecondSweepDoesNotReturnTheSameTransferAgain(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	account := testutil.CreateTestWhatsAppAccount(t, app.DB, org.ID)
	agent := createTestAgent(t, app, org.ID)
	queueTeam(t, app, org.ID, agent.ID)
	waitingTransfer(t, app, org.ID, account.Name, agent.ID)

	presence := newFakePresence()
	presence.set(agent.ID, false)
	reaper := handlers.NewPresenceReaper(app, 60*time.Second, time.Second)
	reaper.SetConnectedForTest(presence.is)

	t0 := time.Now()
	reaper.Sweep(t0)
	assert.Equal(t, 1, reaper.Sweep(t0.Add(61*time.Second)))
	assert.Zero(t, reaper.Sweep(t0.Add(120*time.Second)), "already released: nothing left to return")
}

func TestReturnAgentTransfersToQueue_IsIdempotentUnderConcurrency(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	account := testutil.CreateTestWhatsAppAccount(t, app.DB, org.ID)
	agent := createTestAgent(t, app, org.ID)
	const transfers = 5
	for range transfers {
		waitingTransfer(t, app, org.ID, account.Name, agent.ID)
	}

	var total atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 6 { // overlapping runs: sweep + toggle + another instance
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			total.Add(int32(app.ReturnAgentTransfersToQueue(agent.ID, org.ID)))
		}()
	}
	close(start)
	wg.Wait()

	assert.EqualValues(t, transfers, total.Load(), "each transfer is returned exactly once across all runs")
	var still int64
	app.DB.Model(&models.AgentTransfer{}).Where("agent_id = ?", agent.ID).Count(&still)
	assert.Zero(t, still)
}

func TestPresenceReaper_OnPresenceChangeTracksClock(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	account := testutil.CreateTestWhatsAppAccount(t, app.DB, org.ID)
	agent := createTestAgent(t, app, org.ID)
	queueTeam(t, app, org.ID, agent.ID)
	tr := waitingTransfer(t, app, org.ID, account.Name, agent.ID)

	presence := newFakePresence()
	presence.set(agent.ID, false)
	reaper := handlers.NewPresenceReaper(app, 60*time.Second, time.Second)
	reaper.SetConnectedForTest(presence.is)

	reaper.OnPresenceChange(org.ID, agent.ID, false) // hub: last tab closed
	// A sweep long after the disconnect releases without needing a prior sighting.
	assert.Equal(t, 1, reaper.Sweep(time.Now().Add(61*time.Second)))
	assert.Nil(t, assignedTo(t, app, tr.ID))

	// Reconnect event clears the clock for the next assignment.
	tr2 := waitingTransfer(t, app, org.ID, account.Name, agent.ID)
	presence.set(agent.ID, false)
	reaper.OnPresenceChange(org.ID, agent.ID, false)
	presence.set(agent.ID, true)
	reaper.OnPresenceChange(org.ID, agent.ID, true)
	assert.Zero(t, reaper.Sweep(time.Now().Add(5*time.Minute)))
	assert.NotNil(t, assignedTo(t, app, tr2.ID))
}

func TestPresenceReaper_GraceIsConfigurablePerOrganization(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	account := testutil.CreateTestWhatsAppAccount(t, app.DB, org.ID)
	agent := createTestAgent(t, app, org.ID)
	queueTeam(t, app, org.ID, agent.ID)
	tr := waitingTransfer(t, app, org.ID, account.Name, agent.ID)
	require.NoError(t, app.DB.Create(&models.ChatbotSettings{
		BaseModel:       models.BaseModel{ID: uuid.New()},
		OrganizationID:  org.ID,
		AgentAssignment: models.AgentAssignmentConfig{OfflineReleaseAfterMins: 5},
	}).Error)

	presence := newFakePresence()
	presence.set(agent.ID, false)
	reaper := handlers.NewPresenceReaper(app, 60*time.Second, time.Second)
	reaper.SetConnectedForTest(presence.is)

	t0 := time.Now()
	reaper.Sweep(t0)
	assert.Zero(t, reaper.Sweep(t0.Add(4*time.Minute)), "inside the configured 5 minutes")
	assert.NotNil(t, assignedTo(t, app, tr.ID))
	assert.Equal(t, 1, reaper.Sweep(t0.Add(6*time.Minute)))
	assert.Nil(t, assignedTo(t, app, tr.ID))
}

func TestPresenceReaper_TeamlessAttendanceStaysVisibleToTheAgentsTeam(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	account := testutil.CreateTestWhatsAppAccount(t, app.DB, org.ID)
	agent := createTestAgent(t, app, org.ID)
	team := queueTeam(t, app, org.ID, agent.ID)
	tr := waitingTransfer(t, app, org.ID, account.Name, agent.ID)
	require.Nil(t, tr.TeamID)

	presence := newFakePresence()
	presence.set(agent.ID, false)
	reaper := handlers.NewPresenceReaper(app, 60*time.Second, time.Second)
	reaper.SetConnectedForTest(presence.is)
	t0 := time.Now()
	reaper.Sweep(t0)
	require.Equal(t, 1, reaper.Sweep(t0.Add(2*time.Minute)))

	var got models.AgentTransfer
	require.NoError(t, app.DB.First(&got, "id = ?", tr.ID).Error)
	assert.Nil(t, got.AgentID)
	require.NotNil(t, got.TeamID, "a team-less queue entry would be invisible to everyone")
	assert.Equal(t, team.ID, *got.TeamID)
}

// The heart of the redesign: a disconnected seller loses only the conversations in
// which a customer is waiting; the ones where the seller waits for the customer stay,
// and so does the carteira.
func TestPresenceReaper_OnlyWaitingCustomersLeaveAndTheCarteiraStays(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	account := testutil.CreateTestWhatsAppAccount(t, app.DB, org.ID)
	agent := createTestAgent(t, app, org.ID)
	queueTeam(t, app, org.ID, agent.ID)
	waiting := waitingTransfer(t, app, org.ID, account.Name, agent.ID)
	quiet := quietTransfer(t, app, org.ID, account.Name, agent.ID)
	require.NoError(t, app.DB.Model(&models.Contact{}).Where("id = ?", waiting.ContactID).Update("assigned_user_id", agent.ID).Error)

	presence := newFakePresence()
	presence.set(agent.ID, false)
	reaper := handlers.NewPresenceReaper(app, 60*time.Second, time.Second)
	reaper.SetConnectedForTest(presence.is)

	t0 := time.Now()
	reaper.Sweep(t0)
	assert.Equal(t, 1, reaper.Sweep(t0.Add(2*time.Minute)), "only the waiting customer moves")
	assert.Nil(t, assignedTo(t, app, waiting.ID))
	kept := assignedTo(t, app, quiet.ID)
	require.NotNil(t, kept, "the seller is waiting for this customer: it stays with them")
	assert.Equal(t, agent.ID, *kept)

	var c models.Contact
	require.NoError(t, app.DB.First(&c, "id = ?", waiting.ContactID).Error)
	require.NotNil(t, c.AssignedUserID, "the carteira is never cleared by a disconnection")
	assert.Equal(t, agent.ID, *c.AssignedUserID)

	var audit models.AgentTransferAssignment
	require.NoError(t, app.DB.Where("transfer_id = ?", waiting.ID).Order("occurred_at DESC").First(&audit).Error)
	assert.Equal(t, "returned_offline", audit.Reason)

	// The customer of the quiet conversation writes while the seller is still gone:
	// the next sweep hands it over too, the clock was not reset.
	createTestMessage(t, app, org.ID, quiet.ContactID, models.DirectionIncoming, time.Now())
	assert.Equal(t, 1, reaper.Sweep(t0.Add(3*time.Minute)))
	assert.Nil(t, assignedTo(t, app, quiet.ID))
}

func TestPresenceReaper_OrganizationCanTurnTheOfflineReleaseOff(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	account := testutil.CreateTestWhatsAppAccount(t, app.DB, org.ID)
	agent := createTestAgent(t, app, org.ID)
	queueTeam(t, app, org.ID, agent.ID)
	tr := waitingTransfer(t, app, org.ID, account.Name, agent.ID)
	s := models.ChatbotSettings{BaseModel: models.BaseModel{ID: uuid.New()}, OrganizationID: org.ID,
		AgentAssignment: models.AgentAssignmentConfig{OfflineReleaseAfterMins: 1, OfflineReleaseEnabled: true}}
	require.NoError(t, app.DB.Create(&s).Error)
	require.NoError(t, app.DB.Model(&models.ChatbotSettings{}).Where("id = ?", s.ID).Update("offline_release_enabled", false).Error)

	presence := newFakePresence()
	presence.set(agent.ID, false)
	reaper := handlers.NewPresenceReaper(app, 60*time.Second, time.Second)
	reaper.SetConnectedForTest(presence.is)

	t0 := time.Now()
	reaper.Sweep(t0)
	assert.Zero(t, reaper.Sweep(t0.Add(48*time.Hour)), "switched off: a disconnection never takes a conversation")
	assert.NotNil(t, assignedTo(t, app, tr.ID))
}

// With business hours on, the night does not count: a seller who leaves at the end
// of the day finds the conversations still theirs in the morning, and has the whole
// grace after opening to log in.
func TestPresenceReaper_OnlyBusinessHoursCount(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	account := testutil.CreateTestWhatsAppAccount(t, app.DB, org.ID)
	agent := createTestAgent(t, app, org.ID)
	queueTeam(t, app, org.ID, agent.ID)
	tr := waitingTransfer(t, app, org.ID, account.Name, agent.ID)

	hours := models.JSONBArray{}
	for d := 0; d < 7; d++ {
		hours = append(hours, map[string]any{"day": float64(d), "enabled": true, "start_time": "08:00", "end_time": "18:00"})
	}
	require.NoError(t, app.DB.Create(&models.ChatbotSettings{
		BaseModel:       models.BaseModel{ID: uuid.New()},
		OrganizationID:  org.ID,
		BusinessHours:   models.BusinessHoursConfig{Enabled: true, Hours: hours},
		AgentAssignment: models.AgentAssignmentConfig{OfflineReleaseAfterMins: 60, OfflineReleaseEnabled: true},
	}).Error)

	presence := newFakePresence()
	presence.set(agent.ID, false)
	reaper := handlers.NewPresenceReaper(app, 60*time.Second, time.Second)
	reaper.SetConnectedForTest(presence.is)

	now := time.Now()
	evening := time.Date(now.Year(), now.Month(), now.Day(), 17, 50, 0, 0, now.Location())
	reaper.Sweep(evening) // left 10 minutes before closing
	assert.Zero(t, reaper.Sweep(evening.Add(4*time.Hour)), "closed: nothing is released at night")
	morning := evening.Add(14*time.Hour + 10*time.Minute) // next day 08:00
	assert.Zero(t, reaper.Sweep(morning.Add(30*time.Minute)), "10 min yesterday + 30 min today: inside the grace")
	assert.NotNil(t, assignedTo(t, app, tr.ID))
	assert.Equal(t, 1, reaper.Sweep(morning.Add(51*time.Minute)), "10 + 51 open minutes: past the hour")
	assert.Nil(t, assignedTo(t, app, tr.ID))
}

// The disconnect clock comes from the persisted presence log, so a restart (a fresh
// reaper with an empty memory) does not reset it.
func TestPresenceReaper_ClockSurvivesARestart(t *testing.T) {
	app := newTestApp(t)
	org := testutil.CreateTestOrganization(t, app.DB)
	account := testutil.CreateTestWhatsAppAccount(t, app.DB, org.ID)
	agent := createTestAgent(t, app, org.ID)
	queueTeam(t, app, org.ID, agent.ID)
	tr := waitingTransfer(t, app, org.ID, account.Name, agent.ID)
	require.NoError(t, app.DB.Create(&models.AgentPresenceLog{
		OrganizationID: org.ID, UserID: agent.ID, State: models.AgentStateOffline,
		StartedAt: time.Now().Add(-30 * time.Minute),
	}).Error)

	presence := newFakePresence()
	presence.set(agent.ID, false)
	reaper := handlers.NewPresenceReaper(app, 10*time.Minute, time.Second)
	reaper.SetConnectedForTest(presence.is)

	assert.Equal(t, 1, reaper.Sweep(time.Now()), "offline for 30 min per the log: past a 10 min grace on the first sweep")
	assert.Nil(t, assignedTo(t, app, tr.ID))
}

// teamSweep is an agent disconnected past the grace with a waiting customer, in a
// round robin team with one colleague whose connection the test controls.
type teamSweep struct {
	app            *handlers.App
	org            *models.Organization
	agent, mate    *models.User
	transfer       *models.AgentTransfer
	presence       *fakePresence
	sweepPastGrace func() int
}

func newTeamSweep(t *testing.T, inTeam bool) *teamSweep {
	t.Helper()
	app := newTestApp(t)
	presence := newFakePresence()
	app.Assigner = assignment.New(app.DB, app.Redis, app.Log)
	app.Assigner.SetPresence(presence.is)
	org := testutil.CreateTestOrganization(t, app.DB)
	account := testutil.CreateTestWhatsAppAccount(t, app.DB, org.ID)
	agent, mate := createTestAgent(t, app, org.ID), createTestAgent(t, app, org.ID)
	tr := waitingTransfer(t, app, org.ID, account.Name, agent.ID)
	if inTeam {
		team := createTestTeam(t, app, org.ID, agent.ID, mate.ID)
		require.NoError(t, app.DB.Model(tr).Update("team_id", team.ID).Error)
	}
	presence.set(agent.ID, false)
	presence.set(mate.ID, false)

	reaper := handlers.NewPresenceReaper(app, 60*time.Second, time.Second)
	at := time.Now()
	reaper.Sweep(at)
	return &teamSweep{app: app, org: org, agent: agent, mate: mate, transfer: tr, presence: presence,
		sweepPastGrace: func() int {
			at = at.Add(2 * time.Minute)
			return reaper.Sweep(at)
		}}
}

func (s *teamSweep) audits(t *testing.T) int64 {
	t.Helper()
	var n int64
	require.NoError(t, s.app.DB.Model(&models.AgentTransferAssignment{}).Where("transfer_id = ?", s.transfer.ID).Count(&n).Error)
	return n
}

// With no colleague to take over, the queue would only strip the customer of the one
// seller who answers them: the attendance stays, and moves as soon as someone connects.
func TestPresenceReaper_KeepsTheAttendanceUntilAColleagueIsOnline(t *testing.T) {
	s := newTeamSweep(t, true)

	assert.Zero(t, s.sweepPastGrace(), "nobody to take over: nothing moves")
	assert.Zero(t, s.sweepPastGrace())
	got := assignedTo(t, s.app, s.transfer.ID)
	require.NotNil(t, got, "the attendance must not go to a queue nobody is watching")
	assert.Equal(t, s.agent.ID, *got)
	assert.Zero(t, s.audits(t), "keeping the attendance is not an event")

	s.presence.set(s.mate.ID, true)
	assert.Equal(t, 1, s.sweepPastGrace(), "a colleague connected: handed over on the next sweep")
	got = assignedTo(t, s.app, s.transfer.ID)
	require.NotNil(t, got)
	assert.Equal(t, s.mate.ID, *got)
	assert.NotNil(t, distributionAudit(t, s.app, s.transfer.ID, "reassigned_offline"))
}

// A colleague who is connected but marked away cannot receive it either.
func TestPresenceReaper_AwayColleagueDoesNotCount(t *testing.T) {
	s := newTeamSweep(t, true)
	s.presence.set(s.mate.ID, true)
	require.NoError(t, s.app.DB.Model(&models.User{}).Where("id = ?", s.mate.ID).Update("is_available", false).Error)

	assert.Zero(t, s.sweepPastGrace())
	got := assignedTo(t, s.app, s.transfer.ID)
	require.NotNil(t, got)
	assert.Equal(t, s.agent.ID, *got)
}

// An agent who belongs to no team has no colleagues: the attendance stays with them.
func TestPresenceReaper_AgentWithoutTeamKeepsTheAttendance(t *testing.T) {
	s := newTeamSweep(t, false)
	s.presence.set(s.mate.ID, true)

	assert.Zero(t, s.sweepPastGrace())
	got := assignedTo(t, s.app, s.transfer.ID)
	require.NotNil(t, got)
	assert.Equal(t, s.agent.ID, *got)
}

// In a manual team the queue is how colleagues receive attendances, so it is used,
// but only while someone is online to pick from it.
func TestPresenceReaper_ManualTeamUsesTheQueueOnlyWithAColleagueOnline(t *testing.T) {
	s := newTeamSweep(t, true)
	require.NoError(t, s.app.DB.Model(&models.Team{}).Where("organization_id = ?", s.org.ID).
		Update("assignment_strategy", models.AssignmentStrategyManual).Error)
	var tr models.AgentTransfer
	require.NoError(t, s.app.DB.First(&tr, "id = ?", s.transfer.ID).Error)
	s.app.Assigner.InvalidateTeamCache(*tr.TeamID)

	assert.Zero(t, s.sweepPastGrace())
	assert.NotNil(t, assignedTo(t, s.app, s.transfer.ID))

	s.presence.set(s.mate.ID, true)
	assert.Equal(t, 1, s.sweepPastGrace())
	assert.Nil(t, assignedTo(t, s.app, s.transfer.ID))
	assert.NotNil(t, distributionAudit(t, s.app, s.transfer.ID, "returned_offline"))
}
