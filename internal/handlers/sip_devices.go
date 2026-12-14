package handlers

import (
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	sipMaxDevices = 5     // per user: the least used ones make room
	sipMaxSDP     = 65536 // an audio answer takes 2 to 4 KB
)

// sipDeviceSince: a phone not seen since this moment has lost its login, so it would ring
// without being able to answer.
func (a *App) sipDeviceSince() time.Time { return time.Now().Add(-a.refreshLife()) }

// RegisterSIPDevice records the phone the caller is using. The app calls it every time it
// opens, which also keeps the phone from expiring.
func (a *App) RegisterSIPDevice(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSIPCalls, models.ActionRead)
	if err != nil {
		return nil
	}
	var req struct {
		Token string `json:"token"`
		Name  string `json:"name"`
	}
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}
	req.Token, req.Name = strings.TrimSpace(req.Token), strings.TrimSpace(req.Name)
	session := string(r.RequestCtx.Request.Header.Cookie(cookieSessionName))
	if req.Token == "" || len(req.Token) > 2048 || len(req.Name) > 100 || len(session) > 100 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "A valid token is required", nil, "")
	}

	var saved models.SIPDevice
	err = a.DB.Transaction(func(tx *gorm.DB) error {
		// The token is the installation: whoever logged in last on that phone owns it.
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "token"}},
			DoUpdates: clause.AssignmentColumns([]string{"organization_id", "user_id", "name", "session_id", "last_seen_at", "updated_at"}),
		}).Create(&models.SIPDevice{
			OrganizationID: orgID, UserID: userID, Token: req.Token, Name: req.Name, SessionID: session, LastSeenAt: time.Now(),
		}).Error; err != nil {
			return err
		}
		if err := tx.First(&saved, "token = ?", req.Token).Error; err != nil {
			return err
		}
		var extra []uuid.UUID
		if err := tx.Model(&models.SIPDevice{}).Where("user_id = ?", userID).
			Order("last_seen_at DESC").Offset(sipMaxDevices).Pluck("id", &extra).Error; err != nil || len(extra) == 0 {
			return err
		}
		return tx.Unscoped().Delete(&models.SIPDevice{}, "id IN ?", extra).Error
	})
	if err != nil {
		a.Log.Error("Failed to register softphone device", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to register the device", nil, "")
	}
	a.SIPGateway.Kick()
	return r.SendEnvelope(map[string]any{"id": saved.ID, "push_enabled": a.SIPGateway != nil})
}

// DeleteSIPDevice stops calls from ringing on one of the caller's phones.
func (a *App) DeleteSIPDevice(r *fastglue.Request) error {
	orgID, userID, err := a.getOrgAndUserID(r)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusUnauthorized, "Unauthorized", nil, "")
	}
	id, err := parsePathUUID(r, "id", "device")
	if err != nil {
		return nil
	}
	res := a.DB.Unscoped().Where("id = ? AND organization_id = ? AND user_id = ?", id, orgID, userID).Delete(&models.SIPDevice{})
	if res.Error != nil {
		a.Log.Error("Failed to delete softphone device", "error", res.Error)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to delete the device", nil, "")
	}
	if res.RowsAffected == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, "Device not found", nil, "")
	}
	a.SIPGateway.Kick()
	return r.SendEnvelope(map[string]any{"deleted": true})
}

// forgetSessionDevices: logging out of the app stops calls from ringing on that phone.
func (a *App) forgetSessionDevices(userID uuid.UUID, sessionID string) {
	if sessionID == "" {
		return
	}
	res := a.DB.Unscoped().Where("user_id = ? AND session_id = ?", userID, sessionID).Delete(&models.SIPDevice{})
	if res.Error != nil {
		a.Log.Error("Failed to forget the devices of a session", "error", res.Error)
	}
	if res.RowsAffected > 0 {
		a.SIPGateway.Kick()
	}
}

// withSIPOffer runs do on the call in the path, for one of the caller's own phones, and
// answers with what it returns.
func (a *App) withSIPOffer(r *fastglue.Request, device uuid.UUID, do func(line *sipLine, callID string) (any, error)) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSIPCalls, models.ActionRead)
	if err != nil {
		return nil
	}
	res := a.DB.Model(&models.SIPDevice{}).Where("id = ? AND organization_id = ? AND user_id = ?", device, orgID, userID).
		Update("last_seen_at", time.Now())
	if res.Error != nil {
		a.Log.Error("Failed to load softphone device", "error", res.Error)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to load the device", nil, "")
	}
	if res.RowsAffected == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusForbidden, "Unknown device", nil, "")
	}
	callID, _ := r.RequestCtx.UserValue("id").(string)
	line := a.SIPGateway.lineOf(orgID, userID)
	if line == nil || callID == "" {
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, "The call is over", nil, "")
	}
	out, err := do(line, callID)
	switch {
	case errors.Is(err, errSIPCallOver):
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, "The call is over", nil, "")
	case errors.Is(err, errSIPElsewhere):
		return r.SendErrorEnvelope(fasthttp.StatusConflict, "Answered on another device", nil, "")
	case err != nil:
		a.Log.Warn("The provider did not accept the answer of a phone", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusBadGateway, "The provider did not accept the call", nil, "")
	}
	return r.SendEnvelope(out)
}

// GetSIPOffer returns the provider's SDP of a ringing call to the phone that will answer it.
func (a *App) GetSIPOffer(r *fastglue.Request) error {
	r.RequestCtx.Response.Header.Set("Cache-Control", "no-store")
	device, err := uuid.Parse(string(r.RequestCtx.QueryArgs().Peek("device_id")))
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "device_id is required", nil, "")
	}
	return a.withSIPOffer(r, device, func(line *sipLine, callID string) (any, error) {
		c, err := line.offer(callID, device)
		return map[string]any{"call_id": c.id, "sdp": c.sdp, "caller_number": c.number, "caller_name": c.name}, err
	})
}

type sipPhoneRequest struct {
	DeviceID uuid.UUID `json:"device_id"`
	SDP      string    `json:"sdp"`
}

// AnswerSIPOffer answers a ringing call with the SDP of the phone. The first one wins.
func (a *App) AnswerSIPOffer(r *fastglue.Request) error {
	var req sipPhoneRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}
	if !strings.HasPrefix(req.SDP, "v=0") || len(req.SDP) > sipMaxSDP {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "A valid sdp is required", nil, "")
	}
	return a.withSIPOffer(r, req.DeviceID, func(line *sipLine, callID string) (any, error) {
		return map[string]any{"answered": true}, line.answer(callID, req.DeviceID, req.SDP)
	})
}

// HangupSIPOffer refuses a ringing call or ends the one the phone has.
func (a *App) HangupSIPOffer(r *fastglue.Request) error {
	var req sipPhoneRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}
	return a.withSIPOffer(r, req.DeviceID, func(line *sipLine, callID string) (any, error) {
		return map[string]any{"ended": true}, line.hangup(callID, req.DeviceID)
	})
}
