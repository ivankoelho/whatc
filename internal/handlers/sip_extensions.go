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
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	sipDomainRe   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,252}[A-Za-z0-9])?$`)
	sipUsernameRe = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,100}$`)
)

type sipExtensionRequest struct {
	UserID   uuid.UUID `json:"user_id"`
	Username string    `json:"username"`
	Password string    `json:"password"` // write-only; empty on update keeps the stored one
	Enabled  bool      `json:"enabled"`
}

// sipServer is the telephony server of the organization, shared by every extension.
type sipServer struct {
	WSSURL string `json:"wss_url"`
	Domain string `json:"domain"`
}

func sipServerOf(org *models.Organization) sipServer {
	wss, _ := org.Settings["sip_wss_url"].(string)
	domain, _ := org.Settings["sip_domain"].(string)
	return sipServer{WSSURL: wss, Domain: domain}
}

func (a *App) loadSIPServer(orgID uuid.UUID) (sipServer, error) {
	var org models.Organization
	err := a.DB.Select("id", "settings").First(&org, "id = ?", orgID).Error
	return sipServerOf(&org), err
}

// GetSIPServer returns the organization's telephony server (empty when not set up).
func (a *App) GetSIPServer(r *fastglue.Request) error {
	orgID, _, err := a.requireAuth(r, models.ResourceSIPExtensions, models.ActionRead)
	if err != nil {
		return nil
	}
	server, err := a.loadSIPServer(orgID)
	if err != nil {
		a.Log.Error("Failed to load the telephony server", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to load the telephony server", nil, "")
	}
	return r.SendEnvelope(server)
}

// UpdateSIPServer sets the organization's telephony server. Browsers send the extension
// password to it, so changing an existing server erases the stored passwords: otherwise an
// administrator who does not know them could collect them all by pointing to another address.
func (a *App) UpdateSIPServer(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSIPExtensions, models.ActionWrite)
	if err != nil {
		return nil
	}
	var req sipServer
	if err := a.decodeRequest(r, &req); err != nil {
		return nil
	}
	req.WSSURL, req.Domain = strings.TrimSpace(req.WSSURL), strings.TrimSpace(req.Domain)
	u, err := url.Parse(req.WSSURL)
	if err != nil || u.Scheme != "wss" || u.Hostname() == "" || u.User != nil || len(req.WSSURL) > 255 {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "wss_url must be a wss:// address", nil, "")
	}
	if !sipDomainRe.MatchString(req.Domain) {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid domain", nil, "")
	}

	var before sipServer
	var erased int64
	err = a.DB.Transaction(func(tx *gorm.DB) error {
		var org models.Organization
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "settings").First(&org, "id = ?", orgID).Error; err != nil {
			return err
		}
		before = sipServerOf(&org)
		if before == req {
			return nil
		}
		if err := tx.Exec(`UPDATE organizations SET settings = COALESCE(settings, '{}'::jsonb)
			|| jsonb_build_object('sip_wss_url', ?::text, 'sip_domain', ?::text) WHERE id = ?`, req.WSSURL, req.Domain, orgID).Error; err != nil {
			return err
		}
		res := tx.Model(&models.SIPExtension{}).Where("organization_id = ? AND password <> ''", orgID).Update("password", "")
		erased = res.RowsAffected
		return res.Error
	})
	if err != nil {
		a.Log.Error("Failed to save the telephony server", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to save the telephony server", nil, "")
	}
	a.SIPGateway.Kick()
	a.logAudit(orgID, userID, "sip_server", orgID, models.AuditActionUpdated, before, req)
	return r.SendEnvelope(map[string]any{"wss_url": req.WSSURL, "domain": req.Domain, "passwords_erased": erased})
}

// sipExtensionResponse is what the administration API returns. The password is
// never part of it, not even masked.
type sipExtensionResponse struct {
	models.SIPExtension
	UserName    string `json:"user_name"`
	HasPassword bool   `json:"has_password"`
}

func sipExtensionDTO(e models.SIPExtension) sipExtensionResponse {
	out := sipExtensionResponse{SIPExtension: e, HasPassword: e.Password != ""}
	if e.User != nil {
		out.UserName = e.User.FullName
	}
	return out
}

// normalize trims and validates the request; it returns an error message or "".
func (q *sipExtensionRequest) normalize() string {
	q.Username = strings.TrimSpace(q.Username)
	switch {
	case q.UserID == uuid.Nil:
		return "user_id is required"
	case !sipUsernameRe.MatchString(q.Username):
		return "Invalid username"
	case len(q.Password) > 200:
		return "Password is too long"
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
	// The stored password goes to the browser of whoever owns the extension. Moving it
	// without typing it again would let an administrator who does not know it read it.
	if current != nil && req.Password == "" && (current.UserID != req.UserID || current.Username != req.Username) {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "password is required when the user or the extension changes", nil, "")
	}
	server, err := a.loadSIPServer(orgID)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to save extension", nil, "")
	}
	if server.WSSURL == "" {
		return r.SendErrorEnvelope(fasthttp.StatusConflict, "Set up the telephony server first", nil, "SIPServerMissing")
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
	ext.UserID, ext.Username, ext.Enabled = req.UserID, req.Username, req.Enabled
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
	a.SIPGateway.Kick()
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
	a.SIPGateway.Kick()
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
	server, err := a.loadSIPServer(orgID)
	if err != nil {
		a.Log.Error("Failed to load the telephony server", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to load the extension", nil, "")
	}
	if ext == nil || ext.Password == "" || server.WSSURL == "" {
		return r.SendEnvelope(map[string]any{"configured": false})
	}
	password, err := crypto.Decrypt(ext.Password, a.Config.App.EncryptionKey)
	if err != nil || crypto.IsEncrypted(password) {
		a.Log.Error("Failed to decrypt softphone password (was app.encryption_key changed?)", "extension_id", ext.ID)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to load the extension", nil, "")
	}
	return r.SendEnvelope(map[string]any{
		"configured":   true,
		"wss_url":      server.WSSURL,
		"domain":       server.Domain,
		"username":     ext.Username,
		"password":     password,
		"display_name": ext.User.FullName,
	})
}

// sipContact is a colleague who can be called on their extension.
type sipContact struct {
	UserID     uuid.UUID  `json:"user_id"`
	Name       string     `json:"name"`
	Extension  string     `json:"extension"`
	UnitID     *uuid.UUID `json:"unit_id"`
	Unit       string     `json:"unit"`
	Department string     `json:"department"`
	Online     bool       `json:"online" gorm:"-"`
}

// ListSIPContacts returns the colleagues with a working extension, and the caller's own
// unit so the screen can start with the people who work next to them.
func (a *App) ListSIPContacts(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceSIPCalls, models.ActionRead)
	if err != nil {
		return nil
	}
	// Units and departments are matched by organization: a guest from another one has none here.
	var people []sipContact
	if err := a.DB.Table("users u").
		Select(`u.id AS user_id, u.full_name AS name, COALESCE(e.username, '') AS extension,
			un.id AS unit_id, COALESCE(un.name, '') AS unit, COALESCE(d.name, '') AS department`).
		Joins("JOIN user_organizations uo ON uo.user_id = u.id AND uo.organization_id = ? AND uo.deleted_at IS NULL", orgID).
		Joins("LEFT JOIN sip_extensions e ON e.user_id = u.id AND e.organization_id = ? AND e.enabled AND e.password <> '' AND e.deleted_at IS NULL", orgID).
		Joins("LEFT JOIN units un ON un.id = u.unit_id AND un.organization_id = ? AND un.deleted_at IS NULL", orgID).
		Joins("LEFT JOIN departments d ON d.id = u.department_id AND d.organization_id = ? AND d.deleted_at IS NULL", orgID).
		Where("u.deleted_at IS NULL AND u.is_active AND (e.id IS NOT NULL OR u.id = ?)", userID).
		Order("u.full_name ASC").Scan(&people).Error; err != nil {
		a.Log.Error("Failed to list softphone contacts", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to load contacts", nil, "")
	}
	contacts := make([]sipContact, 0, len(people))
	var unitID *uuid.UUID
	for _, p := range people {
		if p.UserID == userID {
			unitID = p.UnitID
			continue
		}
		p.Online = a.WSHub != nil && a.WSHub.IsUserOnline(orgID, p.UserID)
		contacts = append(contacts, p)
	}
	return r.SendEnvelope(map[string]any{"unit_id": unitID, "contacts": contacts})
}

// enabledSIPExtension returns the user's enabled extension, or nil when there is none.
func (a *App) enabledSIPExtension(orgID, userID uuid.UUID) (*models.SIPExtension, error) {
	var rows []models.SIPExtension
	err := a.DB.Joins("User").Where("sip_extensions.organization_id = ? AND sip_extensions.user_id = ? AND sip_extensions.enabled", orgID, userID).Limit(1).Find(&rows).Error
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}
