package handlers

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/internal/usage"
	"github.com/shridarpatil/whatomate/internal/websocket"
)

// SLAProcessor handles periodic SLA checks and escalations
type SLAProcessor struct {
	app      *App
	interval time.Duration
	stopCh   chan struct{}
	// taskAlertsPrimed turns true after the first successful overdue-task pass: that pass records the backlog
	// silently, the next ones push.
	taskAlertsPrimed bool
}

// NewSLAProcessor creates a new SLA processor
func NewSLAProcessor(app *App, interval time.Duration) *SLAProcessor {
	return &SLAProcessor{
		app:      app,
		interval: interval,
		stopCh:   make(chan struct{}),
	}
}

// Start begins the SLA processing loop
func (p *SLAProcessor) Start(ctx context.Context) {
	p.app.Log.Info("SLA processor started", "interval", p.interval)

	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			p.app.Log.Info("SLA processor stopped by context")
			return
		case <-p.stopCh:
			p.app.Log.Info("SLA processor stopped")
			return
		case <-ticker.C:
			p.processStaleTransfers()
		}
	}
}

// Stop stops the SLA processor
func (p *SLAProcessor) Stop() {
	select {
	case <-p.stopCh:
	default:
		close(p.stopCh)
	}
}

// processStaleTransfers checks for transfers that need escalation or auto-close
func (p *SLAProcessor) processStaleTransfers() {
	now := time.Now()

	// Overdue-task alerts run for every organization, outside the SLA switches below.
	p.raiseTaskAlerts(now)

	// Get all organizations with SLA enabled (use cache)
	settings, err := p.app.getSLAEnabledSettingsCached()
	if err != nil {
		p.app.Log.Error("Failed to load SLA settings", "error", err)
		return
	}

	for _, s := range settings {
		p.processOrganizationSLA(s, now)
	}
}

// raiseTaskAlerts runs the overdue-task pass: silent until it has succeeded once (see sales_task_alerts.go).
func (p *SLAProcessor) raiseTaskAlerts(now time.Time) (created, pushed int) {
	created, pushed, err := p.app.raiseSalesTaskAlerts(now, p.taskAlertsPrimed)
	if err != nil {
		p.app.Log.Error("Failed to raise sales task alerts", "error", err)
		return 0, 0
	}
	p.taskAlertsPrimed = true
	return created, pushed
}

// processOrganizationSLA processes SLA for a single organization
func (p *SLAProcessor) processOrganizationSLA(settings models.ChatbotSettings, now time.Time) {
	orgID := settings.OrganizationID

	// SLA-only passes. getSLAEnabledSettingsCached also loads orgs that opted
	// into the inactivity sweep without SLA, so every genuine SLA feature must
	// stay behind this gate — otherwise an org that only wanted the sweep would
	// silently get expired-transfer auto-close, escalation, breach marking, and
	// chatbot inactivity reminders switched on with it.
	if settings.SLA.Enabled {
		// 1. Auto-close expired transfers
		if settings.SLA.AutoCloseHours > 0 {
			p.autoCloseExpiredTransfers(orgID, settings, now)
		}

		// 2. Escalate transfers past escalation deadline
		if settings.SLA.EscalationMinutes > 0 {
			p.escalateTransfers(orgID, settings, now)
		}

		// 3. Mark SLA breached for transfers past response deadline
		if settings.SLA.ResponseMinutes > 0 {
			p.markSLABreached(orgID, now)
		}

		// 4. Chatbot client-inactivity reminders/auto-close. Rides its own
		//    ReminderEnabled switch (the "Client Inactivity Reminders" card), but
		//    remains an SLA feature: it only runs for SLA-enabled orgs.
		if settings.ClientInactivity.ReminderEnabled {
			p.processClientInactivity(orgID, settings, now)
		}
	}

	// Human-attendance inactivity sweep — decoupled from SLA. Runs for any org
	// with CloseInactiveAttendances on (default false), regardless of sla_enabled.
	// It rides its own gate rather than sharing ReminderEnabled: an org using
	// chatbot reminders would otherwise get every human attendance idle past
	// AutoCloseMinutes (default:60) mass-closed — customer message included — on
	// the first tick after deploy.
	if settings.ClientInactivity.CloseInactiveAttendances {
		p.closeInactiveAttendances(orgID, settings, now)
	}

	// Occurrence SLA — its own gate, independent of chat's SLA.Enabled, same
	// reasoning as CloseInactiveAttendances above.
	if settings.SLA.OccurrenceEnabled {
		p.processOccurrenceSLA(orgID, now)
	}

	// Sales opportunity SLA — its own gate, independent of chat's SLA.Enabled
	// and OccurrenceEnabled, same reasoning as those two above.
	if settings.SLA.SalesOpportunityEnabled {
		p.processSalesOpportunitySLA(orgID, now)
	}
}

// autoCloseExpiredTransfers closes transfers that have exceeded their expiry time
func (p *SLAProcessor) autoCloseExpiredTransfers(orgID uuid.UUID, settings models.ChatbotSettings, now time.Time) {
	var transfers []models.AgentTransfer
	if err := p.app.DB.Where(
		"organization_id = ? AND status = ? AND expires_at IS NOT NULL AND expires_at < ?",
		orgID, models.TransferStatusActive, now,
	).Find(&transfers).Error; err != nil {
		p.app.Log.Error("Failed to find expired transfers", "error", err, "org_id", orgID)
		return
	}

	closedCount := 0
	for _, transfer := range transfers {
		// Check if the assigned agent has been actively responding.
		// If so, extend the expiry deadline instead of auto-closing.
		deadline := transfer.SLA.ExpiresAt
		if deadline != nil && p.agentRespondedSince(transfer, deadline.Add(-time.Duration(settings.SLA.AutoCloseHours)*time.Hour)) {
			newExpiry := now.Add(time.Duration(settings.SLA.AutoCloseHours) * time.Hour)
			if err := p.app.DB.Model(&transfer).Update("expires_at", newExpiry).Error; err != nil {
				p.app.Log.Error("Failed to extend transfer expiry", "error", err, "transfer_id", transfer.ID)
			} else {
				p.app.Log.Info("Extended transfer expiry due to agent activity",
					"transfer_id", transfer.ID,
					"new_expires_at", newExpiry,
				)
			}
			// Also record first_response_at if not yet set
			p.app.UpdateSLAOnFirstResponse(&transfer)
			if transfer.SLA.FirstResponseAt != nil {
				p.app.DB.Model(&transfer).Update("first_response_at", transfer.SLA.FirstResponseAt)
			}
			continue
		}

		// Send auto-close message to customer if configured. Kept ahead of the
		// close, unchanged, per the SLA path's existing customer-message logic.
		if settings.SLA.AutoCloseMessage != "" {
			p.sendSLATextToCustomer(transfer, "SLA auto-close message", settings.SLA.AutoCloseMessage)
		}

		// Close and release atomically through the shared path so this close
		// gets the same side effects as every other — chatbot-tracking clear
		// and the lifecycle webhook — instead of a bare status update. Same
		// release rules as a manual close: an automatic close must not leave the
		// contact pinned to the agent who never answered.
		var toRelease *models.Contact
		var contact models.Contact
		if err := p.app.DB.First(&contact, "id = ?", transfer.ContactID).Error; err != nil {
			p.app.Log.Error("Failed to load contact for SLA auto-close; closing the attendance without releasing",
				"error", err, "contact_id", transfer.ContactID, "transfer_id", transfer.ID)
		} else {
			toRelease = &contact
		}

		if err := p.app.closeAttendance(&transfer, toRelease, map[string]any{
			"status":     models.TransferStatusExpired,
			"resumed_at": now,
			"notes":      transfer.Notes + "\n[Auto-closed: No agent response within SLA]",
		}, nil, "SLA auto-close", closeAttendanceOptions{webhookEvent: models.WebhookEventTransferResumed}); err != nil {
			p.app.Log.Error("Failed to auto-close expired transfer; left active for the next tick",
				"error", err, "transfer_id", transfer.ID)
			continue
		}
		transfer.Status = models.TransferStatusExpired

		closedCount++
		p.app.Log.Info("Transfer auto-closed due to expiry",
			"transfer_id", transfer.ID,
			"contact_id", transfer.ContactID,
			"expires_at", transfer.SLA.ExpiresAt,
		)

		// Broadcast update
		p.broadcastTransferUpdate(transfer, websocket.TypeTransferExpired)
	}

	if closedCount > 0 {
		p.app.Log.Info("Auto-closed expired transfers", "count", closedCount, "org_id", orgID)
	}
}

// escalateTransfers escalates transfers past their escalation deadline
func (p *SLAProcessor) escalateTransfers(orgID uuid.UUID, settings models.ChatbotSettings, now time.Time) {
	var transfers []models.AgentTransfer
	if err := p.app.DB.Where(
		"organization_id = ? AND status = ? AND sla_escalation_at IS NOT NULL AND sla_escalation_at < ? AND escalation_level < 2",
		orgID, models.TransferStatusActive, now,
	).Find(&transfers).Error; err != nil {
		p.app.Log.Error("Failed to find transfers for escalation", "error", err, "org_id", orgID)
		return
	}

	escalatedCount := 0
	for _, transfer := range transfers {
		// Anchor the escalation window at the customer's last incoming message
		// (or the transfer's start when the customer hasn't spoken since). The
		// agent is "responsive" only if they've replied *after* the customer's
		// latest message — so a conversation where both sides have wound down
		// stays in steady state instead of repeatedly warning the customer that
		// "we'll respond shortly" when there's nothing pending. Previous
		// behavior keyed off the escalation deadline minus EscalationMinutes,
		// which meant agent silence alone triggered the warning regardless of
		// whether the customer was actually waiting.
		since := p.customerLastSpokeAt(transfer)
		if p.agentRespondedSince(transfer, since) {
			newEscalation := now.Add(time.Duration(settings.SLA.EscalationMinutes) * time.Minute)
			if err := p.app.DB.Model(&transfer).Update("sla_escalation_at", newEscalation).Error; err != nil {
				p.app.Log.Error("Failed to extend transfer escalation", "error", err, "transfer_id", transfer.ID)
			} else {
				p.app.Log.Info("Extended transfer escalation — agent has replied since customer's last message",
					"transfer_id", transfer.ID,
					"new_escalation_at", newEscalation,
				)
			}
			// Also record first_response_at if not yet set
			p.app.UpdateSLAOnFirstResponse(&transfer)
			if transfer.SLA.FirstResponseAt != nil {
				p.app.DB.Model(&transfer).Update("first_response_at", transfer.SLA.FirstResponseAt)
			}
			continue
		}

		newLevel := transfer.SLA.EscalationLevel + 1

		// Update transfer
		updates := map[string]any{
			"escalation_level": newLevel,
			"escalated_at":     now,
		}

		// If not yet breached and past response deadline, mark as breached
		if !transfer.SLA.Breached && transfer.SLA.ResponseDeadline != nil && now.After(*transfer.SLA.ResponseDeadline) {
			updates["sla_breached"] = true
			updates["sla_breached_at"] = now
		}

		if err := p.app.DB.Model(&transfer).Updates(updates).Error; err != nil {
			p.app.Log.Error("Failed to escalate transfer", "error", err, "transfer_id", transfer.ID)
			continue
		}

		escalatedCount++
		p.app.Log.Warn("Transfer escalated",
			"transfer_id", transfer.ID,
			"contact_id", transfer.ContactID,
			"new_level", newLevel,
			"escalation_at", transfer.SLA.EscalationAt,
		)

		// Send notification to escalation contacts
		p.notifyEscalation(transfer, settings, newLevel)

		// Broadcast update
		p.broadcastTransferUpdate(transfer, websocket.TypeTransferEscalated)

		// Send warning message to customer if configured
		if newLevel == 1 && settings.SLA.WarningMessage != "" {
			p.sendSLATextToCustomer(transfer, "SLA warning message", settings.SLA.WarningMessage)
		}
	}

	if escalatedCount > 0 {
		p.app.Log.Info("Escalated transfers", "count", escalatedCount, "org_id", orgID)
	}
}

// markSLABreached marks transfers as SLA breached when past response deadline
func (p *SLAProcessor) markSLABreached(orgID uuid.UUID, now time.Time) {
	result := p.app.DB.Model(&models.AgentTransfer{}).Where(
		"organization_id = ? AND status = ? AND sla_breached = ? AND sla_response_deadline IS NOT NULL AND sla_response_deadline < ? AND agent_id IS NULL",
		orgID, models.TransferStatusActive, false, now,
	).Updates(map[string]any{
		"sla_breached":    true,
		"sla_breached_at": now,
	})

	if result.Error != nil {
		p.app.Log.Error("Failed to mark SLA breached", "error", result.Error, "org_id", orgID)
		return
	}

	if result.RowsAffected > 0 {
		p.app.Log.Warn("Marked transfers as SLA breached", "count", result.RowsAffected, "org_id", orgID)
	}
}

// notifyEscalation sends notifications to escalation contacts via WebSocket broadcast
func (p *SLAProcessor) notifyEscalation(transfer models.AgentTransfer, settings models.ChatbotSettings, level int) {
	if len(settings.SLA.EscalationNotifyIDs) == 0 {
		return
	}

	// Get contact info for the notification
	var contact models.Contact
	if err := p.app.DB.Where("id = ?", transfer.ContactID).First(&contact).Error; err != nil {
		p.app.Log.Error("Failed to load contact for escalation notification", "error", err)
		return
	}

	// Prepare notification payload
	levelName := "warning"
	if level >= 2 {
		levelName = "critical"
	}

	// Broadcast escalation notification to the organization
	// Escalation contacts will receive this via the org-wide broadcast
	contactName, phoneNumber := p.app.MaskContactFields(transfer.OrganizationID, contact.ProfileName, contact.PhoneNumber)

	payload := map[string]any{
		"id":                    transfer.ID.String(),
		"contact_id":            transfer.ContactID.String(),
		"contact_name":          contactName,
		"phone_number":          phoneNumber,
		"escalation_level":      level,
		"level_name":            levelName,
		"waiting_since":         transfer.TransferredAt.Format(time.RFC3339),
		"escalation_notify_ids": settings.SLA.EscalationNotifyIDs,
	}
	if transfer.TeamID != nil {
		payload["team_id"] = transfer.TeamID.String()
	}
	p.app.WSHub.BroadcastToAuthorizedViewers(transfer.OrganizationID, transfer.ContactID, websocket.WSMessage{
		Type:    websocket.TypeTransferEscalation,
		Payload: payload,
	})

	p.app.Log.Info("Escalation notification sent",
		"transfer_id", transfer.ID,
		"level", level,
		"notify_count", len(settings.SLA.EscalationNotifyIDs),
	)
}

// sendSLATextToCustomer sends an SLA-related text message to the customer.
func (p *SLAProcessor) sendSLATextToCustomer(transfer models.AgentTransfer, label, message string) {
	account, err := p.app.resolveWhatsAppAccount(transfer.OrganizationID, transfer.WhatsAppAccount)
	if err != nil {
		p.app.Log.Error("Failed to load WhatsApp account for "+label, "error", err)
		return
	}

	var contact models.Contact
	if err := p.app.DB.Where("id = ?", transfer.ContactID).First(&contact).Error; err != nil {
		p.app.Log.Error("Failed to load contact for "+label, "error", err)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if _, err := p.app.SendOutgoingMessage(ctx, OutgoingMessageRequest{
		Account: account,
		Contact: &contact,
		Type:    models.MessageTypeText,
		Content: message,
		Origin:  slaOrigin,
	}, SLASendOptions()); err != nil {
		p.app.Log.Error("Failed to send "+label, "error", err, "phone", transfer.PhoneNumber)
		return
	}

	p.app.Log.Info(label+" sent to customer", "phone", transfer.PhoneNumber, "transfer_id", transfer.ID)
}

// broadcastTransferUpdate broadcasts transfer update via WebSocket
func (p *SLAProcessor) broadcastTransferUpdate(transfer models.AgentTransfer, wsType string) {
	// Get contact info
	var contact models.Contact
	p.app.DB.Where("id = ?", transfer.ContactID).First(&contact)

	contactName, phoneNumber := p.app.MaskContactFields(transfer.OrganizationID, contact.ProfileName, contact.PhoneNumber)

	p.app.WSHub.BroadcastToAuthorizedViewers(transfer.OrganizationID, transfer.ContactID, websocket.WSMessage{
		Type: wsType,
		Payload: map[string]any{
			"id":               transfer.ID.String(),
			"contact_id":       transfer.ContactID.String(),
			"contact_name":     contactName,
			"phone_number":     phoneNumber,
			"status":           transfer.Status,
			"escalation_level": transfer.SLA.EscalationLevel,
			"sla_breached":     transfer.SLA.Breached,
		},
	})
}

// customerLastSpokeAt returns when the contact most recently sent an
// incoming message, falling back to the transfer's start when they
// haven't messaged since. Anchors the escalation window at the customer's
// latest activity so escalation only fires when there's an outstanding
// question.
func (p *SLAProcessor) customerLastSpokeAt(transfer models.AgentTransfer) time.Time {
	var t time.Time
	p.app.DB.Model(&models.Message{}).
		Where("contact_id = ? AND direction = ?", transfer.ContactID, models.DirectionIncoming).
		Select("MAX(created_at)").
		Scan(&t)
	if t.Before(transfer.TransferredAt) {
		return transfer.TransferredAt
	}
	return t
}

// agentRespondedSince checks if the assigned agent sent an outgoing message
// after the given timestamp. This is used to detect active agent conversations
// so that SLA deadlines can be extended instead of firing warnings/auto-close.
func (p *SLAProcessor) agentRespondedSince(transfer models.AgentTransfer, since time.Time) bool {
	if transfer.AgentID == nil {
		return false
	}

	var count int64
	p.app.DB.Model(&models.Message{}).
		Where("contact_id = ? AND sent_by_user_id = ? AND direction = ? AND created_at > ?",
			transfer.ContactID, *transfer.AgentID, models.DirectionOutgoing, since,
		).Count(&count)

	return count > 0
}

// SetSLADeadlines sets SLA deadlines on a new transfer based on settings
func (a *App) SetSLADeadlines(transfer *models.AgentTransfer, settings *models.ChatbotSettings) {
	if !settings.SLA.Enabled {
		return
	}

	now := time.Now()

	// Response deadline (time to pick up)
	if settings.SLA.ResponseMinutes > 0 {
		deadline := now.Add(time.Duration(settings.SLA.ResponseMinutes) * time.Minute)
		transfer.SLA.ResponseDeadline = &deadline
	}

	// Resolution deadline
	if settings.SLA.ResolutionMinutes > 0 {
		deadline := now.Add(time.Duration(settings.SLA.ResolutionMinutes) * time.Minute)
		transfer.SLA.ResolutionDeadline = &deadline
	}

	// Escalation deadline
	if settings.SLA.EscalationMinutes > 0 {
		deadline := now.Add(time.Duration(settings.SLA.EscalationMinutes) * time.Minute)
		transfer.SLA.EscalationAt = &deadline
	}

	// Expiry deadline (auto-close)
	if settings.SLA.AutoCloseHours > 0 {
		deadline := now.Add(time.Duration(settings.SLA.AutoCloseHours) * time.Hour)
		transfer.SLA.ExpiresAt = &deadline
	}

	a.Log.Debug("SLA deadlines set",
		"transfer_id", transfer.ID,
		"response_deadline", transfer.SLA.ResponseDeadline,
		"escalation_at", transfer.SLA.EscalationAt,
		"expires_at", transfer.SLA.ExpiresAt,
	)
}

// UpdateSLAOnPickup updates SLA tracking when a transfer is picked up.
//
// picked_up_at is the FIRST pickup from the queue and is never rewritten: a
// transfer returned to the queue (agent away, released) and picked again keeps
// the original instant, and a breach already recorded is not re-evaluated. The
// wait of each later ownership belongs to the ownership history, not to this
// field. Callers may call it unconditionally.
func (a *App) UpdateSLAOnPickup(transfer *models.AgentTransfer) {
	if transfer.SLA.PickedUpAt != nil {
		return
	}
	now := time.Now()
	transfer.SLA.PickedUpAt = &now

	// Check if SLA was breached (picked up after response deadline)
	if transfer.SLA.ResponseDeadline != nil && now.After(*transfer.SLA.ResponseDeadline) {
		transfer.SLA.Breached = true
		transfer.SLA.BreachedAt = &now
	}
}

// UpdateSLAOnFirstResponse updates SLA tracking when agent sends first response
func (a *App) UpdateSLAOnFirstResponse(transfer *models.AgentTransfer) {
	if transfer.SLA.FirstResponseAt != nil {
		return // Already responded
	}

	now := time.Now()
	transfer.SLA.FirstResponseAt = &now
}

// processClientInactivity handles client inactivity reminders and auto-close for chatbot conversations only
func (p *SLAProcessor) processClientInactivity(orgID uuid.UUID, settings models.ChatbotSettings, now time.Time) {
	// Find contacts where chatbot has sent a message and is waiting for client response
	var contacts []models.Contact
	if err := p.app.DB.Where(
		"organization_id = ? AND chatbot_last_message_at IS NOT NULL",
		orgID,
	).Find(&contacts).Error; err != nil {
		p.app.Log.Error("Failed to find contacts for client inactivity check", "error", err, "org_id", orgID)
		return
	}

	for _, contact := range contacts {
		// Skip if contact has an active agent transfer
		if p.app.hasActiveAgentTransfer(orgID, contact.ID) {
			continue
		}

		// Calculate time since chatbot's last message
		timeSinceChatbotMsg := now.Sub(*contact.ChatbotLastMessageAt)

		// Check if we should auto-close (takes precedence over reminder)
		if settings.ClientInactivity.AutoCloseMinutes > 0 {
			autoCloseThreshold := time.Duration(settings.ClientInactivity.AutoCloseMinutes) * time.Minute
			if timeSinceChatbotMsg >= autoCloseThreshold {
				p.autoCloseChatbotSession(contact, settings)
				continue
			}
		}

		// Check if we should send reminder
		if settings.ClientInactivity.ReminderMinutes > 0 && !contact.ChatbotReminderSent {
			reminderThreshold := time.Duration(settings.ClientInactivity.ReminderMinutes) * time.Minute
			if timeSinceChatbotMsg >= reminderThreshold {
				p.sendChatbotReminder(contact, settings)
			}
		}
	}
}

// closeInactiveAttendances closes human attendances with no message in either
// direction for AutoCloseMinutes, then applies the same release rules as a
// manual close.
//
// processClientInactivity cannot cover this: it selects on
// chatbot_last_message_at, which ClearContactChatbotTracking zeroes the moment
// a contact moves to a human — so attendances never entered that loop. Here the
// anchor is Contact.LastMessageAt, which is what "no interaction" means in a
// conversation between people.
//
// The attendance itself must also be older than the threshold. Opening one
// writes no message — neither CreateAgentTransfer nor PickNextTransfer touches
// last_message_at — so anchoring on the contact alone would close an
// attendance an agent opened seconds ago on a conversation that happened to be
// quiet, and tell the customer they had been inactive. This is the equivalent
// of the agentRespondedSince guard autoCloseExpiredTransfers uses.
//
// transferred_at is not enough on its own: a transfer can sit in a queue for
// an hour before an agent picks it up, and PickNextTransfer / AssignAgentTransfer
// record the pickup in picked_up_at without touching transferred_at. Guarding
// on transferred_at alone would close an attendance the moment an agent takes
// it off a queue that filled up long ago — the agent-age must therefore be the
// most recent of transferred_at and picked_up_at, so a just-picked-up
// attendance is spared even when the transfer itself is old.
func (p *SLAProcessor) closeInactiveAttendances(orgID uuid.UUID, settings models.ChatbotSettings, now time.Time) {
	if settings.ClientInactivity.AutoCloseMinutes <= 0 {
		return
	}

	threshold := now.Add(-time.Duration(settings.ClientInactivity.AutoCloseMinutes) * time.Minute)

	var transfers []models.AgentTransfer
	if err := p.app.DB.
		Joins("JOIN contacts ON contacts.id = agent_transfers.contact_id AND contacts.deleted_at IS NULL").
		Where("agent_transfers.organization_id = ? AND agent_transfers.status = ?",
			orgID, models.TransferStatusActive).
		Where("agent_transfers.transferred_at < ?", threshold).
		Where("(agent_transfers.picked_up_at IS NULL OR agent_transfers.picked_up_at < ?)", threshold).
		Where("contacts.last_message_at IS NOT NULL AND contacts.last_message_at < ?", threshold).
		Find(&transfers).Error; err != nil {
		p.app.Log.Error("Failed to find inactive attendances", "error", err, "org_id", orgID)
		return
	}

	for i := range transfers {
		transfer := transfers[i]

		var toRelease *models.Contact
		var contact models.Contact
		if err := p.app.DB.First(&contact, "id = ?", transfer.ContactID).Error; err != nil {
			p.app.Log.Error("Failed to load contact for inactivity close; closing the attendance without releasing",
				"error", err, "org_id", orgID, "contact_id", transfer.ContactID, "transfer_id", transfer.ID)
		} else {
			toRelease = &contact
		}

		// Close and release atomically. A failure leaves the attendance active
		// so the next tick retries it, and must not abort the rest of the batch.
		if err := p.app.closeAttendance(&transfer, toRelease, map[string]any{
			"status":     models.TransferStatusExpired,
			"resumed_at": now,
			"notes":      transfer.Notes + "\n[Auto-closed: no interaction within the inactivity window]",
		}, nil, "inactivity auto-close", closeAttendanceOptions{webhookEvent: models.WebhookEventTransferResumed}); err != nil {
			p.app.Log.Error("Failed to close inactive attendance; left active for the next tick",
				"error", err, "org_id", orgID, "contact_id", transfer.ContactID, "transfer_id", transfer.ID)
			continue
		}
		transfer.Status = models.TransferStatusExpired

		// Sent only after the close committed, so a rolled-back attempt never
		// tells the customer a conversation was closed that is still open.
		if settings.ClientInactivity.AutoCloseMessage != "" {
			p.sendSLATextToCustomer(transfer, "inactivity auto-close message", settings.ClientInactivity.AutoCloseMessage)
		}

		p.broadcastTransferUpdate(transfer, websocket.TypeTransferExpired)
	}
}

// sendChatbotReminder sends a reminder message to an inactive client during chatbot conversation
func (p *SLAProcessor) sendChatbotReminder(contact models.Contact, settings models.ChatbotSettings) {
	if settings.ClientInactivity.ReminderMessage == "" {
		return
	}

	// Get WhatsApp account
	account, err := p.app.resolveWhatsAppAccount(contact.OrganizationID, contact.WhatsAppAccount)
	if err != nil {
		p.app.Log.Error("Failed to load WhatsApp account for chatbot reminder", "error", err)
		return
	}

	// Send using unified message sender
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	_, err = p.app.SendOutgoingMessage(ctx, OutgoingMessageRequest{
		Account: account,
		Contact: &contact,
		Type:    models.MessageTypeText,
		Content: settings.ClientInactivity.ReminderMessage,
		Origin:  slaOrigin,
	}, SLASendOptions())

	if err != nil {
		p.app.Log.Error("Failed to send chatbot reminder message", "error", err, "phone", contact.PhoneNumber)
		return
	}

	// Mark reminder as sent
	if err := p.app.DB.Model(&contact).Update("chatbot_reminder_sent", true).Error; err != nil {
		p.app.Log.Error("Failed to update chatbot_reminder_sent", "error", err, "contact_id", contact.ID)
	}

	p.app.Log.Info("Chatbot reminder sent",
		"contact_id", contact.ID,
		"phone", contact.PhoneNumber,
		"inactive_since", contact.ChatbotLastMessageAt,
	)
}

// autoCloseChatbotSession closes a chatbot session due to client inactivity
func (p *SLAProcessor) autoCloseChatbotSession(contact models.Contact, settings models.ChatbotSettings) {
	// Save the timestamp before clearing for logging
	var inactiveSince time.Time
	if contact.ChatbotLastMessageAt != nil {
		inactiveSince = *contact.ChatbotLastMessageAt
	}

	// Send auto-close message if configured
	if settings.ClientInactivity.AutoCloseMessage != "" {
		if account, err := p.app.resolveWhatsAppAccount(contact.OrganizationID, contact.WhatsAppAccount); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()

			_, err := p.app.SendOutgoingMessage(ctx, OutgoingMessageRequest{
				Account: account,
				Contact: &contact,
				Type:    models.MessageTypeText,
				Content: settings.ClientInactivity.AutoCloseMessage,
				Origin:  slaOrigin,
			}, SLASendOptions())

			if err != nil {
				p.app.Log.Error("Failed to send chatbot auto-close message", "error", err, "phone", contact.PhoneNumber)
			}
		}
	}

	// Clear chatbot tracking fields to close the session
	if err := p.app.DB.Model(&contact).Updates(map[string]any{
		"chatbot_last_message_at": nil,
		"chatbot_reminder_sent":   false,
	}).Error; err != nil {
		p.app.Log.Error("Failed to close chatbot session for client inactivity", "error", err, "contact_id", contact.ID)
		return
	}

	p.app.Log.Info("Chatbot session closed due to client inactivity",
		"contact_id", contact.ID,
		"phone", contact.PhoneNumber,
		"inactive_since", inactiveSince,
	)
}

// UpdateContactChatbotMessage updates the chatbot last message timestamp for a contact
func (a *App) UpdateContactChatbotMessage(contactID uuid.UUID) {
	now := time.Now().UTC()
	a.DB.Model(&models.Contact{}).Where("id = ?", contactID).Updates(map[string]any{
		"chatbot_last_message_at": now,
		"chatbot_reminder_sent":   false,
	})
}

// ClearContactChatbotTracking clears chatbot tracking when client replies or is transferred
func (a *App) ClearContactChatbotTracking(contactID uuid.UUID) {
	a.DB.Model(&models.Contact{}).
		Where("id = ?", contactID).
		Updates(map[string]any{
			"chatbot_last_message_at": nil,
			"chatbot_reminder_sent":   false,
		})
}

// processOccurrenceSLA marks breached=true/breached_at=now for occurrences
// past their response or resolution deadline. It only marks — no auto-close,
// no escalation, no notification for occurrences in this phase (see the
// approved spec's non-objectives).
func (p *SLAProcessor) processOccurrenceSLA(orgID uuid.UUID, now time.Time) {
	// Response breach: past the response deadline, no public reply yet, not
	// already marked breached (this call runs every tick — without the
	// sla_breached=false guard it would rewrite breached_at forever).
	//
	// first_response_at is the SLATracking.FirstResponseAt column (embedded in
	// Occurrence's SLA field, not a separate top-level column) — raw SQL still
	// addresses it by its column name.
	if err := p.app.DB.Model(&models.Occurrence{}).
		Where("organization_id = ? AND kind <> ? AND sla_response_deadline < ? AND first_response_at IS NULL AND sla_breached = ?",
			orgID, models.OccurrenceKindInternal, now, false).
		Updates(map[string]any{"sla_breached": true, "sla_breached_at": now}).Error; err != nil {
		p.app.Log.Error("Failed to mark occurrence response SLA breach", "error", err, "organization_id", orgID)
	}

	// Resolution breach: past the resolution deadline, still open (closed_at
	// nil), not already marked.
	if err := p.app.DB.Model(&models.Occurrence{}).
		Where("organization_id = ? AND sla_resolution_deadline < ? AND closed_at IS NULL AND sla_breached = ?",
			orgID, now, false).
		Updates(map[string]any{"sla_breached": true, "sla_breached_at": now}).Error; err != nil {
		p.app.Log.Error("Failed to mark occurrence resolution SLA breach", "error", err, "organization_id", orgID)
	}
}

// salesSLAOverdueCondition is THE sales SLA rule, written once: the summary counts it live and the processor keeps
// the sla_breached mark in step with it. One placeholder: now. An open, live deal in a live stage with sla_days is
// overdue when now is strictly after its reference + sla_days calendar days. The reference is the stage change, or
// the opening when a legacy path left stage_changed_at zero/earlier. Never reads the legacy enum column.
const salesSLAOverdueCondition = `sales_opportunities.status = '` + string(models.SalesOpportunityStatusAberta) + `'
	AND sales_opportunities.deleted_at IS NULL
	AND EXISTS (SELECT 1 FROM crm_stages s
		WHERE s.id = sales_opportunities.stage_id AND s.deleted_at IS NULL AND s.sla_days IS NOT NULL
		  AND ?::timestamptz > GREATEST(sales_opportunities.stage_changed_at, sales_opportunities.opened_at) + s.sla_days * interval '1 day')`

// processSalesOpportunitySLA keeps sla_breached in step with salesSLAOverdueCondition: one UPDATE marks what is
// now overdue, another clears what no longer is (a stage got more days or lost its SLA). Each re-checks its WHERE
// on the locked row, so a stage move committed meanwhile (which writes sla_breached=false itself) is never undone.
// Only the mark, its time and updated_at are written — no auto-close, no escalation.
func (p *SLAProcessor) processSalesOpportunitySLA(orgID uuid.UUID, now time.Time) {
	if err := p.app.DB.Exec(`UPDATE sales_opportunities SET sla_breached = true, sla_breached_at = ?, updated_at = ?
		WHERE organization_id = ? AND sla_breached = false AND `+salesSLAOverdueCondition,
		now, now, orgID, now).Error; err != nil {
		p.app.Log.Error("Failed to mark sales opportunity SLA breach", "error", err, "organization_id", orgID)
	}
	if err := p.app.DB.Exec(`UPDATE sales_opportunities SET sla_breached = false, sla_breached_at = NULL, updated_at = ?
		WHERE organization_id = ? AND sla_breached = true AND status = ? AND NOT (`+salesSLAOverdueCondition+`)`,
		now, orgID, models.SalesOpportunityStatusAberta, now).Error; err != nil {
		p.app.Log.Error("Failed to clear sales opportunity SLA breach", "error", err, "organization_id", orgID)
	}
}

// slaOrigin attributes SLA/inactivity notices to the system in the consumption ledger.
var slaOrigin = usage.Origin{ActorType: usage.ActorSystem, Detail: "sla"}
