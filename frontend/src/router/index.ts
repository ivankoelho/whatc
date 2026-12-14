import { createRouter, createWebHistory } from 'vue-router'
import { useAuthStore } from '@/stores/auth'

// Permission-based route meta type
declare module 'vue-router' {
  interface RouteMeta {
    requiresAuth?: boolean
    permission?: string // Resource permission required (e.g., 'analytics', 'chat')
    // Action to check `permission` against — defaults to 'read'. Use
    // 'view_all' for org-wide aggregate views.
    permissionAction?: string
    anyPermission?: string[] // Route is allowed if the user has read on ANY of these (settings hubs)
  }
}

// Get base path from server-injected config or fallback to Vite's BASE_URL
const basePath = (window as any).__BASE_PATH__ ?? import.meta.env.BASE_URL ?? '/'
const normalizedBasePath = basePath.endsWith('/') ? basePath : basePath + '/'

const router = createRouter({
  history: createWebHistory(normalizedBasePath),
  routes: [
    {
      path: '/login',
      name: 'login',
      component: () => import('@/views/auth/LoginView.vue'),
      meta: { requiresAuth: false }
    },
    {
      path: '/register',
      name: 'register',
      component: () => import('@/views/auth/RegisterView.vue'),
      meta: { requiresAuth: false }
    },
    {
      path: '/auth/sso/callback',
      name: 'sso-callback',
      component: () => import('@/views/auth/SSOCallbackView.vue'),
      meta: { requiresAuth: false }
    },
    {
      path: '/',
      component: () => import('@/components/layout/AppLayout.vue'),
      meta: { requiresAuth: true },
      children: [
        {
          path: '',
          name: 'dashboard',
          component: () => import('@/views/dashboard/DashboardView.vue'),
          meta: { permission: 'analytics' }
        },
        {
          // Moved to Análises; keep old links (and their ?tab=) working.
          path: 'chat/usage',
          redirect: (to) => ({ path: '/analytics/whatsapp-usage', query: to.query })
        },
        {
          path: 'phone',
          name: 'phone',
          component: () => import('@/views/chat/PhoneView.vue'),
          meta: { permission: 'sip_calls' }
        },
        {
          path: 'chat/phone', // where it lived before
          redirect: '/phone'
        },
        {
          // Before chat/:contactId? — otherwise "notes" is read as a contact id.
          path: 'chat/notes',
          name: 'chat-notes',
          component: () => import('@/views/chat/NotesView.vue'),
          meta: { permission: 'chat' }
        },
        {
          path: 'chat/:contactId?',
          name: 'chat-conversation',
          component: () => import('@/views/chat/ChatView.vue'),
          props: true,
          meta: { permission: 'chat', stableKey: true }
        },
        {
          // Administration of free channels (composition and state, never messages).
          path: 'team-chat/admin',
          name: 'team-chat-admin',
          component: () => import('@/views/team-chat/TeamChatAdminView.vue'),
          meta: { permission: 'team_chat', permissionAction: 'manage' }
        },
        {
          // Independent of /chat (WhatsApp support): own permission, own screen.
          path: 'team-chat/:channelId?',
          name: 'team-chat',
          component: () => import('@/views/team-chat/TeamChatView.vue'),
          props: true,
          meta: { permission: 'team_chat', stableKey: true }
        },
        {
          path: 'profile',
          name: 'profile',
          component: () => import('@/views/profile/ProfileView.vue')
          // All roles can access profile
        },
        {
          path: 'templates',
          name: 'templates',
          component: () => import('@/views/settings/TemplatesView.vue'),
          meta: { permission: 'templates' }
        },
        {
          path: 'templates/:id',
          name: 'template-detail',
          component: () => import('@/views/settings/TemplateDetailView.vue'),
          meta: { permission: 'templates' }
        },
        {
          path: 'flows',
          name: 'flows',
          component: () => import('@/views/settings/FlowsView.vue'),
          meta: { permission: 'flows.whatsapp' }
        },
        {
          path: 'campaigns',
          name: 'campaigns',
          component: () => import('@/views/settings/CampaignsView.vue'),
          meta: { permission: 'campaigns' }
        },
        {
          path: 'campaigns/:id',
          name: 'campaign-detail',
          component: () => import('@/views/settings/CampaignDetailView.vue'),
          meta: { permission: 'campaigns' }
        },
        {
          path: 'chatbot',
          name: 'chatbot',
          component: () => import('@/views/chatbot/ChatbotView.vue'),
          meta: { permission: 'settings.chatbot' }
        },
        {
          path: 'chatbot/settings',
          redirect: '/settings/chatbot'
        },
        {
          path: 'chatbot/keywords',
          name: 'chatbot-keywords',
          component: () => import('@/views/chatbot/KeywordsView.vue'),
          meta: { permission: 'chatbot.keywords' }
        },
        {
          path: 'chatbot/keywords/:id',
          name: 'keyword-detail',
          component: () => import('@/views/chatbot/KeywordDetailView.vue'),
          meta: { permission: 'chatbot.keywords' }
        },
        {
          path: 'chatbot/flows',
          name: 'chatbot-flows',
          component: () => import('@/views/chatbot/ChatbotFlowsView.vue'),
          meta: { permission: 'flows.chatbot' }
        },
        {
          path: 'chatbot/flows/new',
          name: 'chatbot-flow-new',
          component: () => import('@/views/chatbot/ChatbotFlowBuilderView.vue'),
          meta: { permission: 'flows.chatbot' }
        },
        {
          path: 'chatbot/flows/:id/edit',
          name: 'chatbot-flow-edit',
          component: () => import('@/views/chatbot/ChatbotFlowBuilderView.vue'),
          meta: { permission: 'flows.chatbot' }
        },
        {
          path: 'chatbot/ai',
          name: 'chatbot-ai',
          component: () => import('@/views/chatbot/AIContextsView.vue'),
          meta: { permission: 'chatbot.ai' }
        },
        {
          path: 'chatbot/ai/:id',
          name: 'ai-context-detail',
          component: () => import('@/views/chatbot/AIContextDetailView.vue'),
          meta: { permission: 'chatbot.ai' }
        },
        {
          path: 'chatbot/agents',
          name: 'chatbot-agents',
          component: () => import('@/views/chatbot/AIAgentsView.vue'),
          meta: { permission: 'chatbot.ai' }
        },
        {
          path: 'chatbot/transfers',
          name: 'chatbot-transfers',
          component: () => import('@/views/chatbot/AgentTransfersView.vue'),
          meta: { permission: 'transfers' }
        },
        {
          path: 'crm/occurrences',
          name: 'occurrences',
          component: () => import('@/views/crm/OccurrencesView.vue'),
          meta: { permission: 'occurrences' }
        },
        {
          path: 'crm/occurrences/:id',
          name: 'occurrence-detail',
          component: () => import('@/views/crm/OccurrenceDetailView.vue'),
          meta: { permission: 'occurrences' }
        },
        {
          // The Central de Vendas was retired into CRM › Painel and Negócios (consolidation T9). Old links keep
          // every parameter (store, seller, quick filters, unknown ones); only tab goes, turned into the destination.
          // A deal link always opens Negócios, which shows the deal whatever its situation.
          path: 'sales/operation',
          redirect: to => {
            const { tab, ...query } = to.query
            if (tab === 'dashboard' && !query.opportunity) return { path: '/crm/painel', query }
            return { path: '/crm/deals', query: tab === 'list' ? { view: 'list', ...query } : query }
          }
        },
        {
          // CRM › Painel: the managerial indicators of the pipeline (consolidation T4).
          path: 'crm/painel',
          name: 'crm-panel',
          component: () => import('@/views/crm/CrmPanelView.vue'),
          meta: { permission: 'sales_opportunities' }
        },
        {
          // CRM › Negócios: the pipeline board and list (CRM etapa 5).
          path: 'crm/deals',
          name: 'crm-deals',
          component: () => import('@/views/crm/DealsView.vue'),
          meta: { permission: 'sales_opportunities' }
        },
        {
          // The old sales dashboard: its indicators live in CRM › Painel.
          path: 'sales/dashboard',
          redirect: to => ({ path: '/crm/painel', query: to.query })
        },
        {
          path: 'analytics/agents',
          name: 'agent-analytics',
          component: () => import('@/views/analytics/AgentAnalyticsView.vue'),
          meta: { permission: 'analytics.agents' }
        },
        {
          path: 'analytics/meta-insights',
          name: 'meta-insights',
          component: () => import('@/views/analytics/MetaInsightsView.vue'),
          meta: { permission: 'analytics' }
        },
        {
          path: 'analytics/whatsapp-usage',
          name: 'whatsapp-usage',
          component: () => import('@/views/settings/WhatsAppUsageHubView.vue'),
          meta: { permission: 'whatsapp_usage' }
        },
        {
          path: 'settings',
          name: 'settings',
          component: () => import('@/views/settings/SettingsView.vue'),
          // Geral | Notificações | Chamadas (settings.general). Unidades/Departamentos moved to
          // the access hub; old ?tab= links follow them.
          // units/departments stay in anyPermission so someone with only those (no
          // settings.general) still reaches this route and gets sent to their new home.
          meta: { anyPermission: ['settings.general', 'units', 'departments'] },
          beforeEnter: (to) => {
            if (to.query.tab === 'units' || to.query.tab === 'departments') {
              return { path: '/settings/access', query: { tab: to.query.tab }, replace: true }
            }
            return useAuthStore().hasPermission('settings.general', 'read')
              ? true
              : { path: '/settings/access', replace: true }
          }
        },
        {
          path: 'settings/service',
          name: 'settings-service',
          component: () => import('@/views/settings/ServiceSettingsHubView.vue'),
          meta: { anyPermission: ['settings.chatbot', 'canned_responses', 'tags', 'contacts'] },
          // The knowledge base left this hub and has its own menu entry; keep old links working.
          beforeEnter: (to) => (to.query.tab === 'knowledge' ? { path: '/knowledge', replace: true } : true)
        },
        {
          path: 'knowledge',
          name: 'knowledge',
          component: () => import('@/views/settings/KnowledgeView.vue'),
          meta: { permission: 'knowledge' }
        },
        {
          path: 'knowledge/:id',
          name: 'knowledge-article',
          component: () => import('@/views/settings/KnowledgeArticleView.vue'),
          meta: { permission: 'knowledge' }
        },
        {
          path: 'settings/chatbot',
          name: 'chatbot-settings',
          redirect: () => ({ path: '/settings/service', query: { tab: 'chatbot' } })
        },
        {
          path: 'settings/accounts',
          name: 'accounts',
          component: () => import('@/views/settings/AccountsView.vue'),
          meta: { permission: 'accounts' }
        },
        {
          // Moved to Análises; keep old links (and their ?tab=) working.
          path: 'settings/whatsapp-usage',
          redirect: (to) => ({ path: '/analytics/whatsapp-usage', query: to.query })
        },
        {
          path: 'settings/accounts/:id',
          name: 'account-detail',
          component: () => import('@/views/settings/AccountDetailView.vue'),
          meta: { permission: 'accounts' }
        },
        {
          path: 'settings/canned-responses',
          name: 'canned-responses',
          redirect: () => ({ path: '/settings/service', query: { tab: 'canned-responses' } })
        },
        {
          path: 'settings/canned-responses/:id',
          name: 'canned-response-detail',
          component: () => import('@/views/settings/CannedResponseDetailView.vue'),
          // stableKey reuses the component instance when :id flips from "new"
          // to the new UUID after create, so the locally-set response (and the
          // resulting Save-button reactivity) survives the route change.
          meta: { permission: 'canned_responses', stableKey: true }
        },
        {
          path: 'settings/contacts',
          name: 'contacts',
          redirect: () => ({ path: '/settings/service', query: { tab: 'contacts' } })
        },
        {
          path: 'settings/contacts/:id',
          name: 'contact-detail',
          component: () => import('@/views/settings/ContactDetailView.vue'),
          meta: { permission: 'contacts' }
        },
        {
          path: 'settings/tags',
          name: 'tags',
          redirect: () => ({ path: '/settings/service', query: { tab: 'tags' } })
        },
        {
          path: 'settings/access',
          name: 'settings-access',
          component: () => import('@/views/settings/AccessSettingsHubView.vue'),
          meta: { anyPermission: ['teams', 'users', 'roles', 'units', 'departments'] }
        },
        {
          path: 'settings/users',
          name: 'users',
          redirect: () => ({ path: '/settings/access', query: { tab: 'users' } })
        },
        {
          path: 'settings/users/:id',
          name: 'user-detail',
          component: () => import('@/views/settings/UserDetailView.vue'),
          meta: { permission: 'users' }
        },
        {
          path: 'settings/roles',
          name: 'roles',
          redirect: () => ({ path: '/settings/access', query: { tab: 'roles' } })
        },
        {
          path: 'settings/roles/:id',
          name: 'role-detail',
          component: () => import('@/views/settings/RoleDetailView.vue'),
          meta: { permission: 'roles' }
        },
        {
          path: 'settings/teams',
          name: 'teams',
          redirect: () => ({ path: '/settings/access', query: { tab: 'teams' } })
        },
        {
          path: 'settings/teams/:id',
          name: 'team-detail',
          component: () => import('@/views/settings/TeamDetailView.vue'),
          meta: { permission: 'teams' }
        },
        {
          path: 'settings/integrations',
          name: 'settings-integrations',
          component: () => import('@/views/settings/IntegrationsSettingsHubView.vue'),
          meta: { anyPermission: ['api_keys', 'webhooks', 'custom_actions', 'sip_extensions'] }
        },
        {
          path: 'settings/api-keys',
          name: 'api-keys',
          redirect: () => ({ path: '/settings/integrations', query: { tab: 'api-keys' } })
        },
        {
          path: 'settings/api-keys/:id',
          name: 'api-key-detail',
          component: () => import('@/views/settings/APIKeyDetailView.vue'),
          meta: { permission: 'api_keys' }
        },
        {
          path: 'settings/webhooks',
          name: 'webhooks',
          redirect: () => ({ path: '/settings/integrations', query: { tab: 'webhooks' } })
        },
        {
          path: 'settings/webhooks/:id',
          name: 'webhook-detail',
          component: () => import('@/views/settings/WebhookDetailView.vue'),
          meta: { permission: 'webhooks' }
        },
        {
          path: 'settings/sso',
          name: 'sso-settings',
          component: () => import('@/views/settings/SSOSettingsView.vue'),
          meta: { permission: 'settings.sso' }
        },
        {
          path: 'settings/custom-actions',
          name: 'custom-actions',
          redirect: () => ({ path: '/settings/integrations', query: { tab: 'custom-actions' } })
        },
        {
          path: 'settings/occurrences',
          name: 'settings-occurrences',
          component: () => import('@/views/settings/OccurrenceSettingsHubView.vue'),
          meta: { anyPermission: ['occurrences.stages', 'occurrences.categories', 'occurrences.what_happened', 'occurrences.processes', 'occurrences.sla_policies'] }
        },
        {
          path: 'settings/occurrence-stages',
          name: 'occurrence-stages',
          redirect: () => ({ path: '/settings/occurrences', query: { tab: 'stages' } })
        },
        {
          path: 'settings/units',
          name: 'units',
          redirect: () => ({ path: '/settings/access', query: { tab: 'units' } })
        },
        {
          path: 'settings/departments',
          name: 'departments',
          redirect: () => ({ path: '/settings/access', query: { tab: 'departments' } })
        },
        {
          path: 'settings/occurrence-sla-policies',
          name: 'occurrence-sla-policies',
          redirect: () => ({ path: '/settings/occurrences', query: { tab: 'sla' } })
        },
        {
          path: 'settings/occurrence-categories',
          name: 'occurrence-categories',
          redirect: () => ({ path: '/settings/occurrences', query: { tab: 'categories' } })
        },
        {
          path: 'settings/occurrence-what-happened',
          name: 'occurrence-what-happened',
          redirect: () => ({ path: '/settings/occurrences', query: { tab: 'what-happened' } })
        },
        {
          path: 'settings/occurrence-processes',
          name: 'occurrence-processes',
          redirect: () => ({ path: '/settings/occurrences', query: { tab: 'processes' } })
        },
        {
          path: 'settings/audit-logs',
          name: 'audit-logs',
          component: () => import('@/views/settings/AuditLogsView.vue'),
          meta: { permission: 'audit_logs' }
        },
        {
          path: 'settings/audit-logs/:id',
          name: 'audit-log-detail',
          component: () => import('@/views/settings/AuditLogDetailView.vue'),
          meta: { permission: 'audit_logs' }
        },
        {
          path: 'calling',
          redirect: '/calling/logs'
        },
        {
          path: 'calling/logs',
          name: 'call-logs',
          component: () => import('@/views/calling/CallLogsView.vue'),
          meta: { permission: 'call_logs' }
        },
        {
          path: 'calling/ivr-flows',
          name: 'ivr-flows',
          component: () => import('@/views/calling/IVRFlowsView.vue'),
          meta: { permission: 'ivr_flows' }
        },
        {
          path: 'calling/ivr-flows/:id/edit',
          name: 'ivr-flow-editor',
          component: () => import('@/views/calling/IVRFlowEditorView.vue'),
          meta: { permission: 'ivr_flows' }
        },
        {
          path: 'calling/transfers',
          name: 'call-transfers',
          component: () => import('@/views/calling/CallTransfersView.vue'),
          meta: { permission: 'call_transfers' }
        }
      ]
    },
    {
      path: '/:pathMatch(.*)*',
      name: 'not-found',
      component: () => import('@/views/NotFoundView.vue')
    }
  ]
})

// Navigation items with permissions in priority order (matches AppLayout.vue)
// Used to find the first accessible route for a user
const navigationOrder = [
  { path: '/', permission: 'analytics' },
  { path: '/chat', permission: 'chat' },
  { path: '/team-chat', permission: 'team_chat' },
  { path: '/crm/occurrences', permission: 'occurrences' },
  { path: '/crm/deals', permission: 'sales_opportunities' },
  { path: '/knowledge', permission: 'knowledge' },
  { path: '/phone', permission: 'sip_calls' },
  { path: '/chatbot', permission: 'settings.chatbot', childPaths: [
    { path: '/chatbot', permission: 'settings.chatbot' },
    { path: '/chatbot/keywords', permission: 'chatbot.keywords' },
    { path: '/chatbot/flows', permission: 'flows.chatbot' },
    { path: '/chatbot/ai', permission: 'chatbot.ai' },
    { path: '/chatbot/agents', permission: 'chatbot.ai' }
  ]},
  { path: '/chatbot/transfers', permission: 'transfers' },
  { path: '/analytics/agents', permission: 'analytics.agents' },
  { path: '/analytics/meta-insights', permission: 'analytics' },
  { path: '/analytics/whatsapp-usage', permission: 'whatsapp_usage' },
  { path: '/templates', permission: 'templates' },
  { path: '/flows', permission: 'flows.whatsapp' },
  { path: '/campaigns', permission: 'campaigns' },
  { path: '/calling/logs', permission: 'call_logs', childPaths: [
    { path: '/calling/logs', permission: 'call_logs' },
    { path: '/calling/ivr-flows', permission: 'ivr_flows' },
    { path: '/calling/transfers', permission: 'call_transfers' }
  ]},
  { path: '/settings', permission: 'settings.general', childPaths: [
    { path: '/settings', permission: 'settings.general' },
    { path: '/settings/service', permission: 'settings.chatbot' },
    { path: '/settings/accounts', permission: 'accounts' },
    { path: '/settings/service', permission: 'canned_responses' },
    { path: '/settings/service', permission: 'contacts' },
    { path: '/settings/service', permission: 'tags' },
    { path: '/settings/access', permission: 'teams' },
    { path: '/settings/access', permission: 'users' },
    { path: '/settings/access', permission: 'roles' },
    { path: '/settings/integrations', permission: 'api_keys' },
    { path: '/settings/integrations', permission: 'webhooks' },
    { path: '/settings/integrations', permission: 'custom_actions' },
    { path: '/settings/integrations', permission: 'sip_extensions' },
    { path: '/settings/occurrences', permission: 'occurrences.stages' },
    { path: '/settings', permission: 'units' },
    { path: '/settings', permission: 'departments' },
    { path: '/settings/occurrences', permission: 'occurrences.sla_policies' },
    { path: '/settings/occurrences', permission: 'occurrences.categories' },
    { path: '/settings/occurrences', permission: 'occurrences.what_happened' },
    { path: '/settings/occurrences', permission: 'occurrences.processes' },
    { path: '/settings/sso', permission: 'settings.sso' }
  ]}
]

// Find the first accessible route for the user
function getFirstAccessibleRoute(authStore: ReturnType<typeof useAuthStore>): string {
  for (const item of navigationOrder) {
    // Check if user has permission for this item
    if (authStore.hasPermission(item.permission, 'read')) {
      return item.path
    }
    // Check child paths if available
    if (item.childPaths) {
      for (const child of item.childPaths) {
        if (authStore.hasPermission(child.permission, 'read')) {
          return child.path
        }
      }
    }
  }
  // Fallback to profile (always accessible)
  return '/profile'
}

// Navigation guard
router.beforeEach(async (to, _from, next) => {
  const authStore = useAuthStore()

  // Hydrate the store from localStorage before any route decision — an authenticated user hitting /login must be redirected away.
  if (!authStore.isAuthenticated && (to.meta.requiresAuth !== false || to.name === 'login' || to.name === 'register')) {
    authStore.restoreSession()
  }

  // Check if route requires auth
  if (to.meta.requiresAuth !== false) {
    if (!authStore.isAuthenticated) {
      return next({ name: 'login', query: { redirect: to.fullPath } })
    }

    // Check permission-based access
    const requiredPermission = to.meta.permission
    if (requiredPermission) {
      const requiredAction = to.meta.permissionAction || 'read'
      if (!authStore.hasPermission(requiredPermission, requiredAction)) {
        // Redirect to first accessible page
        return next({ path: getFirstAccessibleRoute(authStore) })
      }
    }

    // Settings hubs: allowed if the user has read on at least one of the
    // group's permissions. Which specific tab they land on is decided
    // inside the hub component (resolveActiveTab), not here.
    const anyPermission = to.meta.anyPermission
    if (anyPermission) {
      if (!anyPermission.some(p => authStore.hasPermission(p, 'read'))) {
        return next({ path: getFirstAccessibleRoute(authStore) })
      }
    }
  } else {
    // Redirect to appropriate page if already logged in
    if (authStore.isAuthenticated && (to.name === 'login' || to.name === 'register')) {
      return next({ path: getFirstAccessibleRoute(authStore) })
    }
  }

  next()
})

export default router
