package handlers

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/crypto"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

var (
	sipDomainRe   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,252}[A-Za-z0-9])?$`)
	sipUsernameRe = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,100}$`)
)

type sipExtensionRequest struct {
	UserID      uuid.UUID `json:"user_id"`
	WSSURL      string    `json:"wss_url"`
	Domain      string    `json:"domain"`
	Username    string    `json:"username"`
	Password    string    `json:"password"` // write-only; empty on update keeps the stored one
	DisplayName string    `json:"display_name"`
	Enabled     bool      `json:"enabled"`
}

// sipExtensionResponse is what the administration API returns. The password is
// never part of it, not even masked.
type sipExtensionResponse struct {
	models.SIPExtension
	UserName string `json:"user_name"`
}

func sipExtensionDTO(e models.SIPExtension) sipExtensionResponse {
	out := sipExtensionResponse{SIPExtension: e}
	if e.User != nil {
		out.UserName = e.User.FullName
	}
	return out
}

// normalize trims and validates the request; it returns an error message or "".
func (q *sipExtensionRequest) normalize() string {
	q.WSSURL, q.Domain = strings.TrimSpace(q.WSSURL), strings.TrimSpace(q.Domain)
	q.Username, q.DisplayName = strings.TrimSpace(q.Username), strings.TrimSpace(q.DisplayName)
	u, err := url.Parse(q.WSSURL)
	switch {
	case q.UserID == uuid.Nil:
		return "user_id is required"
	case err != nil || u.Scheme != "wss" || u.Hostname() == "" || u.User != nil || len(q.WSSURL) > 255:
		return "wss_url must be a wss:// address"
	case !sipDomainRe.MatchString(q.Domain):
		return "Invalid domain"
	case !sipUsernameRe.MatchString(q.Username):
		return "Invalid username"
	case len(q.Password) > 200:
		return "Password is too long"
	case len([]rune(q.DisplayName)) > 100:
		return "display_name is too long"
	}
	return ""
}

// ListSIPExtensions returns the organization's extensions, without passwords.
func (a *App) ListSIPExtensions(r *fastglue.Request) error {
	orgID, _, err := a.requireAuth(r, models.ResourceSIPExtensions, models.ActionRead)
	if err != nil {
		return nil
	}
	var rows []models.SIPExtension
	if err := a.DB.Preload("User").Where("organization_id = ?", orgID).Order("username ASC").Find(&rows).Error; err != nil {
		a.Log.Error("Failed to list softphone extensions", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to load extensions", nil, "")
	}
	out := make([]sipExtensionResponse, len(rows))
	for i, e := range rows {
		out[i] = sipExtensionDTO(e)
	}
	return r.SendEnvelope(map[string]any{"extensions": out})
}

// CreateSIPExtension registers the extension of one agent.
func (a *App) CreateSIPExtension(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSIPExtensions, models.ActionWrite)
	if err != nil {
		return nil
	}
	return a.saveSIPExtension(r, orgID, userID, nil)
}

// UpdateSIPExtension edits an extension; an empty password keeps the stored one.
func (a *App) UpdateSIPExtension(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSIPExtensions, models.ActionWrite)
	if err != nil {
		return nil
	}
	id, err := parsePathUUID(r, "id", "extension")
	if err != nil {
		return nil
	}
	ext, err := findByIDAndOrg[models.SIPExtension](a.DB, r, id, orgID, "Extension")
	if err != nil {
		return nil
	}
	return a.saveSIPExtension(r, orgID, userID, ext)
}

func (a *App) saveSIPExtension(r *fastglue.Request, orgID, actorID uuid.UUID, current *models.SIPExtension) error {
	var req sipExtensionRequest
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}
	if msg := req.normalize(); msg != "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, msg, nil, "")
	}
	if current == nil && req.Password == "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "password is required", nil, "")
	}
	// The stored password goes to the browser of whoever owns the extension and to the
	// address in wss_url. Changing either without typing it again would let an
	// administrator who does not know the password redirect it to themselves.
	if current != nil && req.Password == "" &&
		(current.UserID != req.UserID || current.WSSURL != req.WSSURL || current.Domain != req.Domain || current.Username != req.Username) {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "password is required when the user, server, domain or extension changes", nil, "")
	}

	var member int64
	if err := a.DB.Model(&models.UserOrganization{}).
		Where("organization_id = ? AND user_id = ?", orgID, req.UserID).Count(&member).Error; err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to save extension", nil, "")
	}
	if member == 0 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "The user does not belong to this organization", nil, "")
	}

	ext := models.SIPExtension{OrganizationID: orgID}
	var before any
	if current != nil {
		ext = *current
		before = *current
	}
	ext.UserID, ext.WSSURL, ext.Domain = req.UserID, req.WSSURL, req.Domain
	ext.Username, ext.DisplayName, ext.Enabled = req.Username, req.DisplayName, req.Enabled
	if req.Password != "" {
		if a.Config.App.EncryptionKey == "" {
			a.Log.Error("Refusing to store softphone password: app.encryption_key is not configured")
			return r.SendErrorEnvelope(fasthttp.StatusUnprocessableEntity, "The server has no encryption key configured, so the password cannot be stored", nil, "EncryptionKeyUnavailable")
		}
		enc, err := crypto.Encrypt(req.Password, a.Config.App.EncryptionKey)
		if err != nil {
			a.Log.Error("Failed to encrypt softphone password", "error", err)
			return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to save extension", nil, "")
		}
		ext.Password = enc
	}

	if err := a.DB.Omit("User").Save(&ext).Error; err != nil {
		if isUniqueViolation(err) {
			return r.SendErrorEnvelope(fasthttp.StatusConflict, "This user already has an extension, or the extension is already in use", nil, "")
		}
		a.Log.Error("Failed to save softphone extension", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to save extension", nil, "")
	}

	action := models.AuditActionCreated
	var extra []map[string]any
	if current != nil {
		action = models.AuditActionUpdated
		if req.Password != "" {
			extra = append(extra, map[string]any{"field": "password", "old_value": "***", "new_value": "***"})
		}
	}
	a.logAudit(orgID, actorID, "sip_extension", ext.ID, action, before, ext, extra...)

	if err := a.DB.Preload("User").First(&ext, "id = ?", ext.ID).Error; err != nil {
		a.Log.Error("Failed to reload softphone extension", "error", err)
	}
	return r.SendEnvelope(sipExtensionDTO(ext))
}

// DeleteSIPExtension removes an extension.
func (a *App) DeleteSIPExtension(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSIPExtensions, models.ActionDelete)
	if err != nil {
		return nil
	}
	id, err := parsePathUUID(r, "id", "extension")
	if err != nil {
		return nil
	}
	ext, err := findByIDAndOrg[models.SIPExtension](a.DB, r, id, orgID, "Extension")
	if err != nil {
		return nil
	}
	// Hard delete: a soft one would keep the credential around for nothing.
	if err := a.DB.Unscoped().Delete(ext).Error; err != nil {
		a.Log.Error("Failed to delete softphone extension", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to delete extension", nil, "")
	}
	a.logAudit(orgID, userID, "sip_extension", ext.ID, models.AuditActionDeleted, *ext, nil)
	return r.SendEnvelope(map[string]any{"deleted": true})
}

// GetSIPConfig returns the caller's OWN extension, password included: the browser
// registers directly with the provider and needs it. Never logged, never cached.
func (a *App) GetSIPConfig(r *fastglue.Request) error {
	r.RequestCtx.Response.Header.Set("Cache-Control", "no-store")
	orgID, userID, err := a.requireAuth(r, models.ResourceSIPCalls, models.ActionRead)
	if err != nil {
		return nil
	}
	ext, err := a.enabledSIPExtension(orgID, userID)
	if err != nil {
		a.Log.Error("Failed to load softphone extension", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to load the extension", nil, "")
	}
	if ext == nil {
		return r.SendEnvelope(map[string]any{"configured": false})
	}
	password, err := crypto.Decrypt(ext.Password, a.Config.App.EncryptionKey)
	if err != nil || crypto.IsEncrypted(password) {
		a.Log.Error("Failed to decrypt softphone password (was app.encryption_key changed?)", "extension_id", ext.ID)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to load the extension", nil, "")
	}
	return r.SendEnvelope(map[string]any{
		"configured":   true,
		"wss_url":      ext.WSSURL,
		"domain":       ext.Domain,
		"username":     ext.Username,
		"password":     password,
		"display_name": ext.DisplayName,
	})
}

// enabledSIPExtension returns the user's enabled extension, or nil when there is none.
func (a *App) enabledSIPExtension(orgID, userID uuid.UUID) (*models.SIPExtension, error) {
	var rows []models.SIPExtension
	err := a.DB.Where("organization_id = ? AND user_id = ? AND enabled", orgID, userID).Limit(1).Find(&rows).Error
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}
