package config

import (
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // SHA-1 is mandated by the coturn TURN REST API (RFC draft)
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/knadh/koanf/parsers/toml"
	"github.com/knadh/koanf/providers/env"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/v2"
)

// Config holds all configuration for the application
type Config struct {
	App          AppConfig          `koanf:"app"`
	Server       ServerConfig       `koanf:"server"`
	Database     DatabaseConfig     `koanf:"database"`
	Redis        RedisConfig        `koanf:"redis"`
	JWT          JWTConfig          `koanf:"jwt"`
	WhatsApp     WhatsAppConfig     `koanf:"whatsapp"`
	AI           AIConfig           `koanf:"ai"`
	Storage      StorageConfig      `koanf:"storage"`
	DefaultAdmin DefaultAdminConfig `koanf:"default_admin"`
	RateLimit    RateLimitConfig    `koanf:"rate_limit"`
	Cookie       CookieConfig       `koanf:"cookie"`
	Calling      CallingConfig      `koanf:"calling"`
	TTS          TTSConfig          `koanf:"tts"`
	XProcess     XProcessConfig     `koanf:"xprocess"`
	Knowledge    KnowledgeConfig    `koanf:"knowledge"`
	AITools      AIToolsConfig      `koanf:"ai_tools"`
	OTP          OTPConfig          `koanf:"otp"`
	Usage        UsageConfig        `koanf:"usage"`
	Antimalware  AntimalwareConfig  `koanf:"antimalware"`
	Push         PushConfig         `koanf:"push"`
}

// PushConfig is what wakes the Android app. Empty = no push, and then the server does not hold
// the extensions of the phones either.
type PushConfig struct {
	FCMCredentialsFile string `koanf:"fcm_credentials_file"` // service account key of the Firebase project
}

// AntimalwareConfig points at a clamd daemon on the private network. With Address empty nothing is
// scanned and, by design, nothing scanned-gated is ever released (fail-closed).
type AntimalwareConfig struct {
	Address        string `koanf:"address"`         // host:port of clamd, e.g. clamav:3310 (never exposed publicly)
	TimeoutSeconds int    `koanf:"timeout_seconds"` // per scan, connect included (default 30)
	MaxMB          int    `koanf:"max_mb"`          // larger files are not scanned and stay blocked (default 25)
	InlineMaxKB    int    `koanf:"inline_max_kb"`   // uploads up to this size are scanned before the response (default 2048)
	ReuseHours     int    `koanf:"reuse_hours"`     // an identical file reuses a clean verdict this fresh (default 24)
	RescanDays     int    `koanf:"rescan_days"`     // clean files are re-checked after a signature update, older than this (default 7)
	BatchSize      int    `koanf:"batch_size"`      // scans per worker pass (default 5)
	// SignatureMaxAgeHours: older signatures raise an alert and show as stale in the panel (default 48).
	SignatureMaxAgeHours int `koanf:"signature_max_age_hours"`
}

// XProcessConfig holds the switches of the X2 (XProcess) integration.
type XProcessConfig struct {
	// DiscoveryEnabled turns on the automatic discovery and linking of X2 orders to
	// converted opportunities (see handlers.discoverXProcessOrders). It is OFF unless
	// it is set to true: an absent key or an empty value mean false, and an unparseable
	// value makes the configuration fail to load (it never turns the switch on).
	// Reconciling existing links and linking by hand never depend on it.
	DiscoveryEnabled bool `koanf:"discovery_enabled"`
}

type TTSConfig struct {
	PiperBinary   string `koanf:"piper_binary"`   // path to piper executable
	PiperModel    string `koanf:"piper_model"`    // path to .onnx voice model
	OpusencBinary string `koanf:"opusenc_binary"` // path to opusenc (defaults to "opusenc")
}

// defaultTURNCredentialTTLSecs is the lifetime of generated coturn REST
// credentials when an ICE server has a secret but no explicit credential_ttl.
const defaultTURNCredentialTTLSecs = 86400 // 24h

type ICEServerConfig struct {
	URLs       []string `koanf:"urls"`
	Username   string   `koanf:"username"`
	Credential string   `koanf:"credential"`
	// Secret enables coturn's "use-auth-secret" (TURN REST API) mode. When set,
	// short-lived credentials are generated per request instead of using the
	// static Username/Credential above.
	Secret string `koanf:"secret"`
	// CredentialTTL is the lifetime (seconds) of generated credentials. Defaults
	// to defaultTURNCredentialTTLSecs when <= 0. Only used when Secret is set.
	CredentialTTL int `koanf:"credential_ttl"`
}

// ResolveCredentials returns the username and credential to advertise for this
// ICE server. When Secret is set it derives short-lived coturn REST credentials
// (use-auth-secret): the username is "<expiry-unix>" — optionally prefixed onto
// any configured Username as "<expiry-unix>:<username>" — and the credential is
// the base64-encoded HMAC-SHA1 of that username keyed by the secret. When Secret
// is empty, the static Username/Credential are returned unchanged.
func (s ICEServerConfig) ResolveCredentials(now time.Time) (username, credential string) {
	if s.Secret == "" {
		return s.Username, s.Credential
	}

	ttl := s.CredentialTTL
	if ttl <= 0 {
		ttl = defaultTURNCredentialTTLSecs
	}

	expiry := now.Add(time.Duration(ttl) * time.Second).Unix()
	username = strconv.FormatInt(expiry, 10)
	if s.Username != "" {
		username = username + ":" + s.Username
	}

	mac := hmac.New(sha1.New, []byte(s.Secret))
	mac.Write([]byte(username))
	credential = base64.StdEncoding.EncodeToString(mac.Sum(nil))
	return username, credential
}

type CallingConfig struct {
	MaxCallDuration     int               `koanf:"max_call_duration"`
	AudioDir            string            `koanf:"audio_dir"`
	HoldMusicFile       string            `koanf:"hold_music_file"`
	TransferTimeoutSecs int               `koanf:"transfer_timeout_secs"`
	PerAgentTimeoutSecs int               `koanf:"per_agent_timeout_secs"`
	RingbackFile        string            `koanf:"ringback_file"`
	UDPPortMin          uint16            `koanf:"udp_port_min"` // WebRTC UDP port range start (default: 10000)
	UDPPortMax          uint16            `koanf:"udp_port_max"` // WebRTC UDP port range end (default: 10100)
	PublicIP            string            `koanf:"public_ip"`    // Public IP for NAT mapping (required on AWS/cloud)
	RelayOnly           bool              `koanf:"relay_only"`   // Force all media through TURN relay (no direct UDP)
	ICEServers          []ICEServerConfig `koanf:"ice_servers"`
	RecordingEnabled    bool              `koanf:"recording_enabled"` // Enable call recording to S3
}

type AppConfig struct {
	Name          string `koanf:"name"`
	Environment   string `koanf:"environment"` // development, staging, production
	// EnvironmentLabel, when set (e.g. "Treinamento"), shows a ribbon with that text on every screen so nobody
	// mistakes a training or test instance for production. Cosmetic only: it changes no behavior.
	EnvironmentLabel string `koanf:"environment_label"`
	Debug         bool   `koanf:"debug"`
	EncryptionKey string `koanf:"encryption_key"` // AES-256 key for encrypting secrets at rest
	// AllowPrivateNextcloud lets the organization's Nextcloud address be plain http or on a
	// private network. For local development only: otherwise an admin could aim the server
	// at the internal network.
	AllowPrivateNextcloud bool `koanf:"allow_private_nextcloud"`
	// OccurrenceFileMaxMB caps one document of a case (default 15).
	OccurrenceFileMaxMB int `koanf:"occurrence_file_max_mb"`
}

type ServerConfig struct {
	Host           string `koanf:"host"`
	Port           int    `koanf:"port"`
	ReadTimeout    int    `koanf:"read_timeout"`
	WriteTimeout   int    `koanf:"write_timeout"`
	BasePath       string `koanf:"base_path"`       // Base path for frontend (e.g., "/whatomate" for proxy pass)
	AllowedOrigins string `koanf:"allowed_origins"` // Comma-separated list of allowed CORS origins
}

type DatabaseConfig struct {
	Host            string `koanf:"host"`
	Port            int    `koanf:"port"`
	User            string `koanf:"user"`
	Password        string `koanf:"password"`
	Name            string `koanf:"name"`
	SSLMode         string `koanf:"ssl_mode"`
	MaxOpenConns    int    `koanf:"max_open_conns"`
	MaxIdleConns    int    `koanf:"max_idle_conns"`
	ConnMaxLifetime int    `koanf:"conn_max_lifetime"`
}

type RedisConfig struct {
	Host     string `koanf:"host"`
	Port     int    `koanf:"port"`
	Username string `koanf:"username"`
	Password string `koanf:"password"`
	DB       int    `koanf:"db"`
	TLS      bool   `koanf:"tls"`
}

type JWTConfig struct {
	Secret            string `koanf:"secret"`
	AccessExpiryMins  int    `koanf:"access_expiry_mins"`
	RefreshExpiryDays int    `koanf:"refresh_expiry_days"`
}

type WhatsAppConfig struct {
	// AutomationSendingEnabled lets the background worker send customer
	// communications of cases (templates). Off by default: nothing leaves the
	// instance until someone turns it on after the consent/eligibility checklist
	// (docs/superpowers/specs/2026-10-25-chamados-etapa6-*.md) was met.
	AutomationSendingEnabled bool   `koanf:"automation_sending_enabled"`
	WebhookVerifyToken       string `koanf:"webhook_verify_token"`
	APIVersion               string `koanf:"api_version"`
	BaseURL                  string `koanf:"base_url"` // Meta Graph API base URL
	AppID                    string `koanf:"app_id"`   // WhatsApp App ID for frontend
	AppSecret                string `koanf:"app_secret"`
	ConfigID                 string `koanf:"config_id"` // WhatsApp Config ID for frontend
}

type AIConfig struct {
	OpenAIKey    string `koanf:"openai_key"`
	AnthropicKey string `koanf:"anthropic_key"`
	GoogleKey    string `koanf:"google_key"`
}

type StorageConfig struct {
	Type      string `koanf:"type"` // local, s3
	LocalPath string `koanf:"local_path"`
	S3Bucket  string `koanf:"s3_bucket"`
	S3Region  string `koanf:"s3_region"`
	S3Key     string `koanf:"s3_key"`
	S3Secret  string `koanf:"s3_secret"`
}

type DefaultAdminConfig struct {
	Email    string `koanf:"email"`
	Password string `koanf:"password"`
	FullName string `koanf:"full_name"`
}

type CookieConfig struct {
	Domain string `koanf:"domain"` // Cookie domain (e.g., ".example.com"). Empty = current host.
	Secure bool   `koanf:"secure"` // Set Secure flag. Auto-set true when environment=production.
}

type RateLimitConfig struct {
	Enabled             bool `koanf:"enabled"`
	LoginMaxAttempts    int  `koanf:"login_max_attempts"`
	RegisterMaxAttempts int  `koanf:"register_max_attempts"`
	RefreshMaxAttempts  int  `koanf:"refresh_max_attempts"`
	SSOMaxAttempts      int  `koanf:"sso_max_attempts"`
	WindowSeconds       int  `koanf:"window_seconds"`
	TrustProxy          bool `koanf:"trust_proxy"`
	APIMaxRequests      int  `koanf:"api_max_requests"`
	APIWindowSeconds    int  `koanf:"api_window_seconds"`
}

// Load loads configuration from file and environment variables
func Load(configPath string) (*Config, error) {
	k := koanf.New(".")
	// Switches that must never come from the environment are read from the FILE only.
	fileOnly := koanf.New(".")

	// Load from config file if provided
	if configPath != "" {
		if err := k.Load(file.Provider(configPath), toml.Parser()); err != nil {
			return nil, err
		}
		if err := fileOnly.Load(file.Provider(configPath), toml.Parser()); err != nil {
			return nil, err
		}
	}

	// Load from environment variables (WHATOMATE_ prefix). A DOUBLE underscore
	// separates config levels; single underscores are preserved as part of the
	// key. This is required because both section and field names contain
	// underscores (e.g. default_admin, rate_limit, whatsapp.app_id) — collapsing
	// every "_" to "." would mangle them (whatsapp.app_id -> whatsapp.app.id), so
	// those keys could never be set via env.
	// e.g. WHATOMATE_DATABASE__HOST -> database.host
	//      WHATOMATE_WHATSAPP__APP_ID -> whatsapp.app_id
	//      WHATOMATE_DEFAULT_ADMIN__EMAIL -> default_admin.email
	if err := k.Load(env.Provider("WHATOMATE_", ".", func(s string) string {
		return strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(s, "WHATOMATE_")), "__", ".")
	}), nil); err != nil {
		return nil, err
	}

	var cfg Config
	if err := k.Unmarshal("", &cfg); err != nil {
		return nil, err
	}

	// Only a real TOML boolean true enables it; anything else (absent, "true" as text) is false.
	allow, _ := fileOnly.Get("otp.allow_local_release").(bool) // a type assertion, not koanf.Bool, which would read "true" and 1 as true
	cfg.OTP.AllowLocalRelease = allow

	// Set defaults
	setDefaults(&cfg)

	if err := cfg.Usage.validate(); err != nil {
		return nil, err
	}

	return &cfg, nil
}

func setDefaults(cfg *Config) {
	if cfg.App.Name == "" {
		cfg.App.Name = "Whatomate"
	}
	if cfg.App.Environment == "" {
		cfg.App.Environment = "development"
	}
	if cfg.Server.Host == "" {
		cfg.Server.Host = "0.0.0.0"
	}
	if cfg.Server.Port == 0 {
		cfg.Server.Port = 8080
	}
	if cfg.Server.ReadTimeout == 0 {
		cfg.Server.ReadTimeout = 30
	}
	if cfg.Server.WriteTimeout == 0 {
		cfg.Server.WriteTimeout = 30
	}
	if cfg.Database.Port == 0 {
		cfg.Database.Port = 5432
	}
	if cfg.Database.SSLMode == "" {
		cfg.Database.SSLMode = "disable"
	}
	if cfg.Database.MaxOpenConns == 0 {
		cfg.Database.MaxOpenConns = 25
	}
	if cfg.Database.MaxIdleConns == 0 {
		cfg.Database.MaxIdleConns = 5
	}
	if cfg.Database.ConnMaxLifetime == 0 {
		cfg.Database.ConnMaxLifetime = 300
	}
	if cfg.Redis.Port == 0 {
		cfg.Redis.Port = 6379
	}
	if cfg.JWT.AccessExpiryMins == 0 {
		cfg.JWT.AccessExpiryMins = 15
	}
	if cfg.JWT.RefreshExpiryDays == 0 {
		cfg.JWT.RefreshExpiryDays = 1
	}
	if cfg.WhatsApp.APIVersion == "" {
		cfg.WhatsApp.APIVersion = "v18.0"
	}
	if cfg.WhatsApp.BaseURL == "" {
		cfg.WhatsApp.BaseURL = "https://graph.facebook.com"
	}
	if cfg.Storage.Type == "" {
		cfg.Storage.Type = "local"
	}
	if cfg.Storage.LocalPath == "" {
		cfg.Storage.LocalPath = "./uploads"
	}
	// Default admin credentials (only used during initial setup)
	if cfg.DefaultAdmin.Email == "" {
		cfg.DefaultAdmin.Email = "admin@admin.com"
	}
	if cfg.DefaultAdmin.Password == "" {
		cfg.DefaultAdmin.Password = "admin"
	}
	if cfg.DefaultAdmin.FullName == "" {
		cfg.DefaultAdmin.FullName = "Admin"
	}
	// Cookie defaults
	if cfg.App.Environment == "production" {
		cfg.Cookie.Secure = true
	}
	// Rate limiting defaults
	if cfg.RateLimit.LoginMaxAttempts == 0 {
		cfg.RateLimit.LoginMaxAttempts = 10
	}
	if cfg.RateLimit.RegisterMaxAttempts == 0 {
		cfg.RateLimit.RegisterMaxAttempts = 10
	}
	if cfg.RateLimit.RefreshMaxAttempts == 0 {
		cfg.RateLimit.RefreshMaxAttempts = 30
	}
	if cfg.RateLimit.SSOMaxAttempts == 0 {
		cfg.RateLimit.SSOMaxAttempts = 10
	}
	if cfg.RateLimit.WindowSeconds == 0 {
		cfg.RateLimit.WindowSeconds = 60
	}
	// Calling defaults
	if cfg.Calling.MaxCallDuration == 0 {
		cfg.Calling.MaxCallDuration = 300
	}
	if cfg.Calling.AudioDir == "" {
		cfg.Calling.AudioDir = "./audio"
	}
	if cfg.Calling.HoldMusicFile == "" {
		cfg.Calling.HoldMusicFile = "hold_music.opus"
	}
	if cfg.Calling.TransferTimeoutSecs == 0 {
		cfg.Calling.TransferTimeoutSecs = 120
	}
}

// UsageConfig holds the operational parameters of the WhatsApp consumption
// measurement (see docs/superpowers/specs/2026-10-06-consumo-whatsapp-medicao-design.md §9).
// They are operational knobs, not business or billing rules: changing one never
// alters a value already settled. A pointer means "not set": the default applies.
// A value that is zero, negative or not a number makes the configuration fail to
// load (it never silently falls back).
type UsageConfig struct {
	// RecordEnabled is the off switch of the whole recording. Absent = true.
	RecordEnabled *bool `koanf:"record_enabled"`
	// UnlinkedAfterMinutes: how long to wait for the internal message before creating an `unlinked` row.
	UnlinkedAfterMinutes *int `koanf:"unlinked_after_minutes"`
	// UnlinkedAttentionHours: age from which an `unlinked` row is highlighted (presentation only).
	UnlinkedAttentionHours *int `koanf:"unlinked_attention_hours"`
	// IntegrityIntervalMinutes: how often the integrity job runs.
	IntegrityIntervalMinutes *int `koanf:"integrity_interval_minutes"`
	// IntegrityWindowHours: how far back the integrity job looks for messages without a usage row.
	IntegrityWindowHours *int `koanf:"integrity_window_hours"`
	// UndeliveredAfterHours: without delivered/read/failed after this long, a message becomes `unconfirmed`.
	UndeliveredAfterHours *int `koanf:"undelivered_after_hours"`
}

func (c UsageConfig) validate() error {
	for name, v := range map[string]*int{
		"unlinked_after_minutes":     c.UnlinkedAfterMinutes,
		"unlinked_attention_hours":   c.UnlinkedAttentionHours,
		"integrity_interval_minutes": c.IntegrityIntervalMinutes,
		"integrity_window_hours":     c.IntegrityWindowHours,
		"undelivered_after_hours":    c.UndeliveredAfterHours,
	} {
		if v != nil && *v <= 0 {
			return fmt.Errorf("usage.%s must be a positive integer, got %d", name, *v)
		}
	}
	return nil
}

func usageInt(v *int, def int) int {
	if v == nil {
		return def
	}
	return *v
}

// Enabled reports whether usage recording is on (default true).
func (c UsageConfig) Enabled() bool { return c.RecordEnabled == nil || *c.RecordEnabled }

// UnlinkedAfter is how long to wait for the internal message (default 15 min).
func (c UsageConfig) UnlinkedAfter() time.Duration {
	return time.Duration(usageInt(c.UnlinkedAfterMinutes, 15)) * time.Minute
}

// UnlinkedAttentionAfter is the age that highlights an `unlinked` row (default 24 h).
func (c UsageConfig) UnlinkedAttentionAfter() time.Duration {
	return time.Duration(usageInt(c.UnlinkedAttentionHours, 24)) * time.Hour
}

// IntegrityInterval is how often the integrity job runs (default 5 min).
func (c UsageConfig) IntegrityInterval() time.Duration {
	return time.Duration(usageInt(c.IntegrityIntervalMinutes, 5)) * time.Minute
}

// IntegrityWindow is how far back the integrity job looks (default 48 h).
func (c UsageConfig) IntegrityWindow() time.Duration {
	return time.Duration(usageInt(c.IntegrityWindowHours, 48)) * time.Hour
}

// UndeliveredAfter is the wait before a message is classified `unconfirmed` (default 72 h).
func (c UsageConfig) UndeliveredAfter() time.Duration {
	return time.Duration(usageInt(c.UndeliveredAfterHours, 72)) * time.Hour
}

// AIToolsConfig holds the global switch of AI tool calling in the chatbot (Fase 9B).
type AIToolsConfig struct {
	// Enabled lets the chatbot's AI use tools, but only the ones an administrator enabled for
	// the organization. It is OFF unless it is set to true: an absent key or an empty value mean
	// false, and an unparseable value makes the configuration fail to load (it never turns the
	// switch on). With it off the chatbot behaves exactly as before.
	Enabled bool `koanf:"enabled"`
	// Providers lists the AI providers whose tool calling was validated against the real API
	// (Fase 9C gate). It is EMPTY by default: with no provider listed, tools never run. A provider
	// is added only after its validation result is recorded as validated. Names are the provider
	// ids (openai, anthropic, google, groq); in the environment, comma separated.
	Providers []string `koanf:"providers"`

	// WriteEnabled is the extra switch for tools that change data (Fase 9D). OFF unless set to true.
	// Even with it on, a write tool needs the customer's confirmation for every action.
	WriteEnabled bool `koanf:"write_enabled"`

	// Confirmation and reconciliation parameters. A pointer means "not set": the defaults apply,
	// and so does a value outside its bounds (see the methods below). Nothing is hard-coded beyond
	// the defaults.
	ConfirmationTTLMinutes   *int `koanf:"confirmation_ttl_minutes"`
	ProposalLimit            *int `koanf:"proposal_limit"`
	ProposalWindowMinutes    *int `koanf:"proposal_window_minutes"`
	DeclineCooldownMinutes   *int `koanf:"decline_cooldown_minutes"`
	ReconcileIntervalSeconds *int `koanf:"reconcile_interval_seconds"`
	ReconcileMinAgeSeconds   *int `koanf:"reconcile_min_age_seconds"`
	ReconcileMaxAttempts     *int `koanf:"reconcile_max_attempts"`
}

func boundedInt(v *int, def, min, max int) int {
	if v == nil || *v < min || *v > max {
		return def
	}
	return *v
}

// ConfirmationTTL is how long a proposal waits for the customer (default 10 min, 1 to 60). It is
// also the oldest a confirmed action may be when the reconciler picks it up.
func (c AIToolsConfig) ConfirmationTTL() time.Duration {
	return time.Duration(boundedInt(c.ConfirmationTTLMinutes, 10, 1, 60)) * time.Minute
}

// ProposalLimitPerWindow is how many proposals one contact may get in the window (default 3, 1 to 20).
func (c AIToolsConfig) ProposalLimitPerWindow() int { return boundedInt(c.ProposalLimit, 3, 1, 20) }

// ProposalWindow is the window of the limit (default 60 min, 1 to 1440).
func (c AIToolsConfig) ProposalWindow() time.Duration {
	return time.Duration(boundedInt(c.ProposalWindowMinutes, 60, 1, 1440)) * time.Minute
}

// DeclineCooldown is the pause after the customer said no (default 30 min, 0 to 1440; 0 = none).
func (c AIToolsConfig) DeclineCooldown() time.Duration {
	return time.Duration(boundedInt(c.DeclineCooldownMinutes, 30, 0, 1440)) * time.Minute
}

// ReconcileInterval is how often the reconciler sweeps (default 30 s, 0 to 3600; 0 = off).
func (c AIToolsConfig) ReconcileInterval() time.Duration {
	return time.Duration(boundedInt(c.ReconcileIntervalSeconds, 30, 0, 3600)) * time.Second
}

// ReconcileMinAge is how long an action must have been "confirmed" before the reconciler touches it
// (default 60 s, 10 to 3600).
func (c AIToolsConfig) ReconcileMinAge() time.Duration {
	return time.Duration(boundedInt(c.ReconcileMinAgeSeconds, 60, 10, 3600)) * time.Second
}

// ReconcileAttempts is how many times one confirmation is reconciled before it fails (default 3, 1 to 10).
func (c AIToolsConfig) ReconcileAttempts() int { return boundedInt(c.ReconcileMaxAttempts, 3, 1, 10) }

// ProviderValidated says whether tools may run with the given provider (case-insensitive).
func (c AIToolsConfig) ProviderValidated(provider string) bool {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		return false
	}
	// an environment variable arrives as one string ("groq, google"), a file as a list: accept both
	for _, entry := range c.Providers {
		for _, p := range strings.Split(entry, ",") {
			if strings.ToLower(strings.TrimSpace(p)) == provider {
				return true
			}
		}
	}
	return false
}

// KnowledgeConfig holds the global switch of the Knowledge base in the chatbot (Fase 8B-3).
type KnowledgeConfig struct {
	// RAGEnabled makes the chatbot's AI replies consult the Knowledge base, but only for
	// organizations that also turned it on (ChatbotSettings.knowledge_enabled): both must
	// be true. It is OFF unless it is set to true: an absent key or an empty value mean
	// false, and an unparseable value makes the configuration fail to load (it never turns
	// the switch on). With it off the chatbot behaves exactly as before.
	RAGEnabled bool `koanf:"rag_enabled"`
}

// OTPConfig holds the policy for one-time codes sent through campaigns
// (AUTHENTICATION templates). Validity belongs to the external issuer; this is
// only the guard rail around it.
type OTPConfig struct {
	// MaxValidityMinutes caps how long after upload a code may still be sent,
	// whatever valid_until says (default 5, max 90).
	MaxValidityMinutes int `koanf:"max_validity_minutes"`
	// RequireValidUntil rejects recipients of authentication campaigns that come
	// without the issuer's valid_until, and refuses to send codes that lack it.
	// Off by default so existing campaigns keep working during the transition.
	RequireValidUntil bool `koanf:"require_valid_until"`
	// AllowLocalRelease lets `whatomate otp-uncertain -release` free a recipient whose
	// delivery is uncertain so it can be sent again (the code may already have reached the
	// customer). It is OFF unless the config FILE sets `allow_local_release = true` under
	// [otp]: an absent key, a non-boolean value and the environment all mean false. The tag
	// is "-" on purpose, so WHATOMATE_OTP__ALLOW_LOCAL_RELEASE can never switch it on; Load
	// reads it from the file only. The operator it records is not authenticated.
	AllowLocalRelease bool `koanf:"-"`
}

// MaxValidity returns the send window, bounded and defaulted.
func (c OTPConfig) MaxValidity() time.Duration {
	m := c.MaxValidityMinutes
	if m < 1 || m > 90 {
		m = 5
	}
	return time.Duration(m) * time.Minute
}
