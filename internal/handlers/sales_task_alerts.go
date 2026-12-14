package handlers

import (
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/internal/websocket"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

// Overdue-task alerts for the header bell. The SLA processor's minute tick calls raiseSalesTaskAlerts for every
// organization (no SLA switch: a seller's own task is not an SLA feature). The first pass after the server starts
// (a deploy, typically) records the backlog of already-overdue tasks silently: no sound, no toasts; only tasks
// that fall due afterwards are pushed. An alert is raised once per
// (opportunity, seller, due time) and is shown only while it still describes the opportunity: open, still
// assigned to that seller, task not rescheduled. Done, rescheduled or reassigned tasks simply drop out of the list.

// SalesTaskAlertItem is the API shape of one alert, and of each item in the WebSocket push.
type SalesTaskAlertItem struct {
	ID                 uuid.UUID  `json:"id"`
	CreatedAt          time.Time  `json:"created_at"`
	SeenAt             *time.Time `json:"seen_at,omitempty"`
	SalesOpportunityID uuid.UUID  `json:"sales_opportunity_id"`
	OpportunityNumber  string     `json:"opportunity_number"`
	ContactName        string     `json:"contact_name"`
	TaskAt             time.Time  `json:"task_at"`
	TaskNote           string     `json:"task_note"`
}

const salesTaskAlertItemSQL = `a.id, a.created_at, a.seen_at, a.sales_opportunity_id, a.task_at,
	o.opportunity_number, o.next_task_note AS task_note,
	COALESCE(NULLIF(c.profile_name, ''), c.phone_number, '') AS contact_name`

// raiseSalesTaskAlerts creates the alerts for tasks that became overdue up to now and, when notify is set, pushes
// each seller their new ones. Returns how many were created and how many were pushed.
func (a *App) raiseSalesTaskAlerts(now time.Time, notify bool) (created, pushed int, err error) {
	var rows []struct {
		OrganizationID uuid.UUID
		UserID         uuid.UUID
		SalesTaskAlertItem
	}
	err = a.DB.Raw(`WITH a AS (
			INSERT INTO sales_task_alerts (id, organization_id, user_id, sales_opportunity_id, task_at, created_at, updated_at)
			SELECT gen_random_uuid(), o.organization_id, o.assigned_user_id, o.id, o.next_task_at, now(), now()
			FROM sales_opportunities o
			WHERE o.status = ? AND o.next_task_at IS NOT NULL AND o.next_task_at <= ?
			  AND o.assigned_user_id IS NOT NULL AND o.deleted_at IS NULL
			ON CONFLICT (sales_opportunity_id, user_id, task_at) DO NOTHING
			RETURNING *)
		SELECT a.organization_id, a.user_id, `+salesTaskAlertItemSQL+`
		FROM a JOIN sales_opportunities o ON o.id = a.sales_opportunity_id
		LEFT JOIN contacts c ON c.id = o.contact_id
		ORDER BY a.task_at`, models.SalesOpportunityStatusAberta, now).Scan(&rows).Error
	if err != nil {
		return 0, 0, err
	}
	if !notify {
		return len(rows), 0, nil
	}
	if a.WSHub != nil {
		type key struct{ org, user uuid.UUID }
		byUser := map[key][]SalesTaskAlertItem{}
		for _, r := range rows {
			k := key{r.OrganizationID, r.UserID}
			byUser[k] = append(byUser[k], r.SalesTaskAlertItem)
		}
		for k, items := range byUser {
			a.WSHub.BroadcastToUser(k.org, k.user, websocket.WSMessage{Type: websocket.TypeSalesTaskAlert, Payload: map[string]any{"alerts": items}})
		}
	}
	return len(rows), len(rows), nil
}

// ListSalesTaskAlerts returns the caller's pending overdue-task alerts that still hold (see above).
func (a *App) ListSalesTaskAlerts(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSalesOpportunities, models.ActionRead)
	if err != nil {
		return nil
	}
	items := []SalesTaskAlertItem{}
	if err := a.DB.Raw(`SELECT `+salesTaskAlertItemSQL+`
		FROM sales_task_alerts a
		JOIN sales_opportunities o ON o.id = a.sales_opportunity_id
		LEFT JOIN contacts c ON c.id = o.contact_id
		WHERE a.organization_id = ? AND a.user_id = ? AND a.dismissed_at IS NULL AND a.deleted_at IS NULL
		  AND o.deleted_at IS NULL AND o.status = ? AND o.assigned_user_id = a.user_id AND o.next_task_at = a.task_at
		ORDER BY a.created_at DESC, a.task_at DESC
		LIMIT 50`, orgID, userID, models.SalesOpportunityStatusAberta).Scan(&items).Error; err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to load alerts", nil, "")
	}
	unseen := 0
	for _, it := range items {
		if it.SeenAt == nil {
			unseen++
		}
	}
	return r.SendEnvelope(map[string]any{"alerts": items, "unseen": unseen})
}

// MarkSalesTaskAlertsSeen flips the caller's unseen alerts to seen.
func (a *App) MarkSalesTaskAlertsSeen(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSalesOpportunities, models.ActionRead)
	if err != nil {
		return nil
	}
	a.DB.Model(&models.SalesTaskAlert{}).
		Where("organization_id = ? AND user_id = ? AND seen_at IS NULL", orgID, userID).
		Update("seen_at", time.Now())
	return r.SendEnvelope(map[string]string{"status": "seen"})
}

// MarkSalesTaskAlertSeen marks one of the caller's alerts seen (opening it from the bell).
func (a *App) MarkSalesTaskAlertSeen(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSalesOpportunities, models.ActionRead)
	if err != nil {
		return nil
	}
	id, err := parsePathUUID(r, "id", "alert")
	if err != nil {
		return nil
	}
	res := a.DB.Model(&models.SalesTaskAlert{}).
		Where("id = ? AND organization_id = ? AND user_id = ?", id, orgID, userID).
		Where("seen_at IS NULL").Update("seen_at", time.Now())
	if res.Error != nil {
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to update alert", nil, "")
	}
	if res.RowsAffected == 0 {
		var n int64
		a.DB.Model(&models.SalesTaskAlert{}).Where("id = ? AND organization_id = ? AND user_id = ?", id, orgID, userID).Count(&n)
		if n == 0 {
			return r.SendErrorEnvelope(fasthttp.StatusNotFound, "Alert not found", nil, "")
		}
	}
	return r.SendEnvelope(map[string]string{"status": "seen"})
}

// DismissSalesTaskAlert dismisses one of the caller's alerts.
func (a *App) DismissSalesTaskAlert(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSalesOpportunities, models.ActionRead)
	if err != nil {
		return nil
	}
	id, err := parsePathUUID(r, "id", "alert")
	if err != nil {
		return nil
	}
	res := a.DB.Model(&models.SalesTaskAlert{}).
		Where("id = ? AND organization_id = ? AND user_id = ?", id, orgID, userID).
		Update("dismissed_at", time.Now())
	if res.RowsAffected == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, "Alert not found", nil, "")
	}
	return r.SendEnvelope(map[string]string{"status": "dismissed"})
}

// DismissAllSalesTaskAlerts dismisses everything pending for the caller.
func (a *App) DismissAllSalesTaskAlerts(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSalesOpportunities, models.ActionRead)
	if err != nil {
		return nil
	}
	a.DB.Model(&models.SalesTaskAlert{}).
		Where("organization_id = ? AND user_id = ? AND dismissed_at IS NULL", orgID, userID).
		Update("dismissed_at", time.Now())
	return r.SendEnvelope(map[string]string{"status": "dismissed"})
}
