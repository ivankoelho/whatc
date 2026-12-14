package handlers

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/businesshours"
	"github.com/shridarpatil/whatomate/internal/models"
)

// DefaultPresenceGrace is how long an agent may stay disconnected before the
// attendances assigned to them go back to the queue. Long enough to survive a
// page refresh, a network blip or a reconnect; short enough that a closed
// laptop does not hold customers hostage.
const DefaultPresenceGrace = 60 * time.Second

// OfflineReleasePolicy decides when an agent who stays disconnected loses the
// attendances in which the customer is waiting for them. It is deliberately
// separate from how away is handled (the manual toggle, with its own tolerance).
//
// What it releases is decided elsewhere (Sweep): never the attendances in which the
// agent is the one waiting for the customer, and never the contact's carteira. This
// type only answers "has this agent been gone long enough".
type OfflineReleasePolicy struct {
	Grace time.Duration
	// Disabled is the organization's "never release on disconnection" (offline_release_enabled off).
	Disabled bool
	// HoursEnabled and Hours are the organization's business hours. When enabled, only the
	// disconnected time that falls inside them counts towards the grace, and nothing is
	// released while closed: an agent who leaves at the end of the day keeps their
	// conversations overnight and has the whole grace again once the store opens.
	HoursEnabled bool
	Hours        models.JSONBArray
}

// ShouldRelease reports whether an agent disconnected for this long, counted in wall
// time, loses their waiting attendances.
func (p OfflineReleasePolicy) ShouldRelease(disconnectedFor time.Duration) bool {
	return !p.Disabled && disconnectedFor >= p.Grace
}

// ShouldReleaseSince is ShouldRelease for an agent disconnected since the given instant,
// counting only business hours when the organization uses them.
func (p OfflineReleasePolicy) ShouldReleaseSince(since, now time.Time) bool {
	if p.Disabled {
		return false
	}
	if !p.HoursEnabled {
		return p.ShouldRelease(now.Sub(since))
	}
	if !businesshours.Within(p.Hours, now) {
		return false
	}
	return businesshours.OpenDuration(p.Hours, since, now) >= p.Grace
}

// Bounds of the organization's offline grace, in minutes (Settings > Chatbot > Agents).
const (
	minOfflineReleaseMins = 1
	maxOfflineReleaseMins = 1440
)

// policyFor is the release policy of one organization: its configured switch, grace and
// business hours, or the reaper's default when it has no settings row yet.
func (r *PresenceReaper) policyFor(orgID uuid.UUID) OfflineReleasePolicy {
	s, err := r.app.getChatbotSettingsCached(orgID, "")
	if err != nil || s == nil {
		return r.policy
	}
	p := r.policy
	if s.AgentAssignment.OfflineReleaseAfterMins >= minOfflineReleaseMins {
		p.Grace = time.Duration(s.AgentAssignment.OfflineReleaseAfterMins) * time.Minute
	}
	p.Disabled = !s.AgentAssignment.OfflineReleaseEnabled
	p.HoursEnabled = s.BusinessHours.Enabled
	p.Hours = s.BusinessHours.Hours
	return p
}

type agentKey struct{ org, user uuid.UUID }

// PresenceReaper hands over, once an agent has been disconnected for longer than
// the organization's grace, the attendances in which a customer is waiting for
// them.
//
// Disconnected agents stop being eligible for NEW distribution immediately
// (see assignment.IsAgentEligible); the reaper only decides what happens to
// ATTENDANCES ALREADY ASSIGNED to them. Reconnecting keeps everything. Past the
// grace, only the attendances in which the customer is waiting are handed to the
// team's distribution, and only while a colleague is online to take them (a team
// with manual distribution receives them in its queue). Everything else stays with
// the agent, and the contact's carteira is never cleared, so a seller who closes the
// laptop does not come back to an empty list. If a customer writes later, or a
// colleague connects later, the next sweep hands that attendance over then.
//
// It works by periodic sweep rather than per-event timers so it also covers a
// server restart. The disconnect clock is seeded from the persisted presence log
// (offlineSince), so a restart neither resets it nor makes everybody look
// disconnected since the same instant.
type PresenceReaper struct {
	app    *App
	policy OfflineReleasePolicy
	every  time.Duration

	// isConnected is injectable for tests; defaults to the Assigner rule.
	isConnected func(orgID, userID uuid.UUID) bool

	mu           sync.Mutex
	disconnected map[agentKey]time.Time // when we first saw the agent disconnected
	stopCh       chan struct{}
}

func NewPresenceReaper(app *App, grace, every time.Duration) *PresenceReaper {
	r := &PresenceReaper{
		app:          app,
		policy:       OfflineReleasePolicy{Grace: grace},
		every:        every,
		disconnected: make(map[agentKey]time.Time),
		stopCh:       make(chan struct{}),
	}
	r.isConnected = func(orgID, userID uuid.UUID) bool {
		if app.Assigner != nil {
			return app.Assigner.IsConnected(orgID, userID)
		}
		return app.WSHub != nil && app.WSHub.IsUserOnline(orgID, userID)
	}
	return r
}

// OnPresenceChange is the hub listener. It only keeps the disconnect clock
// accurate; releasing is the sweep's job. Reconnecting clears the clock.
func (r *PresenceReaper) OnPresenceChange(orgID, userID uuid.UUID, online bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := agentKey{orgID, userID}
	if online {
		delete(r.disconnected, k)
		return
	}
	// Confirm: a quick reconnect may already have re-registered.
	if !r.isConnected(orgID, userID) {
		if _, seen := r.disconnected[k]; !seen {
			r.disconnected[k] = time.Now()
		}
	}
}

func (r *PresenceReaper) Start(ctx context.Context) {
	r.app.Log.Info("Presence reaper started", "grace", r.policy.Grace, "interval", r.every)
	t := time.NewTicker(r.every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.stopCh:
			return
		case now := <-t.C:
			r.Sweep(now)
			r.SweepAway(now)
		}
	}
}

func (r *PresenceReaper) Stop() {
	select {
	case <-r.stopCh:
	default:
		close(r.stopCh)
	}
}

// Sweep hands over the waiting attendances of agents disconnected for at least
// the grace period and returns how many it moved. Safe to call repeatedly: every
// move is a compare-and-set on the agent (see reassignAwayTransfer).
func (r *PresenceReaper) Sweep(now time.Time) int {
	var assigned []struct {
		OrganizationID uuid.UUID
		AgentID        uuid.UUID
	}
	if err := r.app.DB.Model(&models.AgentTransfer{}).
		Select("DISTINCT organization_id, agent_id").
		Where("status = ? AND agent_id IS NOT NULL", models.TransferStatusActive).
		Scan(&assigned).Error; err != nil {
		r.app.Log.Error("Presence sweep failed to list assigned agents", "error", err)
		return 0
	}

	released := 0
	live := make(map[agentKey]struct{}, len(assigned))
	for _, row := range assigned {
		k := agentKey{row.OrganizationID, row.AgentID}
		live[k] = struct{}{}

		if r.isConnected(k.org, k.user) {
			r.mu.Lock()
			delete(r.disconnected, k)
			r.mu.Unlock()
			continue
		}

		r.mu.Lock()
		since, seen := r.disconnected[k]
		r.mu.Unlock()
		if !seen {
			since = r.app.offlineSince(k.org, k.user, now)
			r.mu.Lock()
			if prev, ok := r.disconnected[k]; ok {
				since = prev // OnPresenceChange got there first
			} else {
				r.disconnected[k] = since
			}
			r.mu.Unlock()
		}

		if !r.policyFor(k.org).ShouldReleaseSince(since, now) {
			continue
		}
		// Re-check right before acting: the agent may have just reconnected.
		if r.isConnected(k.org, k.user) {
			continue
		}
		// The clock is kept: the attendances in which the agent waits for the customer
		// stay with them, and if one of those customers writes, the next sweep moves it.
		// So do the waiting ones while no colleague is online: the queue would only take
		// the customer from the one seller who answers them. They move on the first sweep
		// after a colleague connects.
		released += r.app.handOverWaitingAttendances(k.org, k.user, distEventReassignedOffline, distEventReturnedOffline, true)
	}

	// Forget agents with nothing assigned: nothing left to release.
	r.mu.Lock()
	for k := range r.disconnected {
		if _, ok := live[k]; !ok {
			delete(r.disconnected, k)
		}
	}
	r.mu.Unlock()

	return released
}
