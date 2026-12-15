package handlers

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/audit"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/internal/websocket"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"gorm.io/gorm"
)

// GetContactStatusCounts returns conversation counts by status, scoped to what
// the requesting user can actually see. Only 'new' is reported — it is the only
// count the sidebar surfaces.
func (a *App) GetContactStatusCounts(r *fastglue.Request) error {
	orgID, userID, err := a.getOrgAndUserID(r)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}

	query := a.ScopeToOrg(a.DB, userID, orgID)
	query = a.scopeVisibleConversations(query, userID, orgID)

	var newCount int64
	if err := query.Model(&models.Contact{}).
		Scopes(func(q *gorm.DB) *gorm.DB { return a.whereAwaitingAttendance(q, orgID) }).
		Count(&newCount).Error; err != nil {
		a.Log.Error("Failed to count contacts by status", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to count contacts", nil, "")
	}

	return r.SendEnvelope(map[string]any{"new": newCount})
}

// whereAwaitingAttendance narrows to the customers whose "new" status still means somebody is waiting for a
// person: they sit in an active attendance (queued or owned), or wrote within the WhatsApp service window.
// "new" only ends when an agent replies, so a customer the bot served weeks ago, or who gave up, stays "new"
// forever; counting it would show whoever logs in a pile of past contacts as if they had never been attended.
func (a *App) whereAwaitingAttendance(q *gorm.DB, orgID uuid.UUID) *gorm.DB {
	active := a.DB.Model(&models.AgentTransfer{}).Select("contact_id").
		Where("organization_id = ? AND status = ?", orgID, models.TransferStatusActive)
	return q.Where("contact_status = ?", models.ContactStatusNew).
		Where("(id IN (?) OR last_inbound_at IS NULL OR last_inbound_at >= ?)", active, time.Now().Add(-24*time.Hour))
}

// UpdateContactStatusRequest is the body of PUT /contacts/{id}/status.
type UpdateContactStatusRequest struct {
	ContactStatus models.ContactStatus `json:"contact_status"`
}

// canSetContactStatus says whether a user may move the conversation from one status to another by hand.
//
// contacts:write holders keep every transition. chat:write (attending) is deliberately narrower, so that
// "conclude" does not turn into a general status editor:
//   - conclude (-> resolved) from any status, for a conversation the user can already access;
//   - reopen (-> in_progress) from resolved;
//   - take a "new" conversation (new -> in_progress) only with chat:triage (the SAC profile): an ordinary
//     attendant cannot assume a conversation that is waiting for attendance or distribution just by clicking;
//   - never -> new.
// WHO may act on WHICH conversation stays with canInteractWithConversation.
func canSetContactStatus(from, to models.ContactStatus, canEditContacts, canAttend, canTriage bool) bool {
	if canEditContacts {
		return true
	}
	if !canAttend {
		return false
	}
	switch to {
	case models.ContactStatusResolved:
		return true
	case models.ContactStatusInProgress:
		// Reopening a concluded conversation is part of attending. Taking a "new" one by status is triage,
		// which needs its own permission (chat:triage, e.g. the SAC profile): chat:write alone does not.
		return from == models.ContactStatusResolved || (from == models.ContactStatusNew && canTriage)
	default:
		return false
	}
}

// UpdateContactStatus manually sets a conversation's service status.
func (a *App) UpdateContactStatus(r *fastglue.Request) error {
	orgID, userID, err := a.getOrgAndUserID(r)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}

	// Two permissions open this endpoint, for different things (see canSetContactStatus). With neither there
	// is nothing to decide and nothing about the request is read.
	canEditContacts := a.HasPermission(userID, models.ResourceContacts, models.ActionWrite, orgID)
	canAttend := a.HasPermission(userID, models.ResourceChat, models.ActionWrite, orgID)
	canTriage := canAttend && a.HasPermission(userID, models.ResourceChat, models.ActionTriage, orgID)
	if !canEditContacts && !canAttend {
		return r.SendErrorEnvelope(fasthttp.StatusForbidden, "You do not have permission to change contact status", nil, "")
	}

	contactID, err := parsePathUUID(r, "id", "contact")
	if err != nil {
		return nil
	}

	var req UpdateContactStatusRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}

	if !req.ContactStatus.IsValid() {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest,
			"contact_status must be one of: new, in_progress, resolved", nil, "")
	}

	contact, err := findByIDAndOrg[models.Contact](a.DB, r, contactID, orgID, "Contact")
	if err != nil {
		return nil
	}
	if !a.canInteractWithConversation(userID, orgID, contact) {
		return r.SendErrorEnvelope(fasthttp.StatusForbidden,
			"You do not have access to this conversation", nil, "")
	}

	// The transition rule needs the current status, so it runs once the contact is loaded and the caller
	// is known to have access to it.
	if !canSetContactStatus(contact.ContactStatus, req.ContactStatus, canEditContacts, canAttend, canTriage) {
		return r.SendErrorEnvelope(fasthttp.StatusForbidden, "You do not have permission to change contact status", nil, "")
	}

	// Resolving is a close: it must close the attendance and free the contact,
	// not merely flip a label. Freeing the contact alone would leave the
	// AgentTransfer `active` and still carrying an AgentID — hasActiveAgentTransfer
	// would keep the chatbot out of a conversation that nobody owns.
	if req.ContactStatus == models.ContactStatusResolved {
		if err := a.closeActiveAttendanceForContact(contact, &userID, "manual resolve"); err != nil {
			a.Log.Error("Failed to close attendance on resolve", "error", err,
				"org_id", orgID, "contact_id", contact.ID)
			return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to update contact status", nil, "")
		}
	} else if _, err := a.transitionContactStatus(contact, req.ContactStatus, nil, &userID,
		statusCause{ActorType: "agent", ActorUserID: &userID, Reason: statusReasonAPI}); err != nil {
		a.Log.Error("Failed to update contact status", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to update contact status", nil, "")
	}

	return r.SendEnvelope(map[string]any{
		"id":             contact.ID,
		"contact_status": contact.ContactStatus,
	})
}

// transitionContactStatus moves a contact to a new status, but only if its
// current status is in `from` (an empty `from` allows any origin).
//
// The UPDATE is conditional on the current value, which is what makes
// concurrent triggers safe: an inbound message and an agent reply landing at
// the same instant produce exactly one transition and one broadcast, not two.
//
// actorID is nil for automatic transitions. Only manual transitions produce an
// audit entry — models.AuditLog.UserID is NOT NULL, so there is no valid row to
// write without an actor.
//
// Returns true only when a row actually changed.
func (a *App) transitionContactStatus(
	contact *models.Contact,
	to models.ContactStatus,
	from []models.ContactStatus,
	actorID *uuid.UUID,
	cause statusCause,
) (bool, error) {
	changed, oldStatus, err := a.transitionContactStatusDB(a.DB, contact, to, from, cause)
	if err != nil || !changed {
		return changed, err
	}

	a.notifyContactStatusChange(contact, oldStatus, to, actorID)
	return true, nil
}

// transitionContactStatusDB performs the conditional status UPDATE against db
// — which may be a.DB or an open transaction — with no side effects (no audit
// entry, no broadcast). Callers that run this inside a transaction must call
// notifyContactStatusChange themselves once the transaction has committed:
// firing the audit/broadcast before commit would announce a change that
// might still roll back.
//
// Returns whether a row actually changed and the status the contact held
// before the update (needed by notifyContactStatusChange).
func (a *App) transitionContactStatusDB(
	db *gorm.DB,
	contact *models.Contact,
	to models.ContactStatus,
	from []models.ContactStatus,
	cause statusCause,
) (bool, models.ContactStatus, error) {
	oldStatus := contact.ContactStatus
	if oldStatus == to {
		return false, oldStatus, nil
	}

	q := db.Model(&models.Contact{}).Where("id = ?", contact.ID)
	if len(from) > 0 {
		q = q.Where("contact_status IN ?", from)
	}

	res := q.Update("contact_status", to)
	if res.Error != nil {
		return false, oldStatus, res.Error
	}
	if res.RowsAffected == 0 {
		return false, oldStatus, nil
	}

	contact.ContactStatus = to
	a.recordContactStatusEvent(db, contact, oldStatus, to, cause)
	return true, oldStatus, nil
}

// notifyContactStatusChange writes the audit entry (when actorID is set) and
// broadcasts the status change over the websocket. Must only be called after
// the write that produced the change has durably committed.
func (a *App) notifyContactStatusChange(
	contact *models.Contact,
	oldStatus, newStatus models.ContactStatus,
	actorID *uuid.UUID,
) {
	if actorID != nil {
		userName := audit.GetUserName(a.DB, *actorID)
		audit.LogAudit(a.DB, contact.OrganizationID, *actorID, userName,
			"contact", contact.ID, models.AuditActionUpdated,
			map[string]any{"contact_status": string(oldStatus)},
			map[string]any{"contact_status": string(newStatus)},
		)
	}

	if a.WSHub != nil {
		a.WSHub.BroadcastToAuthorizedViewers(contact.OrganizationID, contact.ID, websocket.WSMessage{
			Type: websocket.TypeContactStatusChanged,
			Payload: websocket.ContactStatusChangedPayload{
				ContactID:       contact.ID,
				OldStatus:       string(oldStatus),
				NewStatus:       string(newStatus),
				ChangedByUserID: actorID,
				ChangedAt:       time.Now(),
			},
		})
	}
}

// releaseContact frees a contact at the end of an attendance: it clears the
// relationship manager and marks the conversation resolved, so the next
// inbound message starts a fresh cycle through the flow instead of returning
// to whoever happened to serve it last.
//
// actorID is the user who closed the attendance, or nil for automatic closes
// (SLA, inactivity) — AuditLog.UserID is NOT NULL, so only actor-driven
// closes produce an audit entry.
//
// Idempotent: releasing an already-free contact is a no-op.
//
// Both writes — clearing assigned_user_id and resolving the status — happen
// inside a single transaction. Without that, a failure on the second write
// would leave the contact unassigned but not resolved: an orphaned
// conversation nobody owns and no automatic routing picks up. The audit entry
// and websocket broadcast for the status change fire only after the
// transaction commits, so a rollback never produces a notification for a
// change that did not persist.
func (a *App) releaseContact(contact *models.Contact, actorID *uuid.UUID, reason string) error {
	previousStatus := contact.ContactStatus

	var commit func()
	err := a.DB.Transaction(func(tx *gorm.DB) error {
		fn, err := a.releaseContactTx(tx, contact, actorID, reason)
		commit = fn
		return err
	})
	if err != nil {
		// transitionContactStatusDB updates the in-memory struct as it writes;
		// a rollback must not leave the caller holding a status that never
		// persisted.
		contact.ContactStatus = previousStatus
		return err
	}

	commit()
	return nil
}

// releaseContactTx performs the release writes on the given transaction —
// which may be a.DB or an open transaction — and returns the notifier that
// applies the in-memory changes and fires the audit entry / broadcast.
//
// The notifier must be called only once the transaction has committed:
// announcing the release before commit would broadcast a change that might
// still roll back. Callers that fail the transaction must simply drop it.
//
// Existing to let a close and its release share one transaction: marking a
// transfer closed and then failing to free the contact leaves a conversation
// that no automatic pass will ever revisit (the transfer is no longer active),
// with the contact silently pinned to an agent who is no longer serving it.
func (a *App) releaseContactTx(
	tx *gorm.DB,
	contact *models.Contact,
	actorID *uuid.UUID,
	reason string,
) (func(), error) {
	wasAssigned := contact.AssignedUserID != nil
	if wasAssigned {
		if err := tx.Model(&models.Contact{}).
			Where("id = ?", contact.ID).
			Update("assigned_user_id", nil).Error; err != nil {
			return nil, err
		}
	}

	hadTeam := contact.TeamID != nil
	if hadTeam {
		if err := tx.Model(&models.Contact{}).
			Where("id = ?", contact.ID).
			Update("team_id", nil).Error; err != nil {
			return nil, err
		}
	}

	statusChanged, oldStatus, err := a.transitionContactStatusDB(tx, contact, models.ContactStatusResolved, nil, resolveCause(actorID))
	if err != nil {
		return nil, err
	}

	return func() {
		if wasAssigned {
			contact.AssignedUserID = nil
		}
		if hadTeam {
			contact.TeamID = nil
		}
		if statusChanged {
			a.notifyContactStatusChange(contact, oldStatus, models.ContactStatusResolved, actorID)
		}
		a.Log.Info("Contact released", "contact_id", contact.ID, "reason", reason)
	}, nil
}

// Reasons of contact_status_events. A closed set: no reason is created ahead of
// need. statusReasonTransfer is reserved (no code path moves the status on a
// transfer today).
const (
	statusReasonResolveAction = "resolve_action"
	statusReasonAutoResolve   = "auto_resolve"
	statusReasonInboundReopen = "inbound_reopen"
	statusReasonTransfer      = "transfer" //nolint:unused // reserved
	statusReasonAPI           = "api"
	statusReasonAgentReply    = "agent_reply"
)

// statusCause says who or what moved a contact's status, for the history.
type statusCause struct {
	ActorType   string // agent | ai | flow | system | contact
	ActorUserID *uuid.UUID
	Reason      string
}

// resolveCause is the cause of a release: an agent closing it, or an automatic close (SLA, inactivity).
func resolveCause(actorID *uuid.UUID) statusCause {
	if actorID != nil {
		return statusCause{ActorType: "agent", ActorUserID: actorID, Reason: statusReasonResolveAction}
	}
	return statusCause{ActorType: "system", Reason: statusReasonAutoResolve}
}

// recordContactStatusEvent appends the transition to contact_status_events on
// the same db/transaction as the status change. It is fail-open: the insert runs
// in a savepoint, so a failure (logged here) neither aborts the surrounding
// transaction nor undoes the status change. Does nothing when usage recording is off.
func (a *App) recordContactStatusEvent(db *gorm.DB, contact *models.Contact, from, to models.ContactStatus, cause statusCause) {
	if err := a.Usage.RecordContactStatus(context.Background(), db, models.ContactStatusEvent{
		OrganizationID: contact.OrganizationID, ContactID: contact.ID,
		FromStatus: string(from), ToStatus: string(to),
		ActorType: cause.ActorType, ActorUserID: cause.ActorUserID, Reason: cause.Reason,
	}); err != nil {
		a.Log.Error("Failed to record contact status event", "error", err, "contact_id", contact.ID)
	}
}

// ContactStatusEventResponse is one status change of a conversation, for the markers in the chat timeline.
type ContactStatusEventResponse struct {
	ID         uuid.UUID `json:"id"`
	FromStatus string    `json:"from_status"`
	ToStatus   string    `json:"to_status"`
	ActorType  string    `json:"actor_type"`
	ActorName  string    `json:"actor_name,omitempty"`
	Reason     string    `json:"reason"`
	OccurredAt time.Time `json:"occurred_at"`
}

// statusEventsLimit bounds the history read for the chat timeline: markers only show between loaded
// messages, so the most recent changes are what matters.
// ponytail: fixed window, add a "before" cursor if a conversation ever needs older markers.
const statusEventsLimit = 200

// ListContactStatusEvents returns a conversation's most recent status changes, oldest first.
// Same access as reading its notes: chat:read and a conversation the caller can see.
func (a *App) ListContactStatusEvents(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceChat, models.ActionRead)
	if err != nil {
		return nil
	}
	contactID, err := parsePathUUID(r, "id", "contact")
	if err != nil {
		return nil
	}
	contact, err := findByIDAndOrg[models.Contact](a.DB, r, contactID, orgID, "Contact")
	if err != nil {
		return nil
	}
	if !a.canViewConversation(userID, orgID, contact) {
		return r.SendErrorEnvelope(fasthttp.StatusForbidden, "You do not have access to this conversation", nil, "")
	}

	var rows []struct {
		models.ContactStatusEvent
		ActorName *string
	}
	if err := a.DB.Table("contact_status_events AS e").
		Select("e.*, u.full_name AS actor_name").
		Joins("LEFT JOIN users u ON u.id = e.actor_user_id").
		Where("e.organization_id = ? AND e.contact_id = ?", orgID, contactID).
		Order("e.occurred_at DESC").Limit(statusEventsLimit).
		Scan(&rows).Error; err != nil {
		a.Log.Error("Failed to list contact status events", "error", err, "contact_id", contactID)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to list status events", nil, "")
	}
	events := make([]ContactStatusEventResponse, len(rows))
	for i, row := range rows {
		ev := ContactStatusEventResponse{
			ID: row.ID, FromStatus: row.FromStatus, ToStatus: row.ToStatus,
			ActorType: row.ActorType, Reason: row.Reason, OccurredAt: row.OccurredAt,
		}
		if row.ActorName != nil {
			ev.ActorName = *row.ActorName
		}
		events[len(rows)-1-i] = ev // oldest first
	}
	return r.SendEnvelope(map[string]any{"events": events})
}
