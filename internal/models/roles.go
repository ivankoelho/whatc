package models

import (
	"github.com/google/uuid"
)

// Permission represents a granular permission for a specific resource and action
type Permission struct {
	BaseModel
	Resource    string `gorm:"size:50;not null;uniqueIndex:idx_permission_resource_action" json:"resource"`
	Action      string `gorm:"size:20;not null;uniqueIndex:idx_permission_resource_action" json:"action"`
	Description string `gorm:"size:200" json:"description"`
}

func (Permission) TableName() string {
	return "permissions"
}

// CustomRole represents a role with specific permissions
type CustomRole struct {
	BaseModel
	OrganizationID uuid.UUID    `gorm:"type:uuid;index;not null;uniqueIndex:idx_custom_roles_org_profile_key,where:profile_key IS NOT NULL AND deleted_at IS NULL" json:"organization_id"`
	Name           string       `gorm:"size:100;not null" json:"name"`
	Description    string       `gorm:"size:500" json:"description"`
	IsSystem       bool         `gorm:"default:false" json:"is_system"`  // true for default admin/manager/agent
	IsDefault      bool         `gorm:"default:false" json:"is_default"` // default role for new users in org
	// ProfileKey identifies a team preset (see TeamProfiles) independently of the name it is shown under, which
	// an administrator can change. NULL for system roles and for roles made by hand. Unique per organization
	// among the roles that are not deleted.
	ProfileKey *string `gorm:"size:50;uniqueIndex:idx_custom_roles_org_profile_key,where:profile_key IS NOT NULL AND deleted_at IS NULL" json:"profile_key,omitempty"`
	Permissions    []Permission `gorm:"many2many:role_permissions;" json:"permissions"`

	// Relations
	Organization *Organization `gorm:"foreignKey:OrganizationID" json:"organization,omitempty"`
}

func (CustomRole) TableName() string {
	return "custom_roles"
}

// RolePermission is the junction table for CustomRole and Permission many-to-many relationship
type RolePermission struct {
	CustomRoleID uuid.UUID `gorm:"type:uuid;primaryKey" json:"custom_role_id"`
	PermissionID uuid.UUID `gorm:"type:uuid;primaryKey" json:"permission_id"`
}

func (RolePermission) TableName() string {
	return "role_permissions"
}

// PermissionResource constants for available resources
const (
	ResourceUsers                = "users"
	ResourceTeams                = "teams"
	ResourceRoles                = "roles"
	ResourceSettingsGeneral      = "settings.general"
	ResourceSettingsChatbot      = "settings.chatbot"
	ResourceSettingsSSO          = "settings.sso"
	ResourceSettingsCalling      = "settings.calling"
	ResourceSettingsNotification = "settings.notification"
	// Chatbot sub-resources — used only as audit_log resource_type values
	// for per-tab activity feeds, not checked by the permission system.
	ResourceSettingsChatbotMessages = "settings.chatbot.messages"
	ResourceSettingsChatbotAgents   = "settings.chatbot.agents"
	ResourceSettingsChatbotHours    = "settings.chatbot.hours"
	ResourceSettingsChatbotSLA      = "settings.chatbot.sla"
	ResourceSettingsChatbotAI       = "settings.chatbot.ai"
	ResourceAccounts                = "accounts"
	ResourceTemplates               = "templates"
	ResourceFlowsWhatsApp           = "flows.whatsapp"
	ResourceFlowsChatbot            = "flows.chatbot"
	ResourceCampaigns               = "campaigns"
	ResourceChatbotKeywords         = "chatbot.keywords"
	ResourceChatbotAI               = "chatbot.ai"
	ResourceChat                    = "chat"
	ResourceChatAssign              = "chat.assign"
	ResourceTeamChat                = "team_chat"
	ResourceContacts                = "contacts"
	ResourceContactName             = "contacts.name"
	ResourceTags                    = "tags"
	ResourceAnalytics               = "analytics"
	ResourceAnalyticsAgents         = "analytics.agents"
	ResourceWhatsAppUsage           = "whatsapp_usage"
	ResourceTransfers               = "transfers"
	ResourceWebhooks                = "webhooks"
	ResourceAPIKeys                 = "api_keys"
	ResourceCannedResponses         = "canned_responses"
	ResourceConversations           = "conversations"
	ResourceCustomActions           = "custom_actions"
	ResourceOrganizations           = "organizations"
	ResourceCallLogs                = "call_logs"
	ResourceIVRFlows                = "ivr_flows"
	ResourceCallTransfers           = "call_transfers"
	ResourceOutgoingCalls           = "outgoing_calls"
	ResourceSIPCalls                = "sip_calls"
	ResourceSIPExtensions           = "sip_extensions"
	ResourceAuditLogs               = "audit_logs"
	ResourceOccurrences             = "occurrences"
	ResourceOccurrenceStages        = "occurrences.stages"
	ResourceOccurrenceCategories    = "occurrences.categories"
	ResourceOccurrenceSLAPolicies   = "occurrences.sla_policies"
	ResourceOccurrenceWhatHappened  = "occurrences.what_happened"
	ResourceOccurrenceProcesses     = "occurrences.processes"
	ResourceUnits                   = "units"
	ResourceDepartments             = "departments"
	ResourceSalesOpportunities      = "sales_opportunities"
	// CRM comercial (pipeline de vendas). Separado de occurrences.* (Protocolos) de propósito.
	ResourceCRMStages    = "crm.stages"
	ResourceCRMPipelines = "crm.pipelines"
	ResourceXProcessIntegration     = "xprocess_integration"
	ResourceKnowledge               = "knowledge"
	ResourceAITools                 = "ai_tools"
)

// PermissionAction constants for available actions
const (
	ActionRead     = "read"
	ActionWrite    = "write"
	ActionDelete   = "delete"
	ActionSync     = "sync"
	ActionExecute  = "execute"
	ActionImport   = "import"
	ActionExport   = "export"
	ActionPickup   = "pickup"
	ActionAssign   = "assign"
	ActionViewAll  = "view_all"
	ActionViewTeam = "view_team"
	ActionManage   = "manage"
	// ActionJoinAny lets the holder enter a private chat channel without being a
	// member (audited, with a reason). Only the system admin role gets it.
	ActionJoinAny = "join_any"
	// ActionResolveSend lets the holder settle a customer send whose outcome the system could not
	// establish (a message that may or may not have reached the customer), after checking the conversation.
	ActionResolveSend = "resolve_send"
	// ActionTriage lets the holder take a conversation that is still "new" (waiting for attendance) into
	// attendance by changing its status by hand, within the conversations they can already access. Replying to
	// the customer already does this for any attendant; this is only the explicit status change, which an
	// ordinary attendant (chat:write alone) cannot do.
	ActionTriage = "triage"
)

// DefaultPermissions returns the list of all available permissions to seed
func DefaultPermissions() []Permission {
	return []Permission{
		// Users
		{Resource: ResourceUsers, Action: ActionRead, Description: "View users"},
		{Resource: ResourceUsers, Action: ActionWrite, Description: "Create and edit users"},
		{Resource: ResourceUsers, Action: ActionDelete, Description: "Delete users"},

		// Teams
		{Resource: ResourceTeams, Action: ActionRead, Description: "View teams"},
		{Resource: ResourceTeams, Action: ActionWrite, Description: "Create and edit teams"},
		{Resource: ResourceTeams, Action: ActionDelete, Description: "Delete teams"},

		// Roles
		{Resource: ResourceRoles, Action: ActionRead, Description: "View roles"},
		{Resource: ResourceRoles, Action: ActionWrite, Description: "Create and edit roles"},
		{Resource: ResourceRoles, Action: ActionDelete, Description: "Delete roles"},

		// Settings
		{Resource: ResourceSettingsGeneral, Action: ActionRead, Description: "View general settings"},
		{Resource: ResourceSettingsGeneral, Action: ActionWrite, Description: "Edit general settings"},
		{Resource: ResourceSettingsChatbot, Action: ActionRead, Description: "View chatbot settings"},
		{Resource: ResourceSettingsChatbot, Action: ActionWrite, Description: "Edit chatbot settings"},
		{Resource: ResourceSettingsSSO, Action: ActionRead, Description: "View SSO settings"},
		{Resource: ResourceSettingsSSO, Action: ActionWrite, Description: "Edit SSO settings"},

		// Accounts
		{Resource: ResourceAccounts, Action: ActionRead, Description: "View WhatsApp accounts"},
		{Resource: ResourceAccounts, Action: ActionWrite, Description: "Create and edit WhatsApp accounts"},
		{Resource: ResourceAccounts, Action: ActionDelete, Description: "Delete WhatsApp accounts"},

		// Templates
		{Resource: ResourceTemplates, Action: ActionRead, Description: "View message templates"},
		{Resource: ResourceTemplates, Action: ActionWrite, Description: "Create and edit templates"},
		{Resource: ResourceTemplates, Action: ActionDelete, Description: "Delete templates"},
		{Resource: ResourceTemplates, Action: ActionSync, Description: "Sync templates with Meta"},

		// WhatsApp Flows
		{Resource: ResourceFlowsWhatsApp, Action: ActionRead, Description: "View WhatsApp flows"},
		{Resource: ResourceFlowsWhatsApp, Action: ActionWrite, Description: "Create and edit WhatsApp flows"},
		{Resource: ResourceFlowsWhatsApp, Action: ActionDelete, Description: "Delete WhatsApp flows"},

		// Chatbot Flows
		{Resource: ResourceFlowsChatbot, Action: ActionRead, Description: "View chatbot flows"},
		{Resource: ResourceFlowsChatbot, Action: ActionWrite, Description: "Create and edit chatbot flows"},
		{Resource: ResourceFlowsChatbot, Action: ActionDelete, Description: "Delete chatbot flows"},

		// Campaigns
		{Resource: ResourceCampaigns, Action: ActionRead, Description: "View campaigns"},
		{Resource: ResourceCampaigns, Action: ActionWrite, Description: "Create and edit campaigns"},
		{Resource: ResourceCampaigns, Action: ActionDelete, Description: "Delete campaigns"},
		{Resource: ResourceCampaigns, Action: ActionExecute, Description: "Execute campaigns"},

		// Chatbot Keywords
		{Resource: ResourceChatbotKeywords, Action: ActionRead, Description: "View keyword rules"},
		{Resource: ResourceChatbotKeywords, Action: ActionWrite, Description: "Create and edit keyword rules"},
		{Resource: ResourceChatbotKeywords, Action: ActionDelete, Description: "Delete keyword rules"},

		// Chatbot AI
		{Resource: ResourceChatbotAI, Action: ActionRead, Description: "View AI contexts"},
		{Resource: ResourceChatbotAI, Action: ActionWrite, Description: "Create and edit AI contexts"},
		{Resource: ResourceChatbotAI, Action: ActionDelete, Description: "Delete AI contexts"},

		// Chat
		{Resource: ResourceChat, Action: ActionRead, Description: "View chat conversations"},
		{Resource: ResourceChat, Action: ActionWrite, Description: "Send messages"},
		{Resource: ResourceChat, Action: ActionTriage, Description: "Take a new conversation into attendance (change its status from new to in progress), within the conversations the user can access"},
		{Resource: ResourceChatAssign, Action: ActionWrite, Description: "Assign conversations to agents"},

		// Chat interno entre usuários (separado do atendimento WhatsApp, "chat")
		{Resource: ResourceTeamChat, Action: ActionRead, Description: "View internal chat channels and messages"},
		{Resource: ResourceTeamChat, Action: ActionWrite, Description: "Send internal chat messages and start direct messages"},
		{Resource: ResourceTeamChat, Action: ActionManage, Description: "Create and manage internal chat channels"},
		{Resource: ResourceTeamChat, Action: ActionDelete, Description: "Delete other users' internal chat messages"},
		{Resource: ResourceTeamChat, Action: ActionJoinAny, Description: "Enter a private internal chat channel without being a member (audited, with a reason)"},

		// Conversations
		{Resource: ResourceConversations, Action: ActionViewAll, Description: "View and act on all conversations, including those assigned to other agents"},
		{Resource: ResourceConversations, Action: ActionViewTeam, Description: "View and act on all conversations of the teams the user belongs to"},

		// Contacts
		{Resource: ResourceContacts, Action: ActionRead, Description: "View contacts"},
		{Resource: ResourceContacts, Action: ActionWrite, Description: "Create and edit contacts"},
		{Resource: ResourceContacts, Action: ActionDelete, Description: "Delete contacts"},
		{Resource: ResourceContacts, Action: ActionImport, Description: "Import contacts"},
		{Resource: ResourceContacts, Action: ActionExport, Description: "Export contacts"},
		// Renomear o contato, separado de contacts:write para que o atendente
		// possa corrigir o nome sem ganhar o contato inteiro.
		{Resource: ResourceContactName, Action: ActionWrite, Description: "Rename contacts"},

		// Tags
		{Resource: ResourceTags, Action: ActionRead, Description: "View tags"},
		{Resource: ResourceTags, Action: ActionWrite, Description: "Create and edit tags"},
		{Resource: ResourceTags, Action: ActionDelete, Description: "Delete tags"},

		// Analytics
		{Resource: ResourceAnalytics, Action: ActionRead, Description: "View analytics dashboard"},
		{Resource: ResourceAnalytics, Action: ActionWrite, Description: "Create and edit dashboard widgets"},
		{Resource: ResourceAnalytics, Action: ActionDelete, Description: "Delete dashboard widgets"},
		{Resource: ResourceAnalyticsAgents, Action: ActionRead, Description: "View agent analytics"},
		{Resource: ResourceAnalyticsAgents, Action: ActionViewTeam, Description: "Supervise in the live panel the agents of the teams the user belongs to (analytics.agents:read is still needed to open the screen)"},
		{Resource: ResourceWhatsAppUsage, Action: ActionRead, Description: "View WhatsApp consumption and the price table"},
		{Resource: ResourceWhatsAppUsage, Action: ActionWrite, Description: "Edit the WhatsApp price table and reprice"},

		// Transfers
		{Resource: ResourceTransfers, Action: ActionRead, Description: "View agent transfers"},
		{Resource: ResourceTransfers, Action: ActionWrite, Description: "Create transfers"},
		{Resource: ResourceTransfers, Action: ActionPickup, Description: "Pickup transfers from queue"},

		// Webhooks
		{Resource: ResourceWebhooks, Action: ActionRead, Description: "View webhooks"},
		{Resource: ResourceWebhooks, Action: ActionWrite, Description: "Create and edit webhooks"},
		{Resource: ResourceWebhooks, Action: ActionDelete, Description: "Delete webhooks"},

		// API Keys
		{Resource: ResourceAPIKeys, Action: ActionRead, Description: "View API keys"},
		{Resource: ResourceAPIKeys, Action: ActionWrite, Description: "Create API keys"},
		{Resource: ResourceAPIKeys, Action: ActionDelete, Description: "Delete API keys"},

		// X2 ERP Integration
		{Resource: ResourceXProcessIntegration, Action: ActionRead, Description: "View the X2 ERP integration settings"},
		{Resource: ResourceXProcessIntegration, Action: ActionWrite, Description: "Configure the X2 ERP integration credential"},

		// Knowledge base (Fase 8A). Admin only until the management screen defines who else.
		{Resource: ResourceKnowledge, Action: ActionRead, Description: "Search and read the knowledge base"},
		{Resource: ResourceKnowledge, Action: ActionWrite, Description: "Create, edit and archive knowledge documents"},

		// AI tools governance (Fase 9B). Admin only: who may let the chatbot's AI use a tool.
		{Resource: ResourceAITools, Action: ActionRead, Description: "View which AI tools are enabled"},
		{Resource: ResourceAITools, Action: ActionWrite, Description: "Enable or disable AI tools for the organization"},

		// Canned Responses
		{Resource: ResourceCannedResponses, Action: ActionRead, Description: "View canned responses"},
		{Resource: ResourceCannedResponses, Action: ActionWrite, Description: "Create and edit canned responses"},
		{Resource: ResourceCannedResponses, Action: ActionDelete, Description: "Delete canned responses"},

		// Custom Actions
		{Resource: ResourceCustomActions, Action: ActionRead, Description: "View custom actions"},
		{Resource: ResourceCustomActions, Action: ActionWrite, Description: "Create and edit custom actions"},
		{Resource: ResourceCustomActions, Action: ActionDelete, Description: "Delete custom actions"},

		// Organizations
		{Resource: ResourceOrganizations, Action: ActionRead, Description: "View organizations"},
		{Resource: ResourceOrganizations, Action: ActionWrite, Description: "Create organizations"},
		{Resource: ResourceOrganizations, Action: ActionDelete, Description: "Delete organizations"},
		{Resource: ResourceOrganizations, Action: ActionAssign, Description: "Manage organization members"},

		// Call Logs
		{Resource: ResourceCallLogs, Action: ActionRead, Description: "View call logs"},

		// IVR Flows
		{Resource: ResourceIVRFlows, Action: ActionRead, Description: "View IVR flows"},
		{Resource: ResourceIVRFlows, Action: ActionWrite, Description: "Create and edit IVR flows"},
		{Resource: ResourceIVRFlows, Action: ActionDelete, Description: "Delete IVR flows"},

		// Call Transfers
		{Resource: ResourceCallTransfers, Action: ActionRead, Description: "View call transfers"},
		{Resource: ResourceCallTransfers, Action: ActionWrite, Description: "Accept and manage call transfers"},

		// Outgoing Calls
		{Resource: ResourceOutgoingCalls, Action: ActionRead, Description: "View outgoing call status"},
		{Resource: ResourceOutgoingCalls, Action: ActionWrite, Description: "Initiate outgoing calls"},

		// Softphone
		{Resource: ResourceSIPCalls, Action: ActionRead, Description: "Use the softphone and receive phone calls"},
		{Resource: ResourceSIPCalls, Action: ActionWrite, Description: "Dial phone numbers on the softphone"},
		{Resource: ResourceSIPExtensions, Action: ActionRead, Description: "View softphone extensions"},
		{Resource: ResourceSIPExtensions, Action: ActionWrite, Description: "Create and edit softphone extensions"},
		{Resource: ResourceSIPExtensions, Action: ActionDelete, Description: "Delete softphone extensions"},

		// Audit Logs
		{Resource: ResourceAuditLogs, Action: ActionRead, Description: "View audit logs"},

		// CRM — ocorrências. `occurrences:read` também cobre a LEITURA das
		// etapas: o quadro não renderiza sem elas, então isso é usar o CRM,
		// não administrá-lo.
		{Resource: ResourceOccurrences, Action: ActionRead, Description: "View occurrences and pipeline stages"},
		{Resource: ResourceOccurrences, Action: ActionWrite, Description: "Create and edit occurrences"},
		// Supervising cases is not supervising conversations: this lets a supervisor see
		// every case of the organization WITHOUT opening any WhatsApp conversation.
		{Resource: ResourceOccurrences, Action: ActionResolveSend, Description: "Settle a customer message whose delivery is unknown, after checking the conversation (does not send anything)"},
		{Resource: ResourceOccurrences, Action: ActionViewAll, Description: "Supervise all occurrences of the organization (cases only; does not open WhatsApp conversations)"},
		// Exclusão permanente de protocolo. Não entra na lista de permissões
		// padrão de nenhum papel: o handler exige super admin explicitamente
		// (bypassa a checagem de permissão normal), então conceder isso a um
		// papel customizado não teria efeito — existe só para aparecer no
		// catálogo/tela de Roles, consistente com todo outro recurso.
		{Resource: ResourceOccurrences, Action: ActionDelete, Description: "Permanently delete occurrences (super admin only)"},

		// CRM — administração do funil, separada de settings.general para que
		// configurar etapas não exija as configurações gerais da organização.
		//
		// `read` aqui governa VER A TELA de configuração, não ler as etapas:
		// a leitura das etapas pela API fica sob occurrences:read, porque o
		// quadro não renderiza sem elas. A chave existe porque a guarda de
		// rota do frontend chama hasPermission(recurso, 'read') com a ação
		// fixa — sem ela a tela fica inalcançável até para o admin.
		{Resource: ResourceOccurrenceStages, Action: ActionRead, Description: "View the occurrence pipeline configuration"},
		{Resource: ResourceOccurrenceStages, Action: ActionWrite, Description: "Create and edit occurrence stages"},
		{Resource: ResourceOccurrenceStages, Action: ActionDelete, Description: "Delete occurrence stages"},
		{Resource: ResourceOccurrenceCategories, Action: ActionRead, Description: "View occurrence categories"},
		{Resource: ResourceOccurrenceCategories, Action: ActionWrite, Description: "Create and edit occurrence categories"},
		{Resource: ResourceOccurrenceCategories, Action: ActionDelete, Description: "Delete occurrence categories"},
		{Resource: ResourceOccurrenceWhatHappened, Action: ActionRead, Description: "View occurrence \"what happened\" reasons"},
		{Resource: ResourceOccurrenceWhatHappened, Action: ActionWrite, Description: "Create and edit occurrence \"what happened\" reasons"},
		{Resource: ResourceOccurrenceWhatHappened, Action: ActionDelete, Description: "Delete occurrence \"what happened\" reasons"},
		{Resource: ResourceOccurrenceSLAPolicies, Action: ActionRead, Description: "View occurrence SLA policies"},
		{Resource: ResourceOccurrenceSLAPolicies, Action: ActionWrite, Description: "Edit occurrence SLA policies"},
		{Resource: ResourceOccurrenceProcesses, Action: ActionRead, Description: "View occurrence processes and their message templates"},
		{Resource: ResourceOccurrenceProcesses, Action: ActionWrite, Description: "Create and edit occurrence processes and message templates"},
		{Resource: ResourceOccurrenceProcesses, Action: ActionDelete, Description: "Delete occurrence processes"},

		// Help Desk — unidade e departamento. Listing is gated on occurrences:read
		// (agents need unit/department names to work a case); these permissions
		// govern administering the catalog itself.
		{Resource: ResourceUnits, Action: ActionRead, Description: "View units"},
		{Resource: ResourceUnits, Action: ActionWrite, Description: "Create and edit units"},
		{Resource: ResourceUnits, Action: ActionDelete, Description: "Delete units"},
		{Resource: ResourceDepartments, Action: ActionRead, Description: "View departments"},
		{Resource: ResourceDepartments, Action: ActionWrite, Description: "Create and edit departments"},
		{Resource: ResourceDepartments, Action: ActionDelete, Description: "Delete departments"},

		// Central de Vendas — funil de oportunidades (Entrega 1). view_all
		// mirrors conversations:view_all's semantics (spec §7): sem ela, o
		// papel só vê/edita as próprias oportunidades (assigned_user_id=self).
		{Resource: ResourceSalesOpportunities, Action: ActionRead, Description: "View sales opportunities"},
		{Resource: ResourceSalesOpportunities, Action: ActionWrite, Description: "Create and edit sales opportunities"},
		{Resource: ResourceSalesOpportunities, Action: ActionViewAll, Description: "View and manage all sales opportunities, including those assigned to other agents"},
		// Store supervisor: the sellers who share a team with the user (a
		// store's sales team is a Team tagged with that unit). Same team
		// definition as conversations:view_team.
		{Resource: ResourceSalesOpportunities, Action: ActionViewTeam, Description: "View and manage the sales opportunities of the sellers in the user's teams"},
		// Exclusão permanente, independente da fase/status. Mesmo padrão de
		// occurrences:delete: não entra na lista de permissões padrão de
		// nenhum papel (o handler exige super admin explicitamente, então
		// conceder isso a um papel customizado não teria efeito) — existe só
		// para aparecer no catálogo/tela de Roles.
		{Resource: ResourceSalesOpportunities, Action: ActionDelete, Description: "Permanently delete sales opportunities (super admin only)"},

		// CRM comercial — etapas do pipeline. Ler as etapas pela API é coberto por
		// sales_opportunities:read (o quadro não renderiza sem elas); crm.stages:read
		// governa ver a configuração. Mover negócios entre etapas é sales_opportunities:write,
		// independente destas: gerir etapas não dá acesso a negócios e vice-versa.
		{Resource: ResourceCRMStages, Action: ActionRead, Description: "View the CRM pipeline stage configuration"},
		{Resource: ResourceCRMStages, Action: ActionWrite, Description: "Create, rename, recolor, reorder and configure CRM stages"},
		{Resource: ResourceCRMStages, Action: ActionDelete, Description: "Delete CRM stages (moving their deals to another stage)"},
		// Reservada: criar e renomear pipelines (ainda sem endpoint). Só o admin recebe.
		{Resource: ResourceCRMPipelines, Action: ActionWrite, Description: "Create and rename CRM pipelines"},
	}
}

// SystemRolePermissions returns the default permission mappings for system roles
func SystemRolePermissions() map[string][]string {
	// Format: "resource:action"
	allPermissions := []string{}
	for _, p := range DefaultPermissions() {
		// chat:triage is the SAC preset's initial-triage permission: the admin already changes any status through
		// contacts:write, so it does not receive it (an administrator can still grant it by hand).
		if p.Resource == ResourceChat && p.Action == ActionTriage {
			continue
		}
		allPermissions = append(allPermissions, p.Resource+":"+p.Action)
	}

	managerPermissions := []string{
		// Teams (read only)
		"teams:read",
		// Settings
		"settings.general:read", "settings.general:write",
		"settings.chatbot:read", "settings.chatbot:write",
		// Accounts
		"accounts:read", "accounts:write", "accounts:delete",
		// Templates
		"templates:read", "templates:write", "templates:delete", "templates:sync",
		// Flows
		"flows.whatsapp:read", "flows.whatsapp:write", "flows.whatsapp:delete",
		"flows.chatbot:read", "flows.chatbot:write", "flows.chatbot:delete",
		// Campaigns
		"campaigns:read", "campaigns:write", "campaigns:delete", "campaigns:execute",
		// Chatbot
		"chatbot.keywords:read", "chatbot.keywords:write", "chatbot.keywords:delete",
		"chatbot.ai:read", "chatbot.ai:write", "chatbot.ai:delete",
		// Chat
		"chat:read", "chat:write", "chat.assign:write",
		// Chat interno
		"team_chat:read", "team_chat:write", "team_chat:manage", "team_chat:delete",
		// CRM: o gestor usa e administra o funil, coerente com ter settings.general:write
		"occurrences:read", "occurrences:write", "occurrences:view_all", "occurrences:resolve_send",
		"occurrences.stages:read", "occurrences.stages:write", "occurrences.stages:delete",
		"occurrences.categories:read", "occurrences.categories:write", "occurrences.categories:delete",
		"occurrences.what_happened:read", "occurrences.what_happened:write", "occurrences.what_happened:delete",
		"occurrences.sla_policies:read", "occurrences.sla_policies:write",
		"units:read", "units:write", "units:delete",
		"departments:read", "departments:write", "departments:delete",
		// Conversations
		"conversations:view_all",
		// Contacts
		"contacts:read", "contacts:write", "contacts:delete", "contacts:import", "contacts:export",
		// Tags
		"tags:read", "tags:write", "tags:delete",
		// Analytics
		"analytics:read", "analytics.agents:read",
		// WhatsApp consumption: the manager reads, only the admin edits prices
		"whatsapp_usage:read",
		// Transfers
		"transfers:read", "transfers:write", "transfers:pickup",
		// Webhooks
		"webhooks:read", "webhooks:write", "webhooks:delete",
		// Canned Responses
		"canned_responses:read", "canned_responses:write", "canned_responses:delete",
		// Custom Actions
		"custom_actions:read", "custom_actions:write", "custom_actions:delete",
		// Organizations (read only)
		"organizations:read",
		// Calling
		"call_logs:read",
		"ivr_flows:read", "ivr_flows:write", "ivr_flows:delete",
		"call_transfers:read", "call_transfers:write",
		"outgoing_calls:read", "outgoing_calls:write",
		// Softphone: useless without an extension, which only the admin registers
		"sip_calls:read", "sip_calls:write",
		// Central de Vendas: o gestor enxerga o funil inteiro, igual a conversations:view_all
		"sales_opportunities:read", "sales_opportunities:write", "sales_opportunities:view_all",
		// CRM comercial: o gestor também administra as etapas do pipeline (não os pipelines)
		"crm.stages:read", "crm.stages:write", "crm.stages:delete",
	}

	agentPermissions := []string{
		// Accounts (read only)
		"accounts:read",
		// Chat
		"chat:read", "chat:write",
		// Chat interno: usa, não administra
		"team_chat:read", "team_chat:write",
		// CRM: o atendente usa; administrar o funil não é papel dele
		"occurrences:read", "occurrences:write",
		// Contacts (read only)
		"contacts:read",
		// Renomear: agilidade no atendimento, sem abrir o resto do contato
		"contacts.name:write",
		// Tags (read only - agents can see tags on contacts)
		"tags:read",
		// Analytics (own)
		"analytics.agents:read",
		// Transfers
		"transfers:read", "transfers:write", "transfers:pickup",
		// Canned Responses (read only)
		"canned_responses:read",
		// Call Logs: agents see only their own (no call_logs:read permission)
		// Call Transfers
		"call_transfers:read", "call_transfers:write",
		// Outgoing Calls
		"outgoing_calls:read", "outgoing_calls:write",
		// Softphone: useless without an extension, which only the admin registers
		"sip_calls:read", "sip_calls:write",
		// Central de Vendas: o agente usa a própria carteira
		"sales_opportunities:read", "sales_opportunities:write",
		// CRM comercial: vê a configuração das etapas, não a altera
		"crm.stages:read",
	}

	return map[string][]string{
		"admin":   allPermissions,
		"manager": managerPermissions,
		"agent":   agentPermissions,
	}
}
