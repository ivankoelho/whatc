package handlers

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// sipCallTimeout is how long a live softphone call may go without a sign from the
// browser (heartbeat every 30s) before its outcome is declared unknown.
const sipCallTimeout = 3 * time.Minute

var sipPhoneRe = regexp.MustCompile(`^[0-9A-Za-z+*#._-]{1,50}$`)

// sipCallEvent is what the browser reports about a call.
type sipCallEvent struct {
	Status         models.CallStatus     `json:"status"`
	DisconnectedBy models.DisconnectedBy `json:"disconnected_by"`
	OutcomeReason  string                `json:"outcome_reason"`
	ErrorMessage   string                `json:"error_message"`
	ProviderCallID string                `json:"provider_call_id"`
	Direction      models.CallDirection  `json:"direction"` // immutable: only checked
}

func (e *sipCallEvent) validate() string {
	switch e.Status {
	case models.CallStatusRinging, models.CallStatusAnswered, models.CallStatusCompleted,
		models.CallStatusRejected, models.CallStatusMissed, models.CallStatusFailed:
	default:
		return "Invalid status"
	}
	switch e.DisconnectedBy {
	case "", models.DisconnectedByClient, models.DisconnectedByAgent, models.DisconnectedBySystem:
	default:
		return "Invalid disconnected_by"
	}
	switch e.OutcomeReason {
	case "", models.CallOutcomeCancelled, models.CallOutcomeBusy: // client_timeout belongs to the server
	default:
		return "Invalid outcome_reason"
	}
	if len(e.ProviderCallID) > 255 || len(e.ErrorMessage) > 500 {
		return "Value too long"
	}
	return ""
}

func sipCallLive(s models.CallStatus) bool {
	return s == models.CallStatusInitiating || s == models.CallStatusRinging || s == models.CallStatusAnswered
}

func sipCallTimedOut(c *models.CallLog) bool {
	return c.Status == models.CallStatusFailed && c.OutcomeReason == models.CallOutcomeClientTimeout
}

// recoverSIPCall undoes a client_timeout: the browser is back, so the provisional
// ending is wiped and the call is live again. Each episode leaves one correction.
func recoverSIPCall(c *models.CallLog, event string, now time.Time) {
	c.Status = models.CallStatusRinging
	if c.Direction == models.CallDirectionOutgoing {
		c.Status = models.CallStatusInitiating
	}
	if c.AnsweredAt != nil {
		c.Status = models.CallStatusAnswered
	}
	c.Corrections = append(c.Corrections, map[string]any{
		"at": now.UTC().Format(time.RFC3339), "event": event,
		"from": string(models.CallStatusFailed), "from_reason": models.CallOutcomeClientTimeout, "to": string(c.Status),
	})
	c.EndedAt, c.LastSeenAt = nil, &now
	c.OutcomeReason, c.ErrorMessage, c.DisconnectedBy = "", "", ""
	c.Duration, c.DurationKnown = 0, true
}

// applySIPEvent applies one browser event to the row and reports whether it changed.
// Events that do not fit the current state (late, repeated, out of order) change nothing
// but the proof of life.
func applySIPEvent(c *models.CallLog, ev sipCallEvent, now time.Time) bool {
	recovered := false
	if sipCallTimedOut(c) {
		recoverSIPCall(c, string(ev.Status), now)
		recovered = true
	}
	if !sipCallLive(c.Status) {
		return false
	}
	c.LastSeenAt = &now
	if ev.ProviderCallID != "" {
		c.ProviderCallID = ev.ProviderCallID
	}
	answered := c.Status == models.CallStatusAnswered

	switch ev.Status {
	case models.CallStatusRinging:
		if c.Status == models.CallStatusInitiating {
			c.Status = models.CallStatusRinging
		}
		return true
	case models.CallStatusAnswered:
		if !answered {
			c.Status, c.AnsweredAt = models.CallStatusAnswered, &now
			// The answer happened some time during the silence: the start is a guess.
			c.DurationKnown = !recovered
		}
		return true
	case models.CallStatusRejected, models.CallStatusMissed:
		if answered { // out of order: an answered call cannot become unanswered
			return true
		}
	case models.CallStatusCompleted:
		if !answered {
			// Without an answer the duration is only known when the agent gave up.
			c.DurationKnown = ev.OutcomeReason == models.CallOutcomeCancelled
		}
	}

	c.Status, c.EndedAt = ev.Status, &now
	c.DisconnectedBy, c.OutcomeReason, c.ErrorMessage = ev.DisconnectedBy, ev.OutcomeReason, ev.ErrorMessage
	if c.AnsweredAt != nil {
		c.Duration = int(now.Sub(*c.AnsweredAt).Seconds())
	}
	return true
}

// CreateSIPCall records a softphone call when it starts. Idempotent on the
// browser-generated client_call_ref, per agent.
func (a *App) CreateSIPCall(r *fastglue.Request) error {
	var req struct {
		ClientCallRef  uuid.UUID            `json:"client_call_ref"`
		ProviderCallID string               `json:"provider_call_id"`
		Direction      models.CallDirection `json:"direction"`
		Phone          string               `json:"phone"`
		ContactID      *uuid.UUID           `json:"contact_id"`
	}
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}
	action, status := models.ActionRead, models.CallStatusRinging
	if req.Direction != models.CallDirectionIncoming { // anything else is held to the stricter permission
		action, status = models.ActionWrite, models.CallStatusInitiating
	}
	orgID, userID, err := a.requireAuth(r, models.ResourceSIPCalls, action)
	if err != nil {
		return nil
	}
	if req.Direction != models.CallDirectionIncoming && req.Direction != models.CallDirectionOutgoing {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid direction", nil, "")
	}
	if req.ClientCallRef == uuid.Nil || !sipPhoneRe.MatchString(req.Phone) || len(req.ProviderCallID) > 255 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "client_call_ref and a valid phone are required", nil, "")
	}
	ext, err := a.enabledSIPExtension(orgID, userID)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to record the call", nil, "")
	}
	if ext == nil {
		return r.SendErrorEnvelope(fasthttp.StatusConflict, "You have no softphone extension", nil, "")
	}

	now := time.Now()
	row := models.CallLog{
		OrganizationID: orgID, AgentID: &userID, Channel: models.CallChannelSIP,
		CallerPhone: req.Phone, Direction: req.Direction, Status: status,
		ProviderCallID: req.ProviderCallID, ClientCallRef: &req.ClientCallRef,
		StartedAt: &now, LastSeenAt: &now, DurationKnown: true,
	}
	omit := []string{"Contact", "Agent", "IVRFlow"}
	if req.ContactID != nil {
		var n int64
		if err := a.DB.Model(&models.Contact{}).Where("id = ? AND organization_id = ?", *req.ContactID, orgID).Count(&n).Error; err != nil || n == 0 {
			return r.SendErrorEnvelope(fasthttp.StatusNotFound, "Contact not found", nil, "")
		}
		row.ContactID = *req.ContactID
	} else {
		omit = append(omit, "ContactID") // NULL: the zero UUID would break the foreign key
	}
	if err := a.DB.Omit(omit...).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "organization_id"}, {Name: "agent_id"}, {Name: "client_call_ref"}},
		DoNothing: true,
	}).Create(&row).Error; err != nil {
		a.Log.Error("Failed to record softphone call", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to record the call", nil, "")
	}
	var saved models.CallLog
	if err := a.DB.Where("organization_id = ? AND agent_id = ? AND client_call_ref = ?", orgID, userID, req.ClientCallRef).
		First(&saved).Error; err != nil {
		a.Log.Error("Failed to load softphone call", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to record the call", nil, "")
	}
	if saved.Direction != req.Direction {
		return r.SendErrorEnvelope(fasthttp.StatusUnprocessableEntity, "The direction of a call cannot change", nil, "")
	}
	return sendSIPCall(r, &saved)
}

// UpdateSIPCall applies a call event reported by the browser.
func (a *App) UpdateSIPCall(r *fastglue.Request) error {
	var ev sipCallEvent
	if err := a.decodeRequest(r, &ev); err != nil {
		return nil
	}
	return a.changeSIPCall(r, func(c *models.CallLog, now time.Time) (bool, int, string) {
		if ev.Direction != "" && ev.Direction != c.Direction {
			return false, fasthttp.StatusUnprocessableEntity, "The direction of a call cannot change"
		}
		if msg := ev.validate(); msg != "" {
			return false, fasthttp.StatusBadRequest, msg
		}
		before := c.Status
		changed := applySIPEvent(c, ev, now)
		if !changed && ev.Status != before {
			a.Log.Info("Ignored late softphone call event", "call_log_id", c.ID, "status", before, "event", ev.Status)
		}
		return changed, 0, ""
	})
}

// HeartbeatSIPCall keeps a live call from being declared lost.
func (a *App) HeartbeatSIPCall(r *fastglue.Request) error {
	return a.changeSIPCall(r, func(c *models.CallLog, now time.Time) (bool, int, string) {
		return touchSIPCall(c, now), 0, ""
	})
}

// touchSIPCall is the proof of life of a call; it reports whether the row changed.
func touchSIPCall(c *models.CallLog, now time.Time) bool {
	if sipCallTimedOut(c) {
		recoverSIPCall(c, "heartbeat", now)
		return true
	}
	if !sipCallLive(c.Status) {
		return false
	}
	c.LastSeenAt = &now
	return true
}

var errSIPRefused = errors.New("refused")

// changeSIPCall applies change to the caller's own softphone call, authorized by the
// direction STORED in it (never by the request).
func (a *App) changeSIPCall(r *fastglue.Request, change func(*models.CallLog, time.Time) (changed bool, code int, msg string)) error {
	orgID, userID, err := a.getOrgAndUserID(r)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}
	id, err := parsePathUUID(r, "id", "call")
	if err != nil {
		return nil
	}
	canRead := a.HasPermission(userID, models.ResourceSIPCalls, models.ActionRead, orgID)
	canWrite := a.HasPermission(userID, models.ResourceSIPCalls, models.ActionWrite, orgID)

	row, code, msg, err := a.saveSIPCall(orgID, userID, id, func(c *models.CallLog, now time.Time) (bool, int, string) {
		allowed := canRead
		if c.Direction == models.CallDirectionOutgoing {
			allowed = canWrite
		}
		if !allowed {
			return false, fasthttp.StatusForbidden, "Insufficient permissions"
		}
		return change(c, now)
	})
	switch {
	case errors.Is(err, errSIPRefused):
		return r.SendErrorEnvelope(code, msg, nil, "")
	case errors.Is(err, gorm.ErrRecordNotFound):
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, "Call not found", nil, "")
	case err != nil:
		a.Log.Error("Failed to update softphone call", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to update the call", nil, "")
	}
	return sendSIPCall(r, &row)
}

// saveSIPCall loads an agent's softphone call under a row lock and saves what change did.
// A code other than 0 refuses the change, with errSIPRefused.
func (a *App) saveSIPCall(orgID, userID, id uuid.UUID, change func(*models.CallLog, time.Time) (changed bool, code int, msg string)) (row models.CallLog, code int, msg string, err error) {
	err = a.DB.Transaction(func(tx *gorm.DB) error {
		// One change at a time per agent, taken before any row: mergeSIPLegs touches two rows.
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", "sip-calls:"+userID.String()).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND organization_id = ? AND agent_id = ? AND channel = ?", id, orgID, userID, models.CallChannelSIP).
			First(&row).Error; err != nil {
			return err
		}
		var changed bool
		before := row.Status
		if changed, code, msg = change(&row, time.Now()); code != 0 {
			return errSIPRefused
		}
		if !changed {
			return nil
		}
		if err := tx.Model(&models.CallLog{}).Where("id = ?", row.ID).
			Select("Status", "AnsweredAt", "EndedAt", "Duration", "DurationKnown", "DisconnectedBy",
				"OutcomeReason", "ErrorMessage", "ProviderCallID", "LastSeenAt", "Corrections").
			Updates(&row).Error; err != nil {
			return err
		}
		if row.Status == before {
			return nil
		}
		return mergeSIPLegs(tx, &row)
	})
	return row, code, msg, err
}

// sipLegWindow: how far apart the browsers of one agent may report the same ringing call.
const sipLegWindow = 2 * time.Second

// mergeSIPLegs keeps one record per incoming call. An extension connected in two browsers
// rings in both, each with its own call id; the one left unanswered would show up as a
// missed call next to the answered one (or twice as missed). The extra leg is removed.
func mergeSIPLegs(tx *gorm.DB, c *models.CallLog) error {
	if c.Direction != models.CallDirectionIncoming || c.StartedAt == nil {
		return nil
	}
	others := tx.Model(&models.CallLog{}).
		Where("organization_id = ? AND agent_id = ? AND channel = ? AND direction = ? AND caller_phone = ? AND id <> ?",
			c.OrganizationID, c.AgentID, models.CallChannelSIP, models.CallDirectionIncoming, c.CallerPhone, c.ID).
		Where("started_at BETWEEN ? AND ?", c.StartedAt.Add(-sipLegWindow), c.StartedAt.Add(sipLegWindow))
	switch c.Status {
	case models.CallStatusAnswered:
		return others.Where("status = ?", models.CallStatusMissed).Delete(&models.CallLog{}).Error
	case models.CallStatusMissed:
		var n int64
		if err := others.Where("status <> ?", models.CallStatusFailed).Count(&n).Error; err != nil || n == 0 {
			return err
		}
		return tx.Delete(&models.CallLog{}, "id = ?", c.ID).Error
	}
	return nil
}

func sendSIPCall(r *fastglue.Request, c *models.CallLog) error {
	return r.SendEnvelope(map[string]any{"id": c.ID, "status": c.Status, "duration": c.Duration, "duration_known": c.DurationKnown})
}

// RunSIPCallReaper periodically closes softphone calls whose browser went silent.
func (a *App) RunSIPCallReaper(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			a.ReapSIPCalls(now)
		}
	}
}

// ReapSIPCalls marks as failed/client_timeout the live softphone calls not heard from for
// sipCallTimeout, and returns how many. The condition is part of the UPDATE, which Postgres
// re-evaluates after waiting for the row lock: a heartbeat that got in first keeps the call.
func (a *App) ReapSIPCalls(now time.Time) int64 {
	res := a.DB.Model(&models.CallLog{}).
		Where("channel = ? AND status IN ? AND last_seen_at < ?", models.CallChannelSIP,
			[]models.CallStatus{models.CallStatusInitiating, models.CallStatusRinging, models.CallStatusAnswered}, now.Add(-sipCallTimeout)).
		Updates(map[string]any{
			"status": models.CallStatusFailed, "outcome_reason": models.CallOutcomeClientTimeout,
			"disconnected_by": models.DisconnectedBySystem, "ended_at": now, "duration": 0, "duration_known": false,
		})
	if res.Error != nil {
		a.Log.Error("Softphone call reaper failed", "error", res.Error)
		return 0
	}
	if res.RowsAffected > 0 {
		a.Log.Info("Softphone calls with unknown outcome", "count", res.RowsAffected)
	}
	return res.RowsAffected
}
