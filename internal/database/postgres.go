package database

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/config"
	"github.com/shridarpatil/whatomate/internal/knowledge"
	"github.com/shridarpatil/whatomate/internal/models"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// NewPostgres creates a new PostgreSQL connection
func NewPostgres(cfg *config.DatabaseConfig, debug bool) (*gorm.DB, error) {
	dsn := fmt.Sprintf(
		"host=%s port=%d user=%s password=%s dbname=%s sslmode=%s",
		cfg.Host, cfg.Port, cfg.User, cfg.Password, cfg.Name, cfg.SSLMode,
	)

	logLevel := logger.Silent
	if debug {
		logLevel = logger.Info
	}

	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logLevel),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to connect to database: %w", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("failed to get database instance: %w", err)
	}

	// Configure connection pool
	sqlDB.SetMaxOpenConns(cfg.MaxOpenConns)
	sqlDB.SetMaxIdleConns(cfg.MaxIdleConns)
	sqlDB.SetConnMaxLifetime(time.Duration(cfg.ConnMaxLifetime) * time.Second)

	return db, nil
}

// MigrationModel holds model info for migration progress
type MigrationModel struct {
	Name  string
	Model any
}

// GetMigrationModels returns all models to migrate with their names
func GetMigrationModels() []MigrationModel {
	return []MigrationModel{
		// Core models
		{"Organization", &models.Organization{}},
		{"Permission", &models.Permission{}},
		{"CustomRole", &models.CustomRole{}},
		{"User", &models.User{}},
		{"UserOrganization", &models.UserOrganization{}},
		{"Team", &models.Team{}},
		{"TeamMember", &models.TeamMember{}},
		{"APIKey", &models.APIKey{}},
		{"SSOProvider", &models.SSOProvider{}},
		{"Webhook", &models.Webhook{}},
		{"CustomAction", &models.CustomAction{}},
		{"WhatsAppAccount", &models.WhatsAppAccount{}},
		{"XProcessIntegration", &models.XProcessIntegration{}},
		{"SalesOpportunityXProcessLink", &models.SalesOpportunityXProcessLink{}},

		// Knowledge base (Fase 8A)
		{"KnowledgeDocument", &models.KnowledgeDocument{}},
		{"KnowledgeChunk", &models.KnowledgeChunk{}},

		// AI tools governance (Fase 9B)
		{"AIToolSetting", &models.AIToolSetting{}},
		{"AIToolCall", &models.AIToolCall{}},
		{"AIToolConfirmation", &models.AIToolConfirmation{}},
		{"Contact", &models.Contact{}},
		{"Tag", &models.Tag{}},
		{"Message", &models.Message{}},
		{"Template", &models.Template{}},
		{"WhatsAppFlow", &models.WhatsAppFlow{}},

		// Bulk & Notifications
		{"BulkMessageCampaign", &models.BulkMessageCampaign{}},
		{"BulkMessageRecipient", &models.BulkMessageRecipient{}},
		{"NotificationRule", &models.NotificationRule{}},

		// Chatbot models
		{"ChatbotSettings", &models.ChatbotSettings{}},
		{"AIUsageLog", &models.AIUsageLog{}},
		{"KeywordRule", &models.KeywordRule{}},
		{"ChatbotFlow", &models.ChatbotFlow{}},
		// ChatbotFlowStep table is no longer managed by AutoMigrate — the
		// v2 graph runner uses ChatbotFlow.Graph exclusively. The model
		// type is retained only so BackfillChatbotFlowGraph can read
		// existing rows once during startup, then the table can be
		// dropped in a future maintenance migration.
		{"ChatbotSession", &models.ChatbotSession{}},
		{"ChatbotSessionMessage", &models.ChatbotSessionMessage{}},
		{"AIContext", &models.AIContext{}},
		{"AIAgent", &models.AIAgent{}},
		{"AIPendingReply", &models.AIPendingReply{}},
		{"AIHandoffIntent", &models.AIHandoffIntent{}},
		{"ContactAdReferral", &models.ContactAdReferral{}},
		{"NextcloudCalendar", &models.NextcloudCalendar{}},
		{"AIAppointmentOffer", &models.AIAppointmentOffer{}},
		{"AgentTransfer", &models.AgentTransfer{}},

		// User tracking
		{"UserAvailabilityLog", &models.UserAvailabilityLog{}},
		{"UserSessionEvent", &models.UserSessionEvent{}},
		{"OccurrenceAlert", &models.OccurrenceAlert{}},
		{"AgentPresenceLog", &models.AgentPresenceLog{}},
		{"AgentTransferAssignment", &models.AgentTransferAssignment{}},

		// Canned responses
		{"CannedResponse", &models.CannedResponse{}},

		// Catalogs
		{"Catalog", &models.Catalog{}},
		{"CatalogProduct", &models.CatalogProduct{}},

		// Dashboard
		{"Widget", &models.Widget{}},

		// Conversation Notes
		{"ConversationNote", &models.ConversationNote{}},
		{"ConversationPin", &models.ConversationPin{}},

		// Calling / IVR
		{"CallLog", &models.CallLog{}},
		{"IVRFlow", &models.IVRFlow{}},
		{"CallTransfer", &models.CallTransfer{}},
		{"CallPermission", &models.CallPermission{}},
		{"SIPExtension", &models.SIPExtension{}},
		{"SIPDevice", &models.SIPDevice{}},

		// CRM de ocorrências
		{"OccurrenceStage", &models.OccurrenceStage{}},
		{"OccurrenceParticipant", &models.OccurrenceParticipant{}},
		{"OccurrenceTransfer", &models.OccurrenceTransfer{}},
		{"OccurrenceChannelConfig", &models.OccurrenceChannelConfig{}},
		{"OccurrenceNotification", &models.OccurrenceNotification{}},
		{"OccurrenceNotificationAttempt", &models.OccurrenceNotificationAttempt{}},
		{"OccurrenceSendIntent", &models.OccurrenceSendIntent{}},
		{"OccurrenceCategory", &models.OccurrenceCategory{}},
		{"OccurrenceWhatHappened", &models.OccurrenceWhatHappened{}},
		{"OccurrenceSLAPolicy", &models.OccurrenceSLAPolicy{}},
		{"OccurrenceProcess", &models.OccurrenceProcess{}},
		{"Occurrence", &models.Occurrence{}},
		{"OccurrenceEvent", &models.OccurrenceEvent{}},
		{"OccurrenceCounter", &models.OccurrenceCounter{}},
		{"CRMPipeline", &models.CRMPipeline{}},
		{"CRMStage", &models.CRMStage{}},
		{"SalesOpportunity", &models.SalesOpportunity{}},
		{"SalesOpportunityEvent", &models.SalesOpportunityEvent{}},
		{"SalesTaskAlert", &models.SalesTaskAlert{}},
		{"SalesOpportunityCounter", &models.SalesOpportunityCounter{}},
		{"OccurrenceProcessMessage", &models.OccurrenceProcessMessage{}},
		{"OccurrenceDocument", &models.OccurrenceDocument{}},

		// Chat interno (team_chat)
		{"ChatChannel", &models.ChatChannel{}},
		{"ChatChannelMember", &models.ChatChannelMember{}},
		{"ChatMessage", &models.ChatMessage{}},
		{"ChatRead", &models.ChatRead{}},
		{"ChatMessageReaction", &models.ChatMessageReaction{}},
		{"ChatPollVote", &models.ChatPollVote{}},
		{"OccurrenceFile", &models.OccurrenceFile{}},
		{"NextcloudSettings", &models.NextcloudSettings{}},
		{"NextcloudCredential", &models.NextcloudCredential{}},
		{"ChatAttachment", &models.ChatAttachment{}},
		{"FileScan", &models.FileScan{}},
		{"MetaMedia", &models.MetaMedia{}},
		{"RetentionPolicy", &models.RetentionPolicy{}},
		{"RetentionHold", &models.RetentionHold{}},
		{"RetentionHoldEvent", &models.RetentionHoldEvent{}},
		{"RetentionRun", &models.RetentionRun{}},
		{"RetentionItem", &models.RetentionItem{}},

		// Help Desk — unidade e departamento
		{"Unit", &models.Unit{}},
		{"Department", &models.Department{}},

		{"AuditLog", &models.AuditLog{}},

		// WhatsApp consumption measurement (additive)
		{"WhatsAppRate", &models.WhatsAppRate{}},
		{"MessageUsage", &models.MessageUsage{}},
		{"MessagePricingEvent", &models.MessagePricingEvent{}},
		{"ContactStatusEvent", &models.ContactStatusEvent{}},

		// Configuração de sistema (não por organização)
		{"BrandingSettings", &models.BrandingSettings{}},
	}
}

// AutoMigrate runs auto migration for all models (silent mode)
func AutoMigrate(db *gorm.DB) error {
	migrationModels := GetMigrationModels()
	for _, m := range migrationModels {
		if err := db.AutoMigrate(m.Model); err != nil {
			return err
		}
	}
	return nil
}

// RunMigrationWithProgress runs migrations with a progress bar display
func RunMigrationWithProgress(db *gorm.DB, adminCfg *config.DefaultAdminConfig) error {
	// Silence GORM logging during migration
	silentDB := db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})

	// Whether the "commercial" columns already existed before this boot: the name-based classification runs only
	// when they are introduced, never again, so an administrator's later choice is not overridden at a restart.
	commercialExisted := CommercialColumnsExist(db)

	// Contact status is introduced ONCE, atomically, before anything else touches the contacts table: the column and
	// the derivation of the statuses of the conversations that already exist commit together or not at all. See
	// IntroduceContactStatus. After that no boot ever derives statuses again.
	if _, err := IntroduceContactStatus(silentDB); err != nil {
		fmt.Printf("\n  \033[31m✗ Failed to introduce contact_status\033[0m\n\n")
		return fmt.Errorf("failed to introduce contact_status: %w", err)
	}

	migrationModels := GetMigrationModels()
	indexes := getIndexes()

	// Total steps: models + indexes + default admin check
	totalSteps := len(migrationModels) + len(indexes) + 1
	currentStep := 0
	barWidth := 40

	printProgress := func(step int, total int) {
		percent := float64(step) / float64(total)
		filled := int(percent * float64(barWidth))
		empty := barWidth - filled

		bar := repeatChar("█", filled) + "\033[90m" + repeatChar("░", empty) + "\033[0m"
		fmt.Printf("\r  Running migrations  %s %3d%%", bar, int(percent*100))
		_ = os.Stdout.Sync()
	}

	fmt.Println()

	// Migrate models
	for _, m := range migrationModels {
		printProgress(currentStep, totalSteps)
		if err := silentDB.AutoMigrate(m.Model); err != nil {
			fmt.Printf("\n  \033[31m✗ Migration failed: %s\033[0m\n\n", m.Name)
			return fmt.Errorf("failed to migrate %s: %w", m.Name, err)
		}
		currentStep++
	}

	// Create indexes
	for _, idx := range indexes {
		printProgress(currentStep, totalSteps)
		if err := silentDB.Exec(idx).Error; err != nil {
			fmt.Printf("\n  \033[31m✗ Index creation failed\033[0m\n\n")
			return fmt.Errorf("failed to create index: %w", err)
		}
		currentStep++
	}

	// The one-open-send index is created by the caller as the LAST step of the whole -migrate boot (after the seeds
	// and the backfills): if it cannot be created, everything else is already in place, including the permission
	// that lets a person settle the sends in the way. See EnsureOpenSendIntentUniqueness.

	// One active transfer per contact. Never auto-fixes data: with duplicates
	// present the index is skipped and the offending rows are reported.
	if _, dups, err := EnsureActiveTransferUniqueness(silentDB); err != nil {
		fmt.Printf("\n  \033[31m✗ Active transfer index failed\033[0m\n\n")
		return err
	} else if len(dups) > 0 {
		fmt.Printf("\n  \033[33m! %s NOT created: %d contact(s) have more than one active transfer.\n    Resolve them manually (nothing was changed) and re-run the migration:\033[0m\n%s",
			ActiveTransferIndexName, len(dups), FormatActiveTransferDuplicates(dups))
	}

	// Seed permissions (always run, will skip if already seeded)
	printProgress(currentStep, totalSteps)
	if err := SeedPermissionsAndRoles(silentDB); err != nil {
		fmt.Printf("\n  \033[31m✗ Failed to seed permissions\033[0m\n\n")
		return err
	}

	// Fix existing organizations - link permissions to system roles if missing
	if err := SeedSystemRolesForAllOrgs(silentDB); err != nil {
		fmt.Printf("\n  \033[31m✗ Failed to fix existing role permissions\033[0m\n\n")
		return err
	}

	// Backfill user_organizations from existing users
	if err := MigrateUserOrganizations(silentDB); err != nil {
		fmt.Printf("\n  \033[31m✗ Failed to backfill user organizations\033[0m\n\n")
		return err
	}

	// Create default admin (only runs if no users exist)
	printProgress(currentStep, totalSteps)
	if err := CreateDefaultAdmin(silentDB, adminCfg); err != nil {
		fmt.Printf("\n  \033[31m✗ Setup failed\033[0m\n\n")
		return err
	}
	currentStep++

	// Seed default widgets for all organizations
	printProgress(currentStep, totalSteps)
	if err := SeedDefaultWidgets(silentDB); err != nil {
		fmt.Printf("\n  \033[31m✗ Failed to seed widgets\033[0m\n\n")
		return err
	}

	// Backfill last_inbound_at from existing messages
	if err := BackfillLastInboundAt(silentDB); err != nil {
		fmt.Printf("\n  \033[31m✗ Failed to backfill last_inbound_at\033[0m\n\n")
		return err
	}

	// CRM default pipeline for every org + stage_id backfill (aborts if any opportunity is left without a stage)
	if err := EnsureCRMPipelines(silentDB); err != nil {
		fmt.Printf("\n  \033[31m✗ Failed to set up CRM pipelines\033[0m\n\n")
		return err
	}

	// Classify existing sales teams and departments by name, once, when the commercial flag is introduced
	if err := ApplyCommercialBackfill(silentDB, commercialExisted); err != nil {
		fmt.Println("Failed to backfill commercial departments")
		return err
	}

	printProgress(currentStep, totalSteps)
	fmt.Printf("\n  \033[32m✓ Migration completed\033[0m\n\n")

	return nil
}

// repeatChar repeats a character n times
func repeatChar(char string, n int) string {
	result := ""
	for i := 0; i < n; i++ {
		result += char
	}
	return result
}

// getIndexes returns all index creation SQL statements
func getIndexes() []string {
	// Both the server migration and CreateIndexes (used by tests) read THIS list.
	return append(append(coreIndexes(), crmPipelineSchema()...), knowledge.SchemaSQL...)
}

func coreIndexes() []string {
	return []string{
		// Expand phone_number columns to support group JIDs (e.g., 120363422675615917@g.us)
		`ALTER TABLE contacts ALTER COLUMN phone_number TYPE varchar(50)`,
		`ALTER TABLE chatbot_sessions ALTER COLUMN phone_number TYPE varchar(50)`,
		`ALTER TABLE agent_transfers ALTER COLUMN phone_number TYPE varchar(50)`,
		`ALTER TABLE bulk_message_recipients ALTER COLUMN phone_number TYPE varchar(50)`,
		// Occurrence stages: name uniqueness per scope (organization-wide vs team) and
		// general-state backfill. Additive and idempotent; rows already classified are
		// left alone, so admin edits survive a re-run.
		`DROP INDEX IF EXISTS idx_occ_stage_org_name`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_occ_stage_org_name_org ON occurrence_stages(organization_id, name) WHERE team_id IS NULL AND deleted_at IS NULL`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_occ_stage_team_name ON occurrence_stages(organization_id, team_id, name) WHERE team_id IS NOT NULL AND deleted_at IS NULL`,
		// Internal tickets have no customer, so occurrences.contact_id must accept NULL. GORM's AutoMigrate
		// does NOT drop NOT NULL from a column that already has it, so a database created by the code
		// before internal tickets would keep the constraint and every internal ticket would fail with a
		// 500. Idempotent: a no-op on a column that is already nullable.
		`ALTER TABLE occurrences ALTER COLUMN contact_id DROP NOT NULL`,
		// Automations: one configuration per scope and event (team, unit, organization).
		`DROP INDEX IF EXISTS idx_occ_channel_org`,
		`DROP INDEX IF EXISTS idx_occ_channel_unit`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_occ_auto_org ON occurrence_channel_configs(organization_id, purpose, event) WHERE unit_id IS NULL AND team_id IS NULL AND deleted_at IS NULL`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_occ_auto_unit ON occurrence_channel_configs(organization_id, unit_id, purpose, event) WHERE unit_id IS NOT NULL AND team_id IS NULL AND deleted_at IS NULL`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_occ_auto_team ON occurrence_channel_configs(organization_id, team_id, purpose, event) WHERE team_id IS NOT NULL AND deleted_at IS NULL`,
		// Intents written before the send pipeline existed were only "prepared": keep them visible and inert.
		`UPDATE occurrence_notifications SET status = 'prepared' WHERE status = 'prepared'`,
		`UPDATE occurrence_stages SET general_state = CASE WHEN is_closing THEN 'resolved' WHEN is_initial THEN 'new' WHEN lower(name) = 'aguardando cliente' THEN 'waiting_customer' ELSE 'in_progress' END WHERE general_state = '' OR general_state IS NULL`,
		`UPDATE occurrences o SET general_state = s.general_state FROM occurrence_stages s WHERE s.id = o.stage_id AND (o.general_state = '' OR o.general_state IS NULL)`,
		// Cases attended by a team keep that team as their scope: a fact recorded on the
		// source transfer, filled only where still empty. Cases without one stay restricted.
		`UPDATE occurrences o SET team_id = t.team_id FROM agent_transfers t WHERE o.source_transfer_id = t.id AND o.team_id IS NULL AND t.team_id IS NOT NULL`,
		`UPDATE occurrences o SET unit_id = t.unit_id FROM teams t WHERE o.team_id = t.id AND o.unit_id IS NULL AND t.unit_id IS NOT NULL`,
		// One internal discussion per case.
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_chat_channel_occurrence ON chat_channels(organization_id, occurrence_id) WHERE occurrence_id IS NOT NULL AND deleted_at IS NULL`,
		// Indexes
		`CREATE INDEX IF NOT EXISTS idx_messages_contact_created ON messages(contact_id, created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_messages_conversation ON messages(conversation_id)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_contacts_org_phone ON contacts(organization_id, phone_number)`,
		`CREATE INDEX IF NOT EXISTS idx_contacts_assigned_read ON contacts(assigned_user_id, is_read)`,
		// Contact status: CHECK constraint. Safe to apply before the backfill —
		// AutoMigrate creates the column NOT NULL DEFAULT 'new', so every existing
		// row already satisfies it. Postgres has no ADD CONSTRAINT IF NOT EXISTS.
		`DO $$ BEGIN
			ALTER TABLE contacts ADD CONSTRAINT chk_contacts_contact_status
				CHECK (contact_status IN ('new','in_progress','resolved'));
		EXCEPTION WHEN duplicate_object THEN NULL;
		END $$`,
		`DO $$ BEGIN
			ALTER TABLE contacts ADD CONSTRAINT chk_contacts_contact_type
				CHECK (contact_type IN ('cliente','fornecedor','colaborador'));
		EXCEPTION WHEN duplicate_object THEN NULL;
		END $$`,
		// Opportunity unit of measure: nullable, closed list generated from
		// models.SalesUnitsOfMeasure. Dropped and re-added so a longer list takes
		// effect on the next start (existing rows only hold NULL or listed values).
		`ALTER TABLE sales_opportunities DROP CONSTRAINT IF EXISTS chk_sales_opp_unit_of_measure`,
		salesUnitCheckSQL(),
		// An X2 order may be tracked by only ONE open link: the same (cod_empresa,
		// num_pedido) can never feed two opportunities at once. cod_empresa is only
		// known after the first answer from X2, so unchecked links are not covered
		// (the handlers check num_pedido+documento for those). Created only when no
		// duplicate open links exist yet, so an upgrade never fails on old data.
		`DO $$ BEGIN
			IF EXISTS (SELECT 1 FROM sales_opportunity_xprocess_links
				WHERE cod_empresa IS NOT NULL AND resolved_at IS NULL AND deleted_at IS NULL
				GROUP BY organization_id, cod_empresa, num_pedido HAVING count(*) > 1) THEN
				RAISE NOTICE 'idx_sales_opp_xlink_open_order not created: duplicate open links exist';
			ELSE
				CREATE UNIQUE INDEX IF NOT EXISTS idx_sales_opp_xlink_open_order
					ON sales_opportunity_xprocess_links (organization_id, cod_empresa, num_pedido)
					WHERE cod_empresa IS NOT NULL AND resolved_at IS NULL AND deleted_at IS NULL;
			END IF;
		END $$`,
		// Composite index matching the ListContacts filter + ordering exactly
		`CREATE INDEX IF NOT EXISTS idx_contacts_org_status_lastmsg ON contacts(organization_id, contact_status, last_message_at DESC NULLS LAST)`,
		// Chat interno: cursor de mensagens e unicidade de canal de time / DM.
		`CREATE INDEX IF NOT EXISTS idx_chat_messages_channel_cursor ON chat_messages(channel_id, created_at DESC, id DESC)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_chat_channels_team_unique ON chat_channels(organization_id, team_id) WHERE kind = 'team' AND deleted_at IS NULL`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_chat_channels_dm_unique ON chat_channels(organization_id, dm_user_low_id, dm_user_high_id) WHERE kind = 'dm' AND deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_phone_status ON chatbot_sessions(organization_id, phone_number, status)`,
		`CREATE INDEX IF NOT EXISTS idx_keyword_rules_priority ON keyword_rules(organization_id, is_enabled, priority DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_agent_transfers_active ON agent_transfers(organization_id, phone_number, status)`,
		`CREATE INDEX IF NOT EXISTS idx_agent_transfers_org_contact ON agent_transfers(organization_id, contact_id, status)`,
		`CREATE INDEX IF NOT EXISTS idx_agent_transfers_agent_active ON agent_transfers(agent_id, status) WHERE status = 'active'`,
		`CREATE INDEX IF NOT EXISTS idx_agent_transfers_team ON agent_transfers(team_id, status) WHERE team_id IS NOT NULL`,
		// Agent analytics: closed/active attendances of an organization over a period.
		`CREATE INDEX IF NOT EXISTS idx_agent_transfers_org_status_time ON agent_transfers(organization_id, status, transferred_at DESC)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_whatsapp_accounts_org_phone ON whatsapp_accounts(organization_id, phone_id)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_templates_account_name_lang ON templates(whats_app_account, name, language)`,
		`CREATE INDEX IF NOT EXISTS idx_keyword_rules_account ON keyword_rules(whats_app_account, is_enabled, priority DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_chatbot_flows_account ON chatbot_flows(whats_app_account, is_enabled)`,
		`CREATE INDEX IF NOT EXISTS idx_ai_contexts_account ON ai_contexts(whats_app_account, is_enabled, priority DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_bulk_campaigns_account ON bulk_message_campaigns(whats_app_account, status)`,
		`CREATE INDEX IF NOT EXISTS idx_notification_rules_account ON notification_rules(whats_app_account, is_enabled)`,
		`CREATE INDEX IF NOT EXISTS idx_messages_account ON messages(whats_app_account, created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_contacts_account ON contacts(whats_app_account)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_canned_responses_org_name ON canned_responses(organization_id, name)`,
		`CREATE INDEX IF NOT EXISTS idx_canned_responses_active ON canned_responses(organization_id, is_active, usage_count DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_webhooks_org_active ON webhooks(organization_id, is_active)`,
		`CREATE INDEX IF NOT EXISTS idx_availability_logs_user_time ON user_availability_logs(user_id, started_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_availability_logs_org_time ON user_availability_logs(organization_id, started_at DESC)`,
		// Presence: exactly one open interval per agent and organization, and fast history reads.
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_presence_log_open ON agent_presence_log(organization_id, user_id) WHERE ended_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_presence_log_user_time ON agent_presence_log(organization_id, user_id, started_at DESC)`,
		// Ownership history: one attendance's timeline, and what each agent lost or received.
		`CREATE INDEX IF NOT EXISTS idx_transfer_assignments_transfer ON agent_transfer_assignments(organization_id, transfer_id, occurred_at)`,
		`CREATE INDEX IF NOT EXISTS idx_transfer_assignments_from ON agent_transfer_assignments(organization_id, from_agent_id, occurred_at) WHERE from_agent_id IS NOT NULL`,
		`CREATE INDEX IF NOT EXISTS idx_transfer_assignments_to ON agent_transfer_assignments(organization_id, to_agent_id, occurred_at) WHERE to_agent_id IS NOT NULL`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_sso_providers_org_provider ON sso_providers(organization_id, provider)`,
		// Teams indexes
		`CREATE INDEX IF NOT EXISTS idx_teams_org_active ON teams(organization_id, is_active)`,
		// Create partial unique index (soft-deleted members)
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_team_members_unique ON team_members(team_id, user_id) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_team_members_user ON team_members(user_id)`,
		// Custom roles indexes
		// Names are unique among live roles only: deletion is soft, and the boot recreates a preset the admin
		// deleted under its original name (SeedTeamProfilesForOrg). The old full index aborted that migration.
		`DROP INDEX IF EXISTS idx_custom_roles_org_name`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_custom_roles_org_name_live ON custom_roles(organization_id, name) WHERE deleted_at IS NULL`,
		`CREATE INDEX IF NOT EXISTS idx_custom_roles_org_system ON custom_roles(organization_id, is_system)`,
		`CREATE INDEX IF NOT EXISTS idx_custom_roles_org_default ON custom_roles(organization_id, is_default) WHERE is_default = true`,
		// GIN index for JSONB tag filtering
		`CREATE INDEX IF NOT EXISTS idx_contacts_tags ON contacts USING GIN (tags)`,
		// User organizations
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_user_org_unique ON user_organizations(user_id, organization_id) WHERE deleted_at IS NULL`,
		// Conversation notes
		`CREATE INDEX IF NOT EXISTS idx_conversation_notes_contact ON conversation_notes(organization_id, contact_id, created_at DESC)`,
		// Call logs
		`CREATE INDEX IF NOT EXISTS idx_call_logs_org_status ON call_logs(organization_id, status, created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_call_logs_contact ON call_logs(contact_id, created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_call_logs_wa_call_id ON call_logs(whatsapp_call_id) WHERE whatsapp_call_id != ''`,
		// Softphone
		`CREATE INDEX IF NOT EXISTS idx_call_logs_provider_call_id ON call_logs(provider_call_id) WHERE provider_call_id != ''`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_call_logs_client_ref ON call_logs(organization_id, agent_id, client_call_ref)`,
		`CREATE INDEX IF NOT EXISTS idx_call_logs_sip_live ON call_logs(last_seen_at) WHERE channel = 'sip' AND status IN ('initiating', 'ringing', 'answered')`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_sip_extensions_user ON sip_extensions(organization_id, user_id) WHERE deleted_at IS NULL`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_sip_extensions_account ON sip_extensions(organization_id, username) WHERE deleted_at IS NULL`,
		// IVR flows
		`CREATE INDEX IF NOT EXISTS idx_ivr_flows_org_active ON ivr_flows(organization_id, whatsapp_account, is_active)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_ivr_flows_org_call_start ON ivr_flows(organization_id, whatsapp_account) WHERE is_call_start = true AND is_active = true AND deleted_at IS NULL`,
		// Sales opportunities
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_sales_opp_org_contact_open ON sales_opportunities (organization_id, contact_id) WHERE status = 'aberta' AND deleted_at IS NULL`,
	}
}

// CreateIndexes creates additional indexes not handled by GORM tags
func CreateIndexes(db *gorm.DB) error {
	for _, idx := range getIndexes() {
		if err := db.Exec(idx).Error; err != nil {
			return fmt.Errorf("failed to create index: %w", err)
		}
	}
	if _, dups, err := EnsureActiveTransferUniqueness(db); err != nil {
		return err
	} else if len(dups) > 0 {
		fmt.Printf("WARNING: %s not created, %d contact(s) have duplicate active transfers:\n%s",
			ActiveTransferIndexName, len(dups), FormatActiveTransferDuplicates(dups))
	}
	return nil
}

// CreateDefaultAdmin creates a default admin user if no users exist
// This should only be called once during initial setup
func CreateDefaultAdmin(db *gorm.DB, cfg *config.DefaultAdminConfig) error {
	// Check if admin already exists (using email from config)
	var existingAdmin models.User
	if err := db.Where("email = ?", cfg.Email).First(&existingAdmin).Error; err == nil {
		// Admin already exists, skip
		return nil
	}

	// Find any existing organization, or create "Default Organization" if none exist
	var org models.Organization
	if err := db.First(&org).Error; err != nil {
		// No organizations exist, create default one
		org = models.Organization{
			BaseModel: models.BaseModel{ID: uuid.New()},
			Name:      "Default Organization",
			Settings:  models.JSONB{},
		}
		if err := db.Create(&org).Error; err != nil {
			return fmt.Errorf("failed to create default organization: %w", err)
		}
	}

	// Hash the default password from config
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(cfg.Password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("failed to hash password: %w", err)
	}

	// Seed permissions if not exist
	if err := SeedPermissionsAndRoles(db); err != nil {
		return fmt.Errorf("failed to seed permissions: %w", err)
	}

	// Seed system roles for this organization if not exist
	if err := SeedSystemRolesForOrg(db, org.ID); err != nil {
		return fmt.Errorf("failed to seed system roles: %w", err)
	}

	// Get admin system role for the organization
	var adminRole models.CustomRole
	if err := db.Where("organization_id = ? AND name = ? AND is_system = ?", org.ID, "admin", true).First(&adminRole).Error; err != nil {
		return fmt.Errorf("failed to find admin role: %w", err)
	}

	// Create default admin user (super admin for cross-organization access)
	admin := models.User{
		BaseModel:      models.BaseModel{ID: uuid.New()},
		OrganizationID: org.ID,
		Email:          cfg.Email,
		PasswordHash:   string(passwordHash),
		FullName:       cfg.FullName,
		RoleID:         &adminRole.ID,
		IsActive:       true,
		IsAvailable:    true,
		IsSuperAdmin:   true,
		Settings:       models.JSONB{},
	}
	if err := db.Create(&admin).Error; err != nil {
		return fmt.Errorf("failed to create default admin user: %w", err)
	}

	// Create UserOrganization entry for the default admin
	userOrg := models.UserOrganization{
		BaseModel:      models.BaseModel{ID: uuid.New()},
		UserID:         admin.ID,
		OrganizationID: org.ID,
		RoleID:         &adminRole.ID,
		IsDefault:      true,
	}
	if err := db.Create(&userOrg).Error; err != nil {
		return fmt.Errorf("failed to create user organization entry: %w", err)
	}

	return nil
}

// MigrateUserOrganizations backfills user_organizations from existing users
func MigrateUserOrganizations(db *gorm.DB) error {
	return db.Exec(`
		INSERT INTO user_organizations (id, user_id, organization_id, role_id, is_default, created_at, updated_at)
		SELECT gen_random_uuid(), u.id, u.organization_id, u.role_id, true, NOW(), NOW()
		FROM users u
		LEFT JOIN user_organizations uo ON uo.user_id = u.id AND uo.organization_id = u.organization_id AND uo.deleted_at IS NULL
		WHERE uo.id IS NULL AND u.deleted_at IS NULL
	`).Error
}

// CommercialColumnsExist reports whether teams.commercial and departments.commercial are already in the schema.
// It must be read BEFORE AutoMigrate adds them.
func CommercialColumnsExist(db *gorm.DB) bool {
	m := db.Migrator()
	return m.HasColumn(&models.Team{}, "commercial") && m.HasColumn(&models.Department{}, "commercial")
}

// ApplyCommercialBackfill classifies existing teams and departments named Vendas/Comercial as commercial, but only
// in the boot that introduces the columns (existedBefore == false). Every later boot does nothing, so flipping the
// flag off (or on) from the screens is never undone by a restart.
func ApplyCommercialBackfill(db *gorm.DB, existedBefore bool) error {
	if existedBefore {
		return nil
	}
	return BackfillCommercialDepartments(db)
}

// BackfillCommercialDepartments flags the departments named Vendas/Comercial as commercial, only in
// organizations where no department is flagged yet, and the teams named alike. Call it through
// ApplyCommercialBackfill: on its own it is NOT safe to run at every boot (it would redo the classification).
func BackfillCommercialDepartments(db *gorm.DB) error {
	// teams: the ones named like sales teams (the server also treats those as commercial when they have no department)
	if err := db.Exec(`UPDATE teams SET commercial = true WHERE deleted_at IS NULL AND commercial = false AND (name ILIKE 'vendas%' OR name ILIKE 'comercial%')`).Error; err != nil {
		return err
	}
	return db.Exec(`
		UPDATE departments d SET commercial = true
		WHERE d.deleted_at IS NULL AND d.commercial = false
		  AND (d.name ILIKE 'vendas%' OR d.name ILIKE 'comercial%')
		  AND NOT EXISTS (SELECT 1 FROM departments x WHERE x.organization_id = d.organization_id AND x.deleted_at IS NULL AND x.commercial = true)
	`).Error
}

// contactStatusIntroductionLockKey names the PostgreSQL advisory lock that serializes IntroduceContactStatus. The
// project's other advisory locks use pg_advisory_xact_lock(hashtextextended(<string>, 0)) on strings built from ids and
// short prefixes ("team_rr:<team>", "presence:<org>:<user>", "occurrence_processes_seed:<org>", "<org>/<contact>", the
// chat limits). This key is a fixed string under its own "whatomate:migrate:" namespace, which does not reuse the
// namespaces of the others, so an accidental collision is extremely unlikely. It is not impossible: the hash is 64
// bits. A collision would only make two unrelated operations wait for each other. Do not reuse it for anything else.
const contactStatusIntroductionLockKey = "whatomate:migrate:introduce_contact_status"

// IntroduceContactStatus adds contacts.contact_status to an installation that does not have it yet and derives the
// status of the conversations that already exist, ATOMICALLY and only once.
//
// Why atomic. The column is created NOT NULL DEFAULT 'new', so the moment it exists every conversation says "new".
// If the column were created by the general AutoMigrate and the derivation ran many steps later (as it used to), a
// boot that stopped in between would leave the column in place WITHOUT the derivation, and no later boot could tell
// (the column "already existed"). Here the column, what the derivation reads, and the derivation itself are ONE
// transaction: if any step fails nothing is kept (the column is not left behind) and the next boot starts over.
//
// Why only once. 'new' is not just the column default: it is the live queue of conversations waiting for
// attendance. Deriving again at every boot (the old behaviour) moved every waiting conversation with a recent
// message to 'in_progress' at each restart, emptying the queue and the "Novo" counter.
//
// EXACT behavior:
//   - Does nothing when the contacts table does not exist (a new database: AutoMigrate creates the table with the
//     column and there is nothing to derive) and when contact_status already exists (every later boot).
//   - Otherwise, in one transaction and through that transaction only: adds ONLY the contact_status column, with
//     exactly the model's definition; adds is_read / last_inbound_at only if an old installation still lacks them
//     (the derivation reads them); fills last_inbound_at from the messages (BackfillLastInboundAt) and derives the
//     statuses (BackfillContactStatus). The messages table is used only if it exists.
//   - It never runs AutoMigrate of the Contact model and does not create the CHECK constraint or the index: those
//     stay in the normal flow, which runs afterwards.
//   - Returns whether it introduced the column. Errors are returned as they are, never swallowed.
//
// Concurrent executors. Two -migrate processes can reach this point together (an instance restarted by the
// supervisor while another one is still migrating, a manual run during a deploy, two replicas). The check above is
// only an optimisation that spares the transaction when there is nothing to do: both could see the column missing.
// The authority is the check made INSIDE the transaction after taking a transaction-scoped advisory lock
// (contactStatusIntroductionLockKey, held until commit or rollback, so it also covers a crash). The loser waits, then
// finds the column the winner committed and returns without error and WITHOUT running any backfill. Without the
// lock the loser's ADD COLUMN failed with 'column "contact_status" already exists' and took the boot down.
//
// Cost: ADD COLUMN with a constant default does not rewrite the table (PostgreSQL 11+), but the transaction holds
// the table lock until it commits, so the derivation time (proportional to the number of contacts) is a window in
// which contacts is locked. It happens once, in a -migrate boot that runs before the server accepts requests.
func IntroduceContactStatus(db *gorm.DB) (bool, error) {
	m := db.Migrator()
	// Optimisation only: the authoritative check is the one inside the transaction, after the lock.
	if !m.HasTable(&models.Contact{}) || m.HasColumn(&models.Contact{}, "contact_status") {
		return false, nil
	}
	introduced := true
	err := db.Transaction(func(tx *gorm.DB) error {
		// Serialize concurrent executors BEFORE changing anything. Transaction-scoped: released at commit or rollback.
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", contactStatusIntroductionLockKey).Error; err != nil {
			return fmt.Errorf("locking the contact_status introduction: %w", err)
		}
		tm := tx.Migrator()
		// Look again now that no other executor can be in the middle of it: the winner may have just committed.
		if tm.HasColumn(&models.Contact{}, "contact_status") {
			introduced = false
			return nil
		}
		// contact_status first; the other two only if an old installation lacks them (the derivation reads them).
		for _, col := range []struct{ field, column string }{
			{"ContactStatus", "contact_status"},
			{"IsRead", "is_read"},
			{"LastInboundAt", "last_inbound_at"},
		} {
			if tm.HasColumn(&models.Contact{}, col.column) {
				continue
			}
			if err := tm.AddColumn(&models.Contact{}, col.field); err != nil {
				return fmt.Errorf("adding contacts.%s: %w", col.column, err)
			}
		}
		hasMessages := tm.HasTable(&models.Message{})
		if hasMessages {
			if err := BackfillLastInboundAt(tx); err != nil {
				return fmt.Errorf("backfilling last_inbound_at: %w", err)
			}
		}
		if err := backfillContactStatusActive(tx); err != nil {
			return fmt.Errorf("deriving contact_status (active conversations): %w", err)
		}
		if hasMessages {
			if err := backfillContactStatusResolved(tx); err != nil {
				return fmt.Errorf("deriving contact_status (finished conversations): %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return introduced, nil
}

// BackfillContactStatus derives contact_status for contacts that predate the column.
//
// DO NOT call it at every boot. It acts on contact_status = 'new', and 'new' is also a legitimate live state (the
// queue of conversations waiting for attendance), so running it again moves those conversations to 'in_progress'
// or 'resolved'. It is only correct as part of the one-time introduction of the column, see IntroduceContactStatus
// (which calls it inside its transaction). The earlier comment here claimed it "can never overwrite a status an
// agent set"; that held for statuses set by agents, but not for the waiting queue.
func BackfillContactStatus(db *gorm.DB) error {
	if err := backfillContactStatusActive(db); err != nil {
		return err
	}
	return backfillContactStatusResolved(db)
}

// backfillContactStatusActive: conversations with a recent inbound message, or still unread, are in progress.
func backfillContactStatusActive(db *gorm.DB) error {
	return db.Exec(`
		UPDATE contacts
		SET contact_status = 'in_progress'
		WHERE contact_status = 'new'
		  AND deleted_at IS NULL
		  AND (
		        (last_inbound_at IS NOT NULL AND last_inbound_at > NOW() - INTERVAL '24 hours')
		     OR is_read = false
		  )
	`).Error
}

// backfillContactStatusResolved: contacts with message history but no recent activity are considered done.
func backfillContactStatusResolved(db *gorm.DB) error {
	return db.Exec(`
		UPDATE contacts c
		SET contact_status = 'resolved'
		WHERE c.contact_status = 'new'
		  AND c.deleted_at IS NULL
		  AND EXISTS (
		        SELECT 1 FROM messages m
		        WHERE m.contact_id = c.id AND m.deleted_at IS NULL
		  )
	`).Error
}

// BackfillLastInboundAt sets last_inbound_at for existing contacts from their
// most recent incoming message. Only updates contacts where the field is NULL.
func BackfillLastInboundAt(db *gorm.DB) error {
	return db.Exec(`
		UPDATE contacts c
		SET last_inbound_at = sub.max_created
		FROM (
			SELECT contact_id, MAX(created_at) AS max_created
			FROM messages
			WHERE direction = 'incoming' AND deleted_at IS NULL
			GROUP BY contact_id
		) sub
		WHERE c.id = sub.contact_id AND c.last_inbound_at IS NULL AND c.deleted_at IS NULL
	`).Error
}

// BackfillOccurrenceSourceForManualCases corrects occurrences.source for rows
// that existed before that column did. AutoMigrate adding a column with
// `default:'whatsapp'` backfills every existing row to 'whatsapp', including
// cases that were opened manually (no source_transfer_id) — this undoes that
// for exactly those rows. Guarded by source = 'whatsapp' AND
// source_transfer_id IS NULL, so it never touches a row a later run (or the
// application itself) already set correctly, making it idempotent.
func BackfillOccurrenceSourceForManualCases(db *gorm.DB) error {
	return db.Exec(`
		UPDATE occurrences
		SET source = 'manual'
		WHERE source_transfer_id IS NULL AND source = 'whatsapp'
	`).Error
}

// BackfillWhatHappenedCategory gives each "o que aconteceu" the category its
// active process already pointed to, so the reason → category flow starts with
// the mapping admins had configured. Only fills empty categories, and only in
// organizations where no reason has a category yet: once one exists the
// mapping is the admin's, and a category they cleared on purpose must not come
// back on the next restart.
func BackfillWhatHappenedCategory(db *gorm.DB) error {
	return db.Exec(`
		UPDATE occurrence_what_happened w
		SET category_id = p.category_id
		FROM occurrence_processes p
		WHERE p.what_happened_id = w.id AND p.category_id IS NOT NULL
		  AND p.is_active AND p.deleted_at IS NULL
		  AND w.category_id IS NULL
		  AND NOT EXISTS (
		    SELECT 1 FROM occurrence_what_happened o
		    WHERE o.organization_id = w.organization_id AND o.category_id IS NOT NULL
		  )
	`).Error
}

// EnsureBrandingSettingsRow seeds the one branding_settings row this system
// ever has, keyed by the fixed models.BrandingSettingsSingletonID. Runs once
// at migrate time; ON CONFLICT DO NOTHING makes re-running a safe no-op —
// the same idiom ensureDefaultSLAPolicies already uses for seeding under
// concurrency, here applied to the primary key directly instead of a partial
// unique index (there is exactly one row, ever, so the PK alone is enough).
func EnsureBrandingSettingsRow(db *gorm.DB) error {
	row := models.BrandingSettings{}
	row.ID = models.BrandingSettingsSingletonID
	return db.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error
}

// SeedPermissionsAndRoles seeds the default permissions and system roles
func SeedPermissionsAndRoles(db *gorm.DB) error {
	// Get all default permissions
	defaultPerms := models.DefaultPermissions()

	// Add any missing permissions
	for _, perm := range defaultPerms {
		var existing models.Permission
		if err := db.Where("resource = ? AND action = ?", perm.Resource, perm.Action).First(&existing).Error; err != nil {
			// Permission doesn't exist, create it
			perm.ID = uuid.New()
			if err := db.Create(&perm).Error; err != nil {
				return fmt.Errorf("failed to create permission %s:%s: %w", perm.Resource, perm.Action, err)
			}
		}
	}

	return nil
}

// SeedSystemRolesForAllOrgs creates system roles for all existing organizations
// This is idempotent - it skips organizations that already have system roles
func SeedSystemRolesForAllOrgs(db *gorm.DB) error {
	var orgs []models.Organization
	if err := db.Find(&orgs).Error; err != nil {
		return fmt.Errorf("failed to fetch organizations: %w", err)
	}

	for _, org := range orgs {
		if err := SeedSystemRolesForOrg(db, org.ID); err != nil {
			return fmt.Errorf("failed to seed roles for org %s: %w", org.ID, err)
		}
	}

	// Fix any system roles that don't have permissions linked
	if err := FixSystemRolePermissions(db); err != nil {
		return fmt.Errorf("failed to fix role permissions: %w", err)
	}

	// Migrate existing users from old role column to new role_id
	if err := MigrateExistingUserRoles(db); err != nil {
		return fmt.Errorf("failed to migrate user roles: %w", err)
	}

	// Make admin@admin.com a super admin if exists
	if err := db.Exec("UPDATE users SET is_super_admin = true WHERE email = 'admin@admin.com'").Error; err != nil {
		return fmt.Errorf("failed to set super admin: %w", err)
	}

	return nil
}

// FixSystemRolePermissions links permissions to existing system roles that have no permissions
func FixSystemRolePermissions(db *gorm.DB) error {
	// Get all permissions from database
	var permissions []models.Permission
	if err := db.Find(&permissions).Error; err != nil {
		return fmt.Errorf("failed to fetch permissions: %w", err)
	}

	if len(permissions) == 0 {
		return nil // No permissions to link
	}

	// Create permission map for lookup
	permMap := make(map[string]models.Permission)
	for _, p := range permissions {
		permMap[p.Resource+":"+p.Action] = p
	}

	// Get system role permission mappings
	rolePermissions := models.SystemRolePermissions()

	// Find system roles without permissions
	var systemRoles []models.CustomRole
	if err := db.Where("is_system = ?", true).Find(&systemRoles).Error; err != nil {
		return fmt.Errorf("failed to fetch system roles: %w", err)
	}

	for _, role := range systemRoles {
		// Check if role has permissions
		var permCount int64
		db.Table("role_permissions").Where("custom_role_id = ?", role.ID).Count(&permCount)

		if permCount > 0 {
			continue // Already has permissions, don't overwrite customizations
		}

		// Get the permission keys for this role
		permKeys, ok := rolePermissions[role.Name]
		if !ok {
			continue // Unknown role name
		}

		// Link permissions to role
		var permsToAdd []models.Permission
		for _, key := range permKeys {
			if perm, ok := permMap[key]; ok {
				permsToAdd = append(permsToAdd, perm)
			}
		}

		if len(permsToAdd) > 0 {
			if err := db.Model(&role).Association("Permissions").Replace(permsToAdd); err != nil {
				return fmt.Errorf("failed to link permissions to role %s: %w", role.Name, err)
			}
		}
	}

	return nil
}

// MigrateExistingUserRoles migrates users from the old role column to the new role_id
// This is safe to run on fresh installs - it will simply do nothing if the column doesn't exist
func MigrateExistingUserRoles(db *gorm.DB) error {
	// Check if the old 'role' column exists in the users table
	var columnExists bool
	err := db.Raw(`
		SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_name = 'users' AND column_name = 'role'
		)
	`).Scan(&columnExists).Error
	if err != nil {
		return fmt.Errorf("failed to check for role column: %w", err)
	}

	if !columnExists {
		return nil // Fresh install, no old role column
	}

	// Get users who have old role but no role_id assigned
	type UserWithLegacyRole struct {
		ID             uuid.UUID
		OrganizationID uuid.UUID
		LegacyRole     string
	}

	var usersToMigrate []UserWithLegacyRole
	err = db.Raw(`
		SELECT id, organization_id, role as legacy_role
		FROM users
		WHERE role_id IS NULL AND role IS NOT NULL AND role != ''
	`).Scan(&usersToMigrate).Error
	if err != nil {
		return fmt.Errorf("failed to fetch users with legacy roles: %w", err)
	}

	if len(usersToMigrate) == 0 {
		return nil // No users to migrate
	}

	// Get all system roles grouped by organization
	var systemRoles []models.CustomRole
	if err := db.Where("is_system = ?", true).Find(&systemRoles).Error; err != nil {
		return fmt.Errorf("failed to fetch system roles: %w", err)
	}

	// Create lookup: orgID -> roleName -> roleID
	roleMap := make(map[uuid.UUID]map[string]uuid.UUID)
	for _, role := range systemRoles {
		if roleMap[role.OrganizationID] == nil {
			roleMap[role.OrganizationID] = make(map[string]uuid.UUID)
		}
		roleMap[role.OrganizationID][role.Name] = role.ID
	}

	// Migrate each user
	for _, user := range usersToMigrate {
		orgRoles, ok := roleMap[user.OrganizationID]
		if !ok {
			continue // Organization doesn't have system roles yet
		}

		roleID, ok := orgRoles[user.LegacyRole]
		if !ok {
			continue // Role not found (shouldn't happen for admin/manager/agent)
		}

		// Update user's role_id
		if err := db.Exec("UPDATE users SET role_id = ? WHERE id = ?", roleID, user.ID).Error; err != nil {
			return fmt.Errorf("failed to update user %s role: %w", user.ID, err)
		}
	}

	return nil
}

// SeedSystemRolesForOrg creates system roles for an organization
func SeedSystemRolesForOrg(db *gorm.DB, orgID uuid.UUID) error {
	// Check if system roles exist for this org
	var roleCount int64
	if err := db.Model(&models.CustomRole{}).Where("organization_id = ? AND is_system = ?", orgID, true).Count(&roleCount).Error; err != nil {
		return fmt.Errorf("failed to count roles: %w", err)
	}

	if roleCount > 0 {
		return SeedTeamProfilesForOrg(db, orgID)
	}

	// Get all permissions from database
	var permissions []models.Permission
	if err := db.Find(&permissions).Error; err != nil {
		return fmt.Errorf("failed to fetch permissions: %w", err)
	}

	// Create permission map for lookup
	permMap := make(map[string]models.Permission)
	for _, p := range permissions {
		permMap[p.Resource+":"+p.Action] = p
	}

	// Get system role permission mappings
	rolePermissions := models.SystemRolePermissions()

	// Create system roles
	systemRoles := []struct {
		Name        string
		Description string
		IsDefault   bool
	}{
		{"admin", "Full system access", false},
		{"manager", "Manage chatbot, campaigns, and team operations", false},
		{"agent", "Handle customer conversations", true},
	}

	for _, sr := range systemRoles {
		role := models.CustomRole{
			BaseModel:      models.BaseModel{ID: uuid.New()},
			OrganizationID: orgID,
			Name:           sr.Name,
			Description:    sr.Description,
			IsSystem:       true,
			IsDefault:      sr.IsDefault,
		}

		// Add permissions
		permKeys := rolePermissions[sr.Name]
		for _, key := range permKeys {
			if perm, ok := permMap[key]; ok {
				role.Permissions = append(role.Permissions, perm)
			}
		}

		if err := db.Create(&role).Error; err != nil {
			return fmt.Errorf("failed to create %s role: %w", sr.Name, err)
		}
	}

	return SeedTeamProfilesForOrg(db, orgID)
}

// SeedTeamProfilesForOrg creates the preset team roles the organization is
// missing. A preset counts as present when a role carries its profile key (so a
// renamed preset is not recreated) or, for roles created before keys existed,
// has its name. It never touches an existing role, so edits an admin made to a
// profile survive every restart.
func SeedTeamProfilesForOrg(db *gorm.DB, orgID uuid.UUID) error {
	var permissions []models.Permission
	if err := db.Find(&permissions).Error; err != nil {
		return fmt.Errorf("failed to fetch permissions: %w", err)
	}
	permMap := make(map[string]models.Permission, len(permissions))
	for _, p := range permissions {
		permMap[p.Resource+":"+p.Action] = p
	}

	for _, tp := range models.TeamProfiles() {
		var n int64
		if err := db.Model(&models.CustomRole{}).Where("organization_id = ? AND (name = ? OR profile_key = ?)", orgID, tp.Name, tp.Key).Count(&n).Error; err != nil {
			return fmt.Errorf("failed to look up role %s: %w", tp.Name, err)
		}
		if n > 0 {
			continue
		}
		role := models.CustomRole{
			BaseModel:      models.BaseModel{ID: uuid.New()},
			OrganizationID: orgID,
			Name:           tp.Name,
			Description:    tp.Description,
			ProfileKey:     func() *string { k := tp.Key; return &k }(),
		}
		seen := map[string]bool{}
		for _, key := range tp.Permissions {
			if perm, ok := permMap[key]; ok && !seen[key] {
				seen[key] = true
				role.Permissions = append(role.Permissions, perm)
			}
		}
		if err := db.Create(&role).Error; err != nil {
			return fmt.Errorf("failed to create %s role: %w", tp.Name, err)
		}
	}
	return nil
}

// SeedDefaultWidgets creates default dashboard widgets for all organizations
func SeedDefaultWidgets(db *gorm.DB) error {
	// Find the super admin user (admin@admin.com)
	var superAdmin models.User
	if err := db.Where("email = ?", "admin@admin.com").First(&superAdmin).Error; err != nil {
		// No super admin exists yet, skip widget creation
		return nil
	}

	// Get all organizations
	var orgs []models.Organization
	if err := db.Find(&orgs).Error; err != nil {
		return fmt.Errorf("failed to fetch organizations: %w", err)
	}

	for _, org := range orgs {
		// Skip orgs that already have widgets
		var exists int64
		db.Model(&models.Widget{}).Where("organization_id = ?", org.ID).Count(&exists)
		if exists > 0 {
			continue
		}

		if err := SeedDefaultWidgetsForOrg(db, org.ID, superAdmin.ID); err != nil {
			return err
		}
	}

	return nil
}

// SeedDefaultWidgetsForOrg creates default dashboard widgets for a single organization.
// Used when a new organization is created at runtime.
func SeedDefaultWidgetsForOrg(db *gorm.DB, orgID, userID uuid.UUID) error {
	defaultWidgetsData := []struct {
		Name         string
		Description  string
		DataSource   string
		DisplayType  string
		Color        string
		Config       models.JSONB
		DisplayOrder int
		GridX        int
		GridY        int
		GridW        int
		GridH        int
	}{
		{"Total Messages", "Total number of messages sent and received", "messages", "number", "blue", nil, 1, 0, 0, 3, 3},
		{"Active Contacts", "Number of contacts with recent activity", "contacts", "number", "green", nil, 2, 3, 0, 3, 3},
		{"Chatbot Sessions", "Active chatbot conversation sessions", "sessions", "number", "purple", nil, 3, 6, 0, 3, 3},
		{"Total Campaigns", "Number of bulk message campaigns", "campaigns", "number", "orange", nil, 4, 9, 0, 3, 3},
		{"Recent Messages", "Latest conversations from your contacts", "messages", "table", "", nil, 5, 0, 3, 6, 8},
		{"Quick Actions", "Common tasks and shortcuts", "shortcuts", "shortcuts", "", models.JSONB{"shortcuts": []any{"chat", "campaigns", "templates", "chatbot"}}, 6, 6, 3, 6, 8},
	}

	for _, wd := range defaultWidgetsData {
		displayType := wd.DisplayType
		if displayType == "" {
			displayType = "number"
		}
		widget := models.Widget{
			BaseModel:      models.BaseModel{ID: uuid.New()},
			OrganizationID: orgID,
			UserID:         &userID,
			Name:           wd.Name,
			Description:    wd.Description,
			DataSource:     wd.DataSource,
			Metric:         "count",
			DisplayType:    displayType,
			ShowChange:     displayType == "number",
			Color:          wd.Color,
			Size:           "small",
			Config:         wd.Config,
			DisplayOrder:   wd.DisplayOrder,
			GridX:          wd.GridX,
			GridY:          wd.GridY,
			GridW:          wd.GridW,
			GridH:          wd.GridH,
			IsShared:       true,
			IsDefault:      true,
		}
		if err := db.Create(&widget).Error; err != nil {
			return fmt.Errorf("failed to create widget %s: %w", wd.Name, err)
		}
	}

	return nil
}

// salesUnitCheckSQL builds the CHECK for sales_opportunities.unit_of_measure from
// the single list of valid units.
func salesUnitCheckSQL() string {
	quoted := make([]string, len(models.SalesUnitsOfMeasure))
	for i, u := range models.SalesUnitsOfMeasure {
		quoted[i] = "'" + string(u) + "'"
	}
	return "ALTER TABLE sales_opportunities ADD CONSTRAINT chk_sales_opp_unit_of_measure " +
		"CHECK (unit_of_measure IS NULL OR unit_of_measure IN (" + strings.Join(quoted, ",") + "))"
}
