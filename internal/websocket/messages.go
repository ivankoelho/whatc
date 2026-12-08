package websocket

import (
	"time"

	"github.com/google/uuid"
)

// WSMessage represents a WebSocket message
type WSMessage struct {
	Type    string `json:"type"`
	Payload any    `json:"payload"`
}

// Message types
const (
	TypeAuth           = "auth"
	TypeNewMessage     = "new_message"
	TypeStatusUpdate   = "status_update"
	TypeReactionUpdate = "reaction_update"
	TypeContactUpdate  = "contact_update"
	// TypeContactStatusChanged carries ContactStatusChangedPayload
	TypeContactStatusChanged = "contact_status_changed"
	// TypeContactCountsChanged is an id-less hint ("recount your sidebar
	// counters"). It carries no contact data, so it may go to the whole org:
	// the numbers themselves only come from the scoped GET /contacts/counts.
	// Needed because a transfer can take a conversation OUT of someone's scope,
	// and by then that user no longer passes the per-contact authorizer.
	TypeContactCountsChanged = "contact_counts_changed"
	// TypeAgentTyping carries AgentTypingPayload
	TypeAgentTyping = "agent_typing"
	TypeSetContact  = "set_contact"
	TypePing        = "ping"
	TypePong        = "pong"

	// Agent transfer types
	TypeAgentTransfer       = "agent_transfer"
	TypeAgentTransferResume = "agent_transfer_resume"
	TypeAgentTransferAssign = "agent_transfer_assign"
	TypeTransferEscalation  = "transfer_escalation"
	TypeTransferExpired     = "transfer_expired"
	TypeTransferEscalated   = "transfer_escalated"

	// Agent state: carry AgentPresencePayload / AgentAvailabilityPayload.
	// Presence is "has a live connection"; availability is the manual
	// available/away toggle. They are separate on purpose.
	TypeAgentPresence     = "agent_presence"
	TypeAgentAvailability = "agent_availability"

	// Campaign types
	TypeCampaignStatsUpdate = "campaign_stats_update"

	// Permission types
	TypePermissionsUpdated = "permissions_updated"

	// Occurrence types
	TypeOccurrenceChanged      = "occurrence_changed"
	// TypeOccurrenceAlert tells a client to refetch its protocol alerts
	TypeOccurrenceAlert = "occurrence_alert"
	// TypeSalesTaskAlert tells a seller that a next task became overdue (payload: the new alerts)
	TypeSalesTaskAlert = "sales_task_alert"
	TypeOccurrenceEventCreated = "occurrence_event_created"

	// Conversation note types
	TypeConversationNoteCreated = "conversation_note_created"
	TypeConversationNoteUpdated = "conversation_note_updated"
	TypeConversationNoteDeleted = "conversation_note_deleted"

	// Internal chat (team_chat). Payloads are TeamChatEventPayload: ids only, the
	// content is always fetched by REST so authorization runs again on every read.
	TypeTeamChatMessage        = "team_chat_message"
	TypeTeamChatMessageUpdated = "team_chat_message_updated"
	TypeTeamChatMessageDeleted = "team_chat_message_deleted"
	// TypeTeamChatMessageReactions: the reactions of one message changed (ids only;
	// clients refetch the message).
	TypeTeamChatMessageReactions = "team_chat_message_reactions"
	TypeTeamChatRead           = "team_chat_read"
	TypeTeamChatTyping         = "team_chat_typing"
	TypeTeamChatChannel        = "team_chat_channel"
	// TypeTeamChatChannelUpdated: composition or state of a channel changed (member
	// added/removed/left, owner changed, renamed, archived, reopened, admin joined).
	// Ids and a change code only: never a reason, name or text.
	TypeTeamChatChannelUpdated = "team_chat_channel_updated"

	// Call types
	TypeCallIncoming = "call_incoming"
	TypeCallAnswered = "call_answered"
	TypeCallEnded    = "call_ended"

	// Call transfer types
	TypeCallTransferWaiting    = "call_transfer_waiting"
	TypeCallTransferConnected  = "call_transfer_connected"
	TypeCallTransferCompleted  = "call_transfer_completed"
	TypeCallTransferAbandoned  = "call_transfer_abandoned"
	TypeCallTransferNoAnswer   = "call_transfer_no_answer"
	TypeCallTransferReassigned = "call_transfer_reassigned"

	// Call hold types
	TypeCallHold    = "call_hold"
	TypeCallResumed = "call_resumed"

	// Outgoing call types
	TypeOutgoingCallInitiated = "outgoing_call_initiated"
	TypeOutgoingCallRinging   = "outgoing_call_ringing"
	TypeOutgoingCallAnswered  = "outgoing_call_answered"
	TypeOutgoingCallRejected  = "outgoing_call_rejected"
	TypeOutgoingCallEnded     = "outgoing_call_ended"

	// Call permission types
	TypeCallPermissionUpdate = "call_permission_update"
)

// BroadcastMessage represents a message to be broadcast to clients
type BroadcastMessage struct {
	OrgID     uuid.UUID
	UserID    uuid.UUID // Optional: only send to specific user
	ContactID uuid.UUID // Optional: only send to users viewing this contact
	Message   WSMessage

	// RequireContactMatch restricts delivery to clients that have explicitly
	// selected ContactID. Without it, clients with no contact selected also
	// receive the message — the historical behaviour BroadcastToContact relies on.
	RequireContactMatch bool

	// IgnoreContactFilter skips the currentContact interest-filter so an
	// authorized client receives the event even while viewing a different
	// conversation. The authorization gate still applies. Used for new_message.
	IgnoreContactFilter bool

	// AlsoUserID bypasses the ContactID authorization gate for exactly this
	// user, without a second delivery pass — used when a specific user (e.g.
	// an occurrence's assignee) must receive a ContactID-gated broadcast even
	// when their general conversation authorization wouldn't otherwise cover
	// it. Zero value (uuid.Nil) is inert: no client ever has a Nil userID, so
	// existing callers that don't set this field are unaffected.
	AlsoUserID uuid.UUID

	// OccurrenceID targets an occurrence event. Delivery is gated by the
	// occurrence authorizer (never by conversation visibility) and fails closed
	// when none is wired. ContactID must be left unset when this is used.
	OccurrenceID uuid.UUID
}

// ContactStatusChangedPayload is the payload for contact_status_changed events.
// Typed struct on purpose — a bare map would compile against Payload's `any`
// and only fail at runtime in the UI.
type ContactStatusChangedPayload struct {
	ContactID       uuid.UUID  `json:"contact_id"`
	OldStatus       string     `json:"old_status"`
	NewStatus       string     `json:"new_status"`
	ChangedByUserID *uuid.UUID `json:"changed_by_user_id,omitempty"`
	ChangedAt       time.Time  `json:"changed_at"`
}

// AgentTypingPayload is the payload for agent_typing events.
type AgentTypingPayload struct {
	ContactID uuid.UUID `json:"contact_id"`
	UserID    uuid.UUID `json:"user_id"`
	UserName  string    `json:"user_name"`
	At        time.Time `json:"at"`
}

// AuthPayload is the payload for auth messages from client
type AuthPayload struct {
	Token string `json:"token"`
}

// SetContactPayload is the payload for set_contact messages from client
type SetContactPayload struct {
	ContactID string `json:"contact_id"`
}

// StatusUpdatePayload is the payload for status_update messages
type StatusUpdatePayload struct {
	MessageID string `json:"message_id"`
	Status    string `json:"status"`
}

// TeamChatEventPayload is the payload of every team_chat_* event. It carries
// identifiers only (never message text): a client that learns of a message by
// event still has to fetch it by REST, where access is checked again.
type TeamChatEventPayload struct {
	ChannelID uuid.UUID  `json:"channel_id"`
	MessageID *uuid.UUID `json:"message_id,omitempty"`
	UserID    uuid.UUID  `json:"user_id"` // who did it (author, reader, typist, creator)
	At        time.Time  `json:"at"`
	// Change is a code (e.g. "member_added") on team_chat_channel_updated; it never
	// carries names, reasons or text.
	Change string `json:"change,omitempty"`
}
