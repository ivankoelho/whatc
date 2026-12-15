import axios, { type AxiosInstance, type AxiosError, type InternalAxiosRequestConfig } from 'axios'

// Get base path from server-injected config or fallback
const basePath = ((window as any).__BASE_PATH__ ?? '').replace(/\/$/, '')
const API_BASE_URL = import.meta.env.VITE_API_URL || `${basePath}/api`

export const api: AxiosInstance = axios.create({
  baseURL: API_BASE_URL,
  timeout: 30000,
  withCredentials: true,
  headers: {
    'Content-Type': 'application/json'
  }
})

// Helper to read a cookie by name
function getCookie(name: string): string | null {
  const match = document.cookie.match(new RegExp('(?:^|; )' + name + '=([^;]*)'))
  return match ? decodeURIComponent(match[1]) : null
}

/**
 * Build standard headers for native fetch() calls.
 * Includes X-Organization-ID (for org switching) and optionally X-CSRF-Token (for mutating requests).
 */
export function getRequestHeaders(opts?: { csrf?: boolean }): Record<string, string> {
  const headers: Record<string, string> = {}
  const selectedOrgId = localStorage.getItem('selected_organization_id')
  if (selectedOrgId) {
    headers['X-Organization-ID'] = selectedOrgId
  }
  if (opts?.csrf) {
    const csrfToken = getCookie('whm_csrf')
    if (csrfToken) {
      headers['X-CSRF-Token'] = csrfToken
    }
  }
  return headers
}

// Request interceptor to add CSRF token and organization header
api.interceptors.request.use(
  (config: InternalAxiosRequestConfig) => {
    // Add CSRF token on mutating requests (cookie-based auth sends cookies automatically)
    const method = (config.method || '').toUpperCase()
    if (method === 'POST' || method === 'PUT' || method === 'DELETE' || method === 'PATCH') {
      const csrfToken = getCookie('whm_csrf')
      if (csrfToken) {
        config.headers['X-CSRF-Token'] = csrfToken
      }
    }
    // Add organization override header for org switching
    const selectedOrgId = localStorage.getItem('selected_organization_id')
    if (selectedOrgId) {
      config.headers['X-Organization-ID'] = selectedOrgId
    }
    return config
  },
  (error: AxiosError) => {
    return Promise.reject(error)
  }
)

// Token refresh mutex — ensures only one refresh runs at a time.
// Without this, multiple concurrent 401s each trigger a refresh, but the
// single-use refresh token (JTI deleted from Redis) causes all but the first
// to fail, which clears auth and logs the user out.
let isRefreshing = false
let refreshSubscribers: Array<(success: boolean) => void> = []

function onRefreshComplete(success: boolean) {
  refreshSubscribers.forEach(cb => cb(success))
  refreshSubscribers = []
}

// refreshAccessToken posts to /auth/refresh. The refresh token is single-use
// with rotation, so two tabs refreshing at once would have the loser's token
// rejected as "revoked" and get logged out. The Web Locks API serializes the
// refresh across all same-origin tabs: each tab refreshes in turn using the
// cookie rotated by the previous holder, so every refresh succeeds instead of
// racing. The in-tab `isRefreshing` mutex still dedupes concurrent 401s within
// a single tab. Falls back to a plain request where Web Locks is unavailable
// (older browsers / insecure contexts).
async function refreshAccessToken(): Promise<void> {
  const doRefresh = () =>
    axios.post(`${API_BASE_URL}/auth/refresh`, {}, { withCredentials: true })

  if (navigator.locks?.request) {
    await navigator.locks.request('whm-token-refresh', async () => {
      await doRefresh()
    })
  } else {
    await doRefresh()
  }
}

// Response interceptor for error handling
api.interceptors.response.use(
  (response) => response,
  async (error: AxiosError) => {
    const originalRequest = error.config as InternalAxiosRequestConfig & { _retry?: boolean }

    // Skip token refresh logic for auth endpoints
    const isAuthEndpoint = originalRequest?.url?.startsWith('/auth/')

    // Handle 401 errors - try to refresh token (but not for auth endpoints)
    if (error.response?.status === 401 && !originalRequest._retry && !isAuthEndpoint) {
      originalRequest._retry = true

      // If a refresh is already in flight, queue this request to wait for it
      if (isRefreshing) {
        return new Promise((resolve, reject) => {
          refreshSubscribers.push((success: boolean) => {
            if (success) {
              resolve(api(originalRequest))
            } else {
              reject(error)
            }
          })
        })
      }

      isRefreshing = true

      try {
        // Browser sends whm_refresh cookie automatically via withCredentials.
        // Serialized across tabs via Web Locks to avoid single-use-token races.
        await refreshAccessToken()

        // Cookies are updated by the server response — notify waiting requests
        onRefreshComplete(true)
        isRefreshing = false

        // Retry the original request
        return api(originalRequest)
      } catch {
        // Refresh failed — notify waiting requests and redirect to login
        onRefreshComplete(false)
        isRefreshing = false

        localStorage.removeItem('user')
        localStorage.removeItem('auth_token')
        localStorage.removeItem('refresh_token')
        window.location.href = basePath + '/login'
      }
    }

    return Promise.reject(error)
  }
)

// API service methods
export const authService = {
  getWSToken: () => api.get('/auth/ws-token'),
}

export const usersService = {
  list: (params?: { search?: string; page?: number; limit?: number; role_id?: string; online_only?: boolean }) =>
    api.get('/users', { params }),
  get: (id: string) => api.get(`/users/${id}`),
  create: (data: { email: string; password: string; full_name: string; role_id?: string }) =>
    api.post('/users', data),
  update: (id: string, data: { email?: string; password?: string; full_name?: string; role_id?: string; is_active?: boolean; xprocess_seller_code?: string }) =>
    api.put(`/users/${id}`, data),
  delete: (id: string) => api.delete(`/users/${id}`),
  me: () => api.get('/me'),
  updateSettings: (data: { email_notifications: boolean; new_message_alerts: boolean; campaign_updates: boolean }) =>
    api.put('/me/settings', data),
  changePassword: (data: { current_password: string; new_password: string }) =>
    api.put('/me/password', data),
  updateAvailability: (isAvailable: boolean) =>
    api.put('/me/availability', { is_available: isAvailable }),
  listMyOrganizations: () => api.get('/me/organizations'),
}

export const apiKeysService = {
  list: (params?: { search?: string; page?: number; limit?: number }) =>
    api.get<{ api_keys: any[]; total?: number }>('/api-keys', { params }),
  get: (id: string) => api.get(`/api-keys/${id}`),
  create: (data: { name: string; expires_at?: string }) =>
    api.post('/api-keys', data),
  update: (id: string, data: { is_active?: boolean }) =>
    api.put(`/api-keys/${id}`, data),
  delete: (id: string) => api.delete(`/api-keys/${id}`)
}

export interface XProcessIntegrationStatus {
  base_url: string
  is_active: boolean
  is_configured: boolean
}

// Which parts of the sales screens this organization uses (the X2 order needs the integration; direcionamento is a
// retail funnel rule that can be switched off in Settings).
export const salesFeaturesService = {
  get: () => api.get<{ data: { xprocess: boolean; direcionamento: boolean; sla: boolean } }>('/sales-features'),
}

export const xprocessIntegrationService = {
  get: () => api.get<{ data: XProcessIntegrationStatus }>('/xprocess-integration'),
  upsert: (payload: { base_url: string; api_key: string }) =>
    api.put<{ data: XProcessIntegrationStatus }>('/xprocess-integration', payload),
  test: (payload: { base_url: string; api_key: string }) =>
    api.post<{ data: { message: string } }>('/xprocess-integration/test', payload),
}

export interface WhatsAppAccountUpdatePayload {
  name?: string
  app_id?: string
  phone_id?: string
  business_id?: string
  access_token?: string
  app_secret?: string
  webhook_verify_token?: string
  api_version?: string
  is_default_incoming?: boolean
  is_default_outgoing?: boolean
  auto_read_receipt?: boolean
  business_calling_enabled?: boolean
  direct_send_enabled?: boolean
  default_team_id?: string | null
}

export const accountsService = {
  list: () => api.get('/accounts')
}

export const contactsService = {
  list: (params?: { search?: string; page?: number; limit?: number; tags?: string; status?: string; contact_type?: string; unit_id?: string; department_id?: string }) =>
    api.get('/contacts', { params }),
  statusCounts: () => api.get('/contacts/counts'),
  updateStatus: (id: string, status: 'new' | 'in_progress' | 'resolved') =>
    api.put(`/contacts/${id}/status`, { contact_status: status }),
  pin: (id: string) => api.put(`/contacts/${id}/pin`),
  unpin: (id: string) => api.delete(`/contacts/${id}/pin`),
  get: (id: string) => api.get(`/contacts/${id}`),
  create: (data: any) => api.post('/contacts', data),
  lookup: (phone: string) => api.get('/contacts/lookup', { params: { phone } }),
  update: (id: string, data: any) => api.put(`/contacts/${id}`, data),
  delete: (id: string) => api.delete(`/contacts/${id}`),
  assign: (id: string, userId: string | null) =>
    api.put(`/contacts/${id}/assign`, { user_id: userId }),
  updateTags: (id: string, tags: string[]) =>
    api.put(`/contacts/${id}/tags`, { tags }),
  updateName: (id: string, name: string) =>
    api.put(`/contacts/${id}/name`, { name }),
  getSessionData: (id: string) => api.get(`/contacts/${id}/session-data`),
  getStatusEvents: (id: string) => api.get(`/contacts/${id}/status-events`),
  markRead: (id: string) => api.post(`/contacts/${encodeURIComponent(id)}/mark-read`),
  notifyTyping: (id: string) => api.post(`/contacts/${id}/typing`),
}

// Generic Import/Export Service
export interface ExportColumn {
  key: string
  label: string
}

export interface ExportConfig {
  table: string
  columns: ExportColumn[]
  default_columns: string[]
}

export interface ImportConfig {
  table: string
  required_columns: ExportColumn[]
  optional_columns: ExportColumn[]
  unique_column: string
}

export interface ImportResult {
  created: number
  updated: number
  skipped: number
  errors: number
  messages: string[]
}

export const dataService = {
  // Get export configuration for a table
  getExportConfig: (table: string) => api.get<ExportConfig>(`/export/${table}/config`),

  // Get import configuration for a table
  getImportConfig: (table: string) => api.get<ImportConfig>(`/import/${table}/config`),

  // Export data - returns CSV blob
  exportData: async (table: string, columns?: string[], filters?: Record<string, string>) => {
    const response = await api.post('/export', { table, columns, filters }, {
      responseType: 'blob'
    })
    return response
  },

  // Import data from CSV file
  importData: (table: string, file: File, updateOnDuplicate?: boolean, columnMapping?: Record<string, string>) => {
    const formData = new FormData()
    formData.append('file', file)
    formData.append('table', table)
    if (updateOnDuplicate) {
      formData.append('update_on_duplicate', 'true')
    }
    if (columnMapping) {
      formData.append('column_mapping', JSON.stringify(columnMapping))
    }
    return api.post<ImportResult>('/import', formData, {
      headers: { 'Content-Type': 'multipart/form-data' }
    })
  }
}

export const messagesService = {
  list: (contactId: string, params?: { page?: number; limit?: number; before_id?: string; account?: string }) =>
    api.get(`/contacts/${contactId}/messages`, { params }),
  send: (
    contactId: string,
    data: {
      type: string
      content: any
      reply_to_message_id?: string
      whatsapp_account?: string
      // Interactive payload. Mirrors backend InteractiveContent.
      interactive?: {
        type: 'button' | 'cta_url' | 'list' | 'voice_call' | 'flow'
        body: string
        buttons?: Array<{ id: string; title: string }>
        button_text?: string
        url?: string
        // voice_call only
        display_text?: string
        ttl_minutes?: number
        // flow only
        flow_id?: string
        first_screen?: string
        header?: string
      }
    },
  ) => api.post(`/contacts/${contactId}/messages`, data),
  sendTemplate: (contactId: string, data: { template_name: string; template_params?: Record<string, string>; header_params?: Record<string, string>; button_params?: Record<string, string>; account_name?: string }, headerFile?: File) => {
    if (headerFile) {
      const formData = new FormData()
      formData.append('contact_id', contactId)
      formData.append('template_name', data.template_name)
      if (data.template_params) {
        formData.append('template_params', JSON.stringify(data.template_params))
      }
      if (data.header_params) {
        formData.append('header_params', JSON.stringify(data.header_params))
      }
      if (data.button_params) {
        formData.append('button_params', JSON.stringify(data.button_params))
      }
      if (data.account_name) {
        formData.append('account_name', data.account_name)
      }
      formData.append('header_file', headerFile)
      return api.post('/messages/template', formData, {
        headers: { 'Content-Type': 'multipart/form-data' }
      })
    }
    return api.post('/messages/template', { contact_id: contactId, ...data })
  },
  sendReaction: (contactId: string, messageId: string, emoji: string) =>
    api.post(`/contacts/${contactId}/messages/${messageId}/reaction`, { emoji })
}

export const templatesService = {
  list: (params?: { status?: string; category?: string; account?: string; search?: string; page?: number; limit?: number }) =>
    api.get<{ templates: any[]; total?: number }>('/templates', { params }),
  get: (id: string) => api.get(`/templates/${id}`),
  uploadMedia: (accountName: string, file: File) => {
    const formData = new FormData()
    formData.append('file', file)
    formData.append('account', accountName)
    return api.post('/templates/upload-media', formData, {
      headers: { 'Content-Type': 'multipart/form-data' }
    })
  }
}

export const flowsService = {
  list: (params?: { account?: string; search?: string; page?: number; limit?: number }) =>
    api.get<{ flows: any[]; total?: number }>('/flows', { params }),
  create: (data: any) => api.post('/flows', data),
  update: (id: string, data: any) => api.put(`/flows/${id}`, data),
  delete: (id: string) => api.delete(`/flows/${id}`),
  saveToMeta: (id: string) => api.post(`/flows/${id}/save-to-meta`),
  publish: (id: string) => api.post(`/flows/${id}/publish`),
  duplicate: (id: string) => api.post(`/flows/${id}/duplicate`),
  sync: (whatsappAccount: string) => api.post('/flows/sync', { whatsapp_account: whatsappAccount })
}

export const campaignsService = {
  list: (params?: { status?: string; from?: string; to?: string; search?: string; page?: number; limit?: number }) =>
    api.get('/campaigns', { params }),
  get: (id: string) => api.get(`/campaigns/${id}`),
  create: (data: any) => api.post('/campaigns', data),
  update: (id: string, data: any) => api.put(`/campaigns/${id}`, data),
  delete: (id: string) => api.delete(`/campaigns/${id}`),
  start: (id: string) => api.post(`/campaigns/${id}/start`),
  pause: (id: string) => api.post(`/campaigns/${id}/pause`),
  cancel: (id: string) => api.post(`/campaigns/${id}/cancel`),
  retryFailed: (id: string) => api.post(`/campaigns/${id}/retry-failed`),
  // Recipients
  getRecipients: (id: string) => api.get(`/campaigns/${id}/recipients`),
  addRecipients: (id: string, recipients: Array<{ phone_number: string; recipient_name?: string; template_params?: Record<string, any>; header_params?: Record<string, any>; valid_until?: string }>) =>
    api.post(`/campaigns/${id}/recipients/import`, { recipients }),
  addRecipientsFromContacts: (id: string, filters: { ddds?: string[]; contact_type?: string; unit_id?: string; department_id?: string }, dryRun = false) =>
    api.post(`/campaigns/${id}/recipients/from-contacts`, { ...filters, dry_run: dryRun }),
  deleteRecipient: (campaignId: string, recipientId: string) =>
    api.delete(`/campaigns/${campaignId}/recipients/${recipientId}`),
  // Media
  uploadMedia: (campaignId: string, file: File) => {
    const formData = new FormData()
    formData.append('file', file)
    return api.post(`/campaigns/${campaignId}/media`, formData, {
      headers: { 'Content-Type': 'multipart/form-data' }
    })
  },
  getMedia: (campaignId: string) =>
    api.get(`/campaigns/${campaignId}/media`, { responseType: 'arraybuffer' })
}

export const chatbotService = {
  // Settings
  getSettings: () => api.get('/chatbot/settings'),
  updateSettings: (data: any) => api.put('/chatbot/settings', data),
  // Models offered by the provider itself. apiKey is optional: without it the
  // saved key is used (server side, only for the provider it belongs to).
  listAIModels: (provider: string, apiKey?: string) =>
    api.post('/chatbot/ai/models', { provider, ...(apiKey ? { api_key: apiKey } : {}) }),

  // Keywords
  listKeywords: (params?: { search?: string; page?: number; limit?: number }) =>
    api.get<{ rules: any[]; total?: number }>('/chatbot/keywords', { params }),
  getKeyword: (id: string) => api.get(`/chatbot/keywords/${id}`),
  createKeyword: (data: any) => api.post('/chatbot/keywords', data),
  updateKeyword: (id: string, data: any) => api.put(`/chatbot/keywords/${id}`, data),
  deleteKeyword: (id: string) => api.delete(`/chatbot/keywords/${id}`),

  // Flows
  listFlows: (params?: { search?: string; page?: number; limit?: number }) =>
    api.get<{ flows: any[]; total?: number }>('/chatbot/flows', { params }),
  getFlow: (id: string) => api.get(`/chatbot/flows/${id}`),
  createFlow: (data: any) => api.post('/chatbot/flows', data),
  updateFlow: (id: string, data: any) => api.put(`/chatbot/flows/${id}`, data),
  deleteFlow: (id: string) => api.delete(`/chatbot/flows/${id}`),

  // Flow export/import (portable JSON between installations)
  exportFlow: (flowId: string) => api.post('/chatbot/export', { flow_id: flowId }),
  importFlow: (payload: any) => api.post('/chatbot/import', payload),

  // AI Contexts
  listAIContexts: (params?: { search?: string; page?: number; limit?: number }) =>
    api.get<{ contexts: any[]; total?: number }>('/chatbot/ai-contexts', { params }),
  getAIContext: (id: string) => api.get(`/chatbot/ai-contexts/${id}`),
  createAIContext: (data: any) => api.post('/chatbot/ai-contexts', data),
  updateAIContext: (id: string, data: any) => api.put(`/chatbot/ai-contexts/${id}`, data),
  deleteAIContext: (id: string) => api.delete(`/chatbot/ai-contexts/${id}`),

  // AI Agents
  listAIAgents: (params?: { page?: number; limit?: number }) =>
    api.get<{ agents: any[]; total?: number }>('/chatbot/ai-agents', { params }),
  getAIAgent: (id: string) => api.get(`/chatbot/ai-agents/${id}`),
  createAIAgent: (data: any) => api.post('/chatbot/ai-agents', data),
  updateAIAgent: (id: string, data: any) => api.put(`/chatbot/ai-agents/${id}`, data),
  deleteAIAgent: (id: string) => api.delete(`/chatbot/ai-agents/${id}`),
  getAIAgentReadiness: (id: string) => api.get(`/chatbot/ai-agents/${id}/readiness`),

  // Agent Transfers
  listTransfers: (params?: {
    status?: string
    agent_id?: string
    team_id?: string
    limit?: number
    offset?: number
    include?: string // 'all' | 'contact,agent,team' etc.
  }) => api.get('/chatbot/transfers', { params }),
  createTransfer: (data: {
    contact_id: string
    whatsapp_account: string
    agent_id?: string
    team_id?: string
    notes?: string
    source?: string
  }) => api.post('/chatbot/transfers', data),
  pickNextTransfer: () => api.post('/chatbot/transfers/pick'),
  resumeTransfer: (id: string) => api.put(`/chatbot/transfers/${id}/resume`),
  assignTransfer: (id: string, agentId: string | null, teamId?: string | null) =>
    api.put(`/chatbot/transfers/${id}/assign`, { agent_id: agentId, team_id: teamId }),
  // The people a conversation may be handed to. Needs transfers:write only (not users:read).
  listTransferAgents: () =>
    api.get<{ data: { agents: { id: string; full_name: string; is_active: boolean; is_available: boolean; is_online: boolean }[] } }>('/chatbot/transfers/agents'),
  // The active teams a conversation may be handed to. Needs transfers:write only (not teams:read).
  listTransferTeams: () =>
    api.get<{ data: { teams: Pick<Team, 'id' | 'name' | 'is_active' | 'unit_id' | 'department_id' | 'assignment_strategy'>[] } }>('/chatbot/transfers/teams')
}

export interface CannedResponseButton {
  id: string
  title: string
  type?: 'reply' | 'url' | 'phone' | 'voice_call' | 'flow'
  url?: string
  phone_number?: string
  ttl_minutes?: number
  flow_id?: string
  screen?: string
}

export interface CannedResponse {
  id: string
  name: string
  shortcut: string
  content: string
  category: string
  is_active: boolean
  usage_count: number
  buttons?: CannedResponseButton[]
  created_at: string
  updated_at: string
}

interface CannedResponseUpsertPayload {
  name?: string
  shortcut?: string
  content?: string
  category?: string
  is_active?: boolean
  buttons?: CannedResponseButton[]
}

export const cannedResponsesService = {
  list: (params?: { category?: string; search?: string; active_only?: string; page?: number; limit?: number }) =>
    api.get<{ canned_responses: CannedResponse[]; total?: number }>('/canned-responses', { params }),
  get: (id: string) => api.get<CannedResponse>(`/canned-responses/${id}`),
  create: (data: CannedResponseUpsertPayload & { name: string; content: string }) =>
    api.post('/canned-responses', data),
  update: (id: string, data: CannedResponseUpsertPayload) =>
    api.put(`/canned-responses/${id}`, data),
  delete: (id: string) => api.delete(`/canned-responses/${id}`),
  use: (id: string) => api.post(`/canned-responses/${id}/use`)
}

export const agentAnalyticsService = {
  getSummary: (params?: { from?: string; to?: string; agent_id?: string }) =>
    api.get('/analytics/agents', { params }),
  getLive: () => api.get('/analytics/agents/live')
}

export const agentAttendanceService = {
  get: (params?: Record<string, string>) => api.get('/analytics/agents/attendance', { params })
}

export interface OccurrenceAlert {
  id: string
  kind: 'assigned' | 'transferred' | 'team'
  created_at: string
  seen_at?: string
  occurrence_id: string
  protocol_number: string
  title: string
  contact_name: string
  category_name?: string
  what_happened?: string
  priority: 'low' | 'normal' | 'high' | 'urgent'
  opened_at: string
  actor_name?: string
}

/** An overdue next task of one of the caller's open opportunities (header bell). */
export interface SalesTaskAlert {
  id: string
  created_at: string
  seen_at?: string
  sales_opportunity_id: string
  opportunity_number: string
  contact_name: string
  task_at: string
  task_note: string
}

export const salesTaskAlertsService = {
  list: () => api.get<ApiEnvelope<{ alerts: SalesTaskAlert[]; unseen: number }>>('/sales-task-alerts'),
  markSeen: () => api.put('/sales-task-alerts/seen'),
  markOneSeen: (id: string) => api.put(`/sales-task-alerts/${id}/seen`),
  dismiss: (id: string) => api.put(`/sales-task-alerts/${id}/dismiss`),
  dismissAll: () => api.put('/sales-task-alerts/dismiss-all'),
}

export const occurrenceAlertsService = {
  list: () => api.get<ApiEnvelope<{ alerts: OccurrenceAlert[]; unseen: number }>>('/occurrence-alerts'),
  markSeen: () => api.put('/occurrence-alerts/seen'),
  dismiss: (id: string) => api.put(`/occurrence-alerts/${id}/dismiss`),
  dismissAll: () => api.put('/occurrence-alerts/dismiss-all'),
}

// Meta WhatsApp Analytics Types
export type MetaAnalyticsType =
  | 'analytics'
  | 'conversation_analytics'
  | 'pricing_analytics'
  | 'template_analytics'
  | 'call_analytics'

export type MetaGranularity = 'HALF_HOUR' | 'DAY' | 'MONTH'

export interface MetaAnalyticsAccount {
  id: string
  name: string
  phone_id: string
}

export interface MetaMessagingDataPoint {
  start: number
  end: number
  sent: number
  delivered: number
}

interface MetaConversationDataPoint {
  start: number
  end: number
  conversation: number
  conversation_type: string
  conversation_direction: string
  conversation_category: string
  cost: number
}

export interface MetaPricingDataPoint {
  start: number
  end: number
  volume: number
  cost: number
  country?: string              // Country code (IN, US, etc.)
  pricing_type?: string         // FREE_CUSTOMER_SERVICE, FREE_ENTRY_POINT, REGULAR
  pricing_category?: string     // MARKETING, UTILITY, AUTHENTICATION, SERVICE, etc.
  tier?: string                 // Pricing tier
}

interface MetaTemplateCostItem {
  type: string    // amount_spent, cost_per_delivered, cost_per_url_button_click
  value?: number  // The cost value
}

interface MetaTemplateClickItem {
  type: string           // quick_reply_button, unique_url_button
  button_content: string // The button text
  count: number          // Number of clicks
}

export interface MetaTemplateDataPoint {
  start: number
  end: number
  template_id: string
  sent: number
  delivered: number
  read: number
  replied?: number
  clicked?: MetaTemplateClickItem[]  // Array of button click details
  cost?: MetaTemplateCostItem[]
}

export interface MetaCallDataPoint {
  start: number
  end: number
  count: number
  cost: number
  average_duration: number
  direction?: string // USER_INITIATED or BUSINESS_INITIATED
}

interface MetaAnalyticsData {
  id: string
  analytics?: {
    granularity: string
    data_points: MetaMessagingDataPoint[]
  }
  conversation_analytics?: {
    granularity: string
    data_points: MetaConversationDataPoint[]
  }
  pricing_analytics?: {
    granularity: string
    data_points: MetaPricingDataPoint[]
  }
  template_analytics?: {
    granularity: string
    data_points: MetaTemplateDataPoint[]
  }
  call_analytics?: {
    granularity: string
    data_points: MetaCallDataPoint[]
  }
}

export interface MetaAnalyticsResponse {
  account_id: string
  account_name: string
  data: MetaAnalyticsData | null
  template_names?: Record<string, string> // meta_template_id -> template name
  currency?: string // ISO 4217 code the WABA is billed in, from Meta
}

export const metaAnalyticsService = {
  get: (params: {
    account_id?: string
    analytics_type: MetaAnalyticsType
    start: string
    end: string
    granularity?: MetaGranularity
    template_ids?: string
  }) => api.get<{ accounts: MetaAnalyticsResponse[]; cached: boolean }>('/analytics/meta', { params }),

  getAccounts: () => api.get<{ accounts: MetaAnalyticsAccount[] }>('/analytics/meta/accounts'),

  refresh: () => api.post('/analytics/meta/refresh')
}

// Dashboard Widgets (customizable analytics)
export interface DashboardWidget {
  id: string
  name: string
  description: string
  data_source: string
  metric: string
  field: string
  filters: Array<{ field: string; operator: string; value: string }>
  display_type: string
  chart_type: string
  group_by_field: string
  show_change: boolean
  color: string
  size: string
  display_order: number
  grid_x: number
  grid_y: number
  grid_w: number
  grid_h: number
  config: Record<string, any>
  is_shared: boolean
  is_default: boolean
  is_owner: boolean
  created_by: string
  created_at: string
  updated_at: string
}

export interface WidgetData {
  widget_id: string
  value: number
  change: number
  prev_value: number
  chart_data: Array<{ label: string; value: number }>
  data_points: Array<{ label: string; value: number; color?: string }>
  grouped_series?: {
    labels: string[]
    datasets: Array<{ label: string; data: number[] }>
  }
  table_rows?: Array<{
    id: string
    label: string
    sub_label: string
    status: string
    direction?: string
    created_at: string
  }>
}

interface DataSourceInfo {
  name: string
  label: string
  fields: string[]
}

export interface LayoutItem {
  id: string
  grid_x: number
  grid_y: number
  grid_w: number
  grid_h: number
}

export const widgetsService = {
  list: () => api.get<{ widgets: DashboardWidget[] }>('/widgets'),
  create: (data: {
    name: string
    description?: string
    data_source: string
    metric: string
    field?: string
    filters?: Array<{ field: string; operator: string; value: string }>
    display_type?: string
    chart_type?: string
    group_by_field?: string
    show_change?: boolean
    color?: string
    size?: string
    config?: Record<string, any>
    is_shared?: boolean
  }) => api.post<DashboardWidget>('/widgets', data),
  update: (id: string, data: Partial<{
    name: string
    description: string
    data_source: string
    metric: string
    field: string
    filters: Array<{ field: string; operator: string; value: string }>
    display_type: string
    chart_type: string
    group_by_field: string
    show_change: boolean
    color: string
    size: string
    config: Record<string, any>
    is_shared: boolean
  }>) => api.put<DashboardWidget>(`/widgets/${id}`, data),
  delete: (id: string) => api.delete(`/widgets/${id}`),
  getAllData: (params?: { from?: string; to?: string }) =>
    api.get<{ data: Record<string, WidgetData> }>('/widgets/data', { params }),
  getDataSources: () => api.get<{
    data_sources: DataSourceInfo[]
    metrics: string[]
    display_types: string[]
    operators: Array<{ value: string; label: string }>
  }>('/widgets/data-sources'),
  saveLayout: (layout: LayoutItem[]) =>
    api.post('/widgets/layout', { layout })
}

export const organizationService = {
  getSettings: () => api.get('/org/settings'),
  updateSettings: (data: {
    mask_phone_numbers?: boolean
    sales_direcionamento_enabled?: boolean
    timezone?: string
    date_format?: string
    name?: string
    calling_enabled?: boolean
    max_call_duration?: number
    transfer_timeout_secs?: number
    hold_music_file?: string
    ringback_file?: string
    meta_app_id?: string
    meta_config_id?: string
    meta_app_secret?: string
  }) => api.put('/org/settings', data),
  uploadOrgAudio: (file: File, type: 'hold_music' | 'ringback') => {
    const formData = new FormData()
    formData.append('file', file)
    return api.post(`/org/audio?type=${type}`, formData, {
      headers: { 'Content-Type': 'multipart/form-data' }
    })
  }
}

// Branding (system-wide, not per-organization — see docs/superpowers/specs/2026-09-15-login-branding-design.md)
export const brandingService = {
  getPublic: () => api.get<ApiEnvelope<{
    environment_label?: string | null
    login_background_url: string | null
    logo_url: string | null
    wallpaper_url: string | null
    system_name: string | null
    footer_text: string | null
    footer_version: string | null
    /** System theme (app shell) for every user; never null. */
    ui_theme: 'bitrix' | 'classic'
  }>>('/branding'),
  uploadLoginBackground: (file: File) => {
    const formData = new FormData()
    formData.append('file', file)
    return api.post('/branding/login-background', formData, {
      headers: { 'Content-Type': 'multipart/form-data' }
    })
  },
  deleteLoginBackground: () => api.delete('/branding/login-background'),
  uploadLogo: (file: File) => {
    const formData = new FormData()
    formData.append('file', file)
    return api.post('/branding/logo', formData, {
      headers: { 'Content-Type': 'multipart/form-data' }
    })
  },
  deleteLogo: () => api.delete('/branding/logo'),
  uploadWallpaper: (file: Blob) => {
    const formData = new FormData()
    formData.append('file', file, 'wallpaper.jpg')
    return api.post<ApiEnvelope<{ wallpaper_url: string }>>('/branding/wallpaper', formData, {
      headers: { 'Content-Type': 'multipart/form-data' }
    })
  },
  deleteWallpaper: () => api.delete('/branding/wallpaper'),
  updateFooter: (data: { system_name?: string; footer_text?: string; footer_version?: string; ui_theme?: 'bitrix' | 'classic' }) =>
    api.put<ApiEnvelope<{ system_name: string; footer_text: string; footer_version: string; ui_theme: string }>>('/branding/footer', data),
}

// Organizations
export interface Organization {
  id: string
  name: string
  slug?: string
  created_at: string
}

export const organizationsService = {
  list: () => api.get<{ organizations: Organization[] }>('/organizations'),
  create: (data: { name: string }) => api.post('/organizations', data),
  // Members
  addMember: (data: { user_id?: string; email?: string; role_id?: string }) =>
    api.post('/organizations/members', data),
}

export interface Webhook {
  id: string
  name: string
  url: string
  events: string[]
  headers: Record<string, string>
  is_active: boolean
  has_secret: boolean
  created_at: string
  updated_at: string
}

export interface WebhookEvent {
  value: string
  label: string
  description: string
}

export interface Team {
  id: string
  name: string
  description: string
  assignment_strategy: 'round_robin' | 'load_balanced' | 'manual'
  per_agent_timeout_secs: number
  is_active: boolean
  // Sales team: never a protocol destination.
  commercial?: boolean
  unit_id?: string
  department_id?: string
  member_count: number
  members?: TeamMember[]
  created_by_id?: string
  created_by_name?: string
  updated_by_id?: string
  updated_by_name?: string
  created_at: string
  updated_at: string
}

export interface TeamMember {
  id: string
  team_id?: string
  user_id: string
  role: 'manager' | 'agent'
  last_assigned_at: string | null
  // Flat structure from API
  full_name: string
  email: string
  is_available: boolean
  // Optional nested user for local additions
  user?: {
    id: string
    full_name: string
    email: string
    is_available: boolean
  }
}

export const teamsService = {
  list: (params?: { search?: string; page?: number; limit?: number }) =>
    api.get<{ teams: Team[] }>('/teams', { params }),
  get: (id: string) => api.get<{ team: Team }>(`/teams/${id}`),
  create: (data: {
    name: string
    description?: string
    assignment_strategy?: 'round_robin' | 'load_balanced' | 'manual'
    per_agent_timeout_secs?: number
    unit_id?: string
    department_id?: string
  }) => api.post<{ team: Team }>('/teams', data),
  update: (id: string, data: {
    name?: string
    description?: string
    assignment_strategy?: 'round_robin' | 'load_balanced' | 'manual'
    per_agent_timeout_secs?: number
    is_active?: boolean
    unit_id?: string
    department_id?: string
  }) => api.put<{ team: Team }>(`/teams/${id}`, data),
  delete: (id: string) => api.delete(`/teams/${id}`),
  // Members
  listMembers: (teamId: string) => api.get<{ members: TeamMember[] }>(`/teams/${teamId}/members`),
  addMember: (teamId: string, data: { user_id: string; role?: 'manager' | 'agent' }) =>
    api.post<{ member: TeamMember }>(`/teams/${teamId}/members`, data),
  removeMember: (teamId: string, userId: string) =>
    api.delete(`/teams/${teamId}/members/${userId}`)
}

// Audit Logs
export interface AuditLogChange {
  field: string
  old_value: any
  new_value: any
}

export interface AuditLogEntry {
  id: string
  resource_type: string
  resource_id: string
  user_id: string
  user_name: string
  action: 'created' | 'updated' | 'deleted'
  changes: AuditLogChange[]
  created_at: string
}

export const auditLogsService = {
  get: (id: string) =>
    api.get<AuditLogEntry>(`/audit-logs/${id}`),
  list: (params?: {
    resource_type?: string
    resource_id?: string
    user_id?: string
    action?: string
    from?: string
    to?: string
    page?: number
    limit?: number
  }) =>
    api.get<{ audit_logs: AuditLogEntry[]; total: number }>('/audit-logs', { params }),
}

export const webhooksService = {
  list: (params?: { search?: string; page?: number; limit?: number }) =>
    api.get<{ webhooks: Webhook[]; available_events: WebhookEvent[]; total?: number }>('/webhooks', { params }),
  get: (id: string) => api.get<Webhook>(`/webhooks/${id}`),
  create: (data: {
    name: string
    url: string
    events: string[]
    headers?: Record<string, string>
    secret?: string
  }) => api.post<Webhook>('/webhooks', data),
  update: (id: string, data: {
    name?: string
    url?: string
    events?: string[]
    headers?: Record<string, string>
    secret?: string
    is_active?: boolean
  }) => api.put<Webhook>(`/webhooks/${id}`, data),
  delete: (id: string) => api.delete(`/webhooks/${id}`),
  test: (id: string) => api.post(`/webhooks/${id}/test`)
}

export interface CustomAction {
  id: string
  name: string
  icon: string
  action_type: 'webhook' | 'url' | 'javascript'
  config: {
    url?: string
    method?: string
    headers?: Record<string, string>
    body?: string
    open_in_new_tab?: boolean
    code?: string
  }
  is_active: boolean
  display_order: number
  created_at: string
  updated_at: string
}

export interface ActionResult {
  success: boolean
  message?: string
  redirect_url?: string
  clipboard?: string
  toast?: {
    message: string
    type: 'success' | 'error' | 'info' | 'warning'
  }
  data?: Record<string, any>
}

export const customActionsService = {
  list: (params?: { search?: string; page?: number; limit?: number }) =>
    api.get<{ custom_actions: CustomAction[]; total?: number }>('/custom-actions', { params }),
  get: (id: string) => api.get<CustomAction>(`/custom-actions/${id}`),
  create: (data: {
    name: string
    icon?: string
    action_type: 'webhook' | 'url' | 'javascript'
    config: Record<string, any>
    is_active?: boolean
    display_order?: number
  }) => api.post<CustomAction>('/custom-actions', data),
  update: (id: string, data: {
    name?: string
    icon?: string
    action_type?: 'webhook' | 'url' | 'javascript'
    config?: Record<string, any>
    is_active?: boolean
    display_order?: number
  }) => api.put<CustomAction>(`/custom-actions/${id}`, data),
  delete: (id: string) => api.delete(`/custom-actions/${id}`),
  execute: (id: string, contactId: string) =>
    api.post<ActionResult>(`/custom-actions/${id}/execute`, { contact_id: contactId })
}

// Roles and Permissions
export interface Permission {
  id: string
  resource: string
  action: string
  description: string
  key: string // "resource:action"
  // Presentation metadata from the backend catalog (functional group + order).
  group?: string
  group_order?: number
  sort_order?: number
}

export interface Role {
  id: string
  name: string
  description: string
  is_system: boolean
  is_default: boolean
  permissions: string[] // ["resource:action", ...]
  user_count: number
  created_at: string
  updated_at: string
}

export const rolesService = {
  list: (params?: { search?: string; page?: number; limit?: number }) =>
    api.get<{ roles: Role[] }>('/roles', { params }),
  get: (id: string) => api.get<Role>(`/roles/${id}`),
  create: (data: { name: string; description?: string; is_default?: boolean; permissions: string[] }) =>
    api.post<Role>('/roles', data),
  update: (id: string, data: { name?: string; description?: string; is_default?: boolean; permissions?: string[] }) =>
    api.put<Role>(`/roles/${id}`, data),
  delete: (id: string) => api.delete(`/roles/${id}`)
}

export const permissionsService = {
  list: () => api.get<{ permissions: Permission[] }>('/permissions')
}

// Tags
export interface Tag {
  name: string
  color: string
  created_at: string
  updated_at: string
}

export const tagsService = {
  list: (params?: { search?: string; page?: number; limit?: number }) =>
    api.get<{ tags: Tag[]; total?: number; page?: number; limit?: number }>('/tags', { params }),
  create: (data: { name: string; color?: string }) =>
    api.post<Tag>('/tags', data),
  update: (name: string, data: { name?: string; color?: string }) =>
    api.put<Tag>(`/tags/${encodeURIComponent(name)}`, data),
  delete: (name: string) => api.delete(`/tags/${encodeURIComponent(name)}`)
}

// Conversation Notes
export interface ConversationNote {
  id: string
  contact_id: string
  created_by_id: string
  created_by_name: string
  content: string
  created_at: string
  updated_at: string
}

export const notesService = {
  list: (contactId: string, params?: { limit?: number; before?: string }) =>
    api.get<{ notes: ConversationNote[]; total: number; has_more: boolean }>(`/contacts/${contactId}/notes`, { params }),
  create: (contactId: string, data: { content: string }) =>
    api.post<ConversationNote>(`/contacts/${contactId}/notes`, data),
  update: (contactId: string, noteId: string, data: { content: string }) =>
    api.put<ConversationNote>(`/contacts/${contactId}/notes/${noteId}`, data),
  delete: (contactId: string, noteId: string) =>
    api.delete(`/contacts/${contactId}/notes/${noteId}`)
}

// Internal chat (team_chat). The server decides who can see what: every id sent
// here is checked again there, and an inaccessible channel answers 404.
export type TeamChatChannelKind = 'team' | 'channel' | 'dm' | 'occurrence'

export interface TeamChatChannel {
  id: string
  kind: TeamChatChannelKind
  name: string
  team_id?: string
  dm_user_id?: string
  // The case a discussion belongs to (kind "occurrence"): the chat links back to it.
  occurrence_id?: string
  occurrence_kind?: 'service' | 'internal'
  unread_count: number
  last_message_at?: string
  created_at: string
  // Free channels only
  archived_at?: string
  my_role?: 'owner' | 'member'
  member_count?: number
  created_by_name?: string
}

export interface TeamChatMessage {
  id: string
  channel_id: string
  user_id: string
  user_name: string
  body: string
  parent_id?: string
  context_type?: string
  context_id?: string
  created_at: string
  edited_at?: string
  // "system" messages are the channel's own record (member added, renamed...): no body,
  // meta holds the event and its parameters for the UI to translate.
  kind?: 'user' | 'system'
  meta?: Record<string, string>
  // The quote of the message this one answers, and the emojis on it.
  reply_to?: TeamChatReplyTo
  reactions?: TeamChatReaction[]
  attachments?: TeamChatAttachment[]
  // Set when the message is a poll: the options with their tally and the viewer's own votes.
  poll?: TeamChatPoll
}

export interface TeamChatPollOption {
  id: string
  label: string
  count: number
  mine: boolean
  voters: string[]
}

export interface TeamChatPoll {
  multiple: boolean
  options: TeamChatPollOption[]
  voters: number
}

export interface NextcloudStatus {
  configured: boolean
  connected: boolean
  base_url?: string
  username?: string
  can_configure: boolean
}

export interface NextcloudCalendarSettings {
  enabled: boolean
  calendar_path: string
  username: string
  time_zone: string
  slot_minutes: number
  buffer_minutes: number
  min_notice_hours: number
  lookahead_days: number
  /** weekday (0 = Sunday) to "HH:MM-HH:MM"; a missing weekday is closed */
  hours: Record<string, string>
  location: string
  /** the calendar's public embed page (the CRM's Calendar tab); accepts the <iframe> code or the link when saving */
  embed_url?: string
}

export interface NextcloudEntry {
  name: string
  path: string
  is_dir: boolean
  size: number
  mime?: string
}

export const nextcloudService = {
  status: () => api.get<NextcloudStatus>('/integrations/nextcloud'),
  saveServer: (baseUrl: string) => api.put('/integrations/nextcloud', { base_url: baseUrl }),
  connect: (username: string, appPassword: string) =>
    api.put('/integrations/nextcloud/me', { username, app_password: appPassword }),
  disconnect: () => api.delete('/integrations/nextcloud/me'),
  getCalendar: () => api.get<{ configured: boolean; calendar?: NextcloudCalendarSettings; password_set?: boolean }>('/integrations/nextcloud/calendar'),
  saveCalendar: (body: Partial<NextcloudCalendarSettings> & { app_password?: string }) => api.put('/integrations/nextcloud/calendar', body),
  /** the address of the CRM's Calendar tab (anyone who reads the pipeline); empty when none is set */
  getCalendarEmbed: () => api.get<{ url: string; can_configure: boolean }>('/integrations/nextcloud/calendar/embed'),
  /** reads the free times, writes one test event and removes it */
  testCalendar: () => api.post<{ slots: string[]; write_checked: boolean; cleanup_failed?: boolean }>('/integrations/nextcloud/calendar/test'),
  files: (path: string) => api.get<{ path: string; entries: NextcloudEntry[] }>('/integrations/nextcloud/files', { params: { path } })
}

/** Antimalware verdict of a stored file: only "clean" can be opened. */
export type FileScanStatus = 'pending' | 'clean' | 'infected' | 'error' | 'skipped'

export interface TeamChatAttachment {
  id: string
  scan_status?: FileScanStatus
  kind: 'image' | 'audio' | 'file'
  name: string
  mime: string
  size: number
  width?: number
  height?: number
  duration_ms?: number
  /** Only on the upload answer: how long the pending file is guaranteed to live. */
  pending_ttl_ms?: number
}

export interface TeamChatReplyTo {
  id: string
  user_id?: string
  user_name: string
  snippet: string
  deleted: boolean
  // First file of the original, for quoting a message that has no text.
  attachment_kind?: 'image' | 'audio' | 'file'
  attachment_name?: string
}

export interface TeamChatReaction {
  code: string
  count: number
  mine: boolean
  names: string[]
}

export interface TeamChatMember {
  user_id: string
  name: string
  role: 'owner' | 'member'
  is_online: boolean
}

// Composition and state of a free channel; never its messages.
export interface TeamChatAdminChannel {
  id: string
  name: string
  kind: string
  created_at: string
  created_by_name?: string
  archived_at?: string
  owners: TeamChatMember[]
  members: TeamChatMember[]
}

export interface TeamChatUser {
  id: string
  full_name: string
  is_online: boolean
}

export const teamChatService = {
  channels: () => api.get<{ channels: TeamChatChannel[] }>('/team-chat/channels'),
  users: (q?: string) => api.get<{ users: TeamChatUser[] }>('/team-chat/users', { params: q ? { q } : undefined }),
  searchOccurrences: (q: string) => api.get<{ channels: TeamChatChannel[] }>('/team-chat/occurrence-search', { params: { q } }),
  createChannel: (data: { name: string; member_ids?: string[] }) =>
    api.post<TeamChatChannel>('/team-chat/channels', data),
  openDM: (userId: string) => api.post<TeamChatChannel>('/team-chat/dm', { user_id: userId }),
  messages: (channelId: string, params?: { before_id?: string; limit?: number }) =>
    api.get<{ messages: TeamChatMessage[]; has_more: boolean }>(`/team-chat/channels/${channelId}/messages`, { params }),
  send: (channelId: string, body: string, parentId?: string, attachmentIds?: string[]) =>
    api.post<TeamChatMessage>(`/team-chat/channels/${channelId}/messages`, {
      body,
      ...(parentId ? { parent_id: parentId } : {}),
      ...(attachmentIds?.length ? { attachment_ids: attachmentIds } : {})
    }),
  uploadAttachment: (
    channelId: string, file: File,
    opts: { audioMs?: number; onProgress?: (pct: number) => void; signal?: AbortSignal } = {}
  ) => {
    const form = new FormData()
    form.append('file', file)
    if (opts.audioMs !== undefined) {
      form.append('kind', 'audio')
      form.append('duration_ms', String(Math.round(opts.audioMs)))
    }
    return api.post<TeamChatAttachment>(`/team-chat/channels/${channelId}/attachments`, form, {
      // The instance defaults to JSON; a multipart body needs its own type (with boundary).
      headers: { 'Content-Type': 'multipart/form-data' },
      signal: opts.signal,
      onUploadProgress: e => { if (e.total) opts.onProgress?.(Math.round((e.loaded / e.total) * 100)) }
    })
  },
  attachNextcloudFile: (channelId: string, path: string) =>
    api.post<TeamChatAttachment>(`/team-chat/channels/${channelId}/nextcloud-files`, { path }),
  createPoll: (channelId: string, data: { question: string; options: string[]; multiple: boolean }) =>
    api.post<TeamChatMessage>(`/team-chat/channels/${channelId}/polls`, data),
  votePoll: (messageId: string, optionIds: string[]) =>
    api.put<{ poll: TeamChatPoll }>(`/team-chat/messages/${messageId}/poll-vote`, { option_ids: optionIds }),
  discardAttachment: (channelId: string, attachmentId: string) =>
    api.delete(`/team-chat/channels/${channelId}/attachments/${attachmentId}`),
  message: (messageId: string) => api.get<TeamChatMessage>(`/team-chat/messages/${messageId}`),
  react: (messageId: string, code: string) =>
    api.put<{ reactions: TeamChatReaction[] }>(`/team-chat/messages/${messageId}/reactions/${code}`),
  unreact: (messageId: string, code: string) =>
    api.delete<{ reactions: TeamChatReaction[] }>(`/team-chat/messages/${messageId}/reactions/${code}`),
  edit: (messageId: string, body: string) =>
    api.put<TeamChatMessage>(`/team-chat/messages/${messageId}`, { body }),
  remove: (messageId: string) => api.delete(`/team-chat/messages/${messageId}`),
  markRead: (channelId: string) => api.post(`/team-chat/channels/${channelId}/read`),
  typing: (channelId: string) => api.post(`/team-chat/channels/${channelId}/typing`, {}),

  // Channel management (free channels). The server decides who may do what.
  archivedChannels: () =>
    api.get<{ channels: TeamChatChannel[] }>('/team-chat/channels', { params: { archived: 'true' } }),
  members: (channelId: string) =>
    api.get<{ members: TeamChatMember[] }>(`/team-chat/channels/${channelId}/members`),
  addMember: (channelId: string, userId: string) =>
    api.post(`/team-chat/channels/${channelId}/members`, { user_id: userId }),
  removeMember: (channelId: string, memberId: string) =>
    api.delete(`/team-chat/channels/${channelId}/members/${memberId}`),
  leave: (channelId: string) => api.post(`/team-chat/channels/${channelId}/leave`, {}),
  setRole: (channelId: string, memberId: string, role: 'owner' | 'member') =>
    api.put(`/team-chat/channels/${channelId}/members/${memberId}`, { role }),
  rename: (channelId: string, name: string) => api.put(`/team-chat/channels/${channelId}`, { name }),
  archive: (channelId: string) => api.post(`/team-chat/channels/${channelId}/archive`, {}),
  reopen: (channelId: string) => api.post(`/team-chat/channels/${channelId}/reopen`, {}),
  join: (channelId: string, reason: string) =>
    api.post(`/team-chat/channels/${channelId}/join`, { reason }),
  adminChannels: () => api.get<{ channels: TeamChatAdminChannel[] }>('/team-chat/admin/channels')
}

// Calling - Call Logs & IVR Flows
export interface CallLog {
  id: string
  organization_id: string
  whatsapp_account: string
  contact_id: string
  whatsapp_call_id: string
  caller_phone: string
  direction: 'incoming' | 'outgoing'
  status: 'ringing' | 'answered' | 'completed' | 'missed' | 'rejected' | 'failed' | 'initiating' | 'accepted' | 'transferring'
  duration: number
  ivr_flow_id?: string
  ivr_path?: Record<string, any>
  agent_id?: string
  started_at?: string
  answered_at?: string
  ended_at?: string
  disconnected_by?: 'client' | 'agent' | 'system'
  error_message?: string
  channel?: 'whatsapp' | 'sip'
  outcome_reason?: string
  duration_known?: boolean
  recording_s3_key?: string
  recording_duration?: number
  contact?: {
    id: string
    phone_number: string
    profile_name: string
  }
  agent?: {
    id: string
    full_name: string
    email: string
  }
  ivr_flow?: IVRFlow
  created_at: string
  updated_at: string
}

// v2 Node-based IVR Flow types
export type IVRNodeType = 'greeting' | 'menu' | 'gather' | 'http_callback' | 'transfer' | 'goto_flow' | 'timing' | 'hangup'

export interface IVRNodePosition {
  x: number
  y: number
}

export interface IVRNode {
  id: string
  type: IVRNodeType
  label: string
  position: IVRNodePosition
  config: Record<string, any>
}

export interface IVREdge {
  from: string
  to: string
  condition: string
}

export interface IVRFlowData {
  version: 2
  nodes: IVRNode[]
  edges: IVREdge[]
  entry_node: string
}

// v2 Node-based Chatbot Flow types. Mirrors IVR's graph shape with a
// chat-specific node-type union. Only types listed in the union are
// implemented today; others land in Phase 3.
export type ChatNodeType =
  | 'start'
  | 'message'
  | 'buttons'
  | 'end'
  | 'prompt'
  | 'api_call'
  | 'condition'
  | 'timing'
  | 'set_variable'
  | 'ai_response'
  | 'transfer'
  | 'webhook'
  | 'goto_flow'
  | 'whatsapp_flow'

export interface ChatNode {
  id: string
  type: ChatNodeType
  label: string
  position: IVRNodePosition
  config: Record<string, any>
}

export interface ChatEdge {
  from: string
  to: string
  condition: string
}

export interface ChatFlowGraph {
  version: 2
  nodes: ChatNode[]
  edges: ChatEdge[]
  entry_node: string
}

export interface IVRFlow {
  id: string
  organization_id: string
  whatsapp_account: string
  name: string
  description: string
  is_active: boolean
  is_call_start: boolean
  is_outgoing_end: boolean
  menu: IVRFlowData
  welcome_audio_url: string
  created_at: string
  updated_at: string
}

export interface CallTransfer {
  id: string
  organization_id: string
  call_log_id: string
  whatsapp_call_id: string
  caller_phone: string
  contact_id: string
  whatsapp_account: string
  status: 'waiting' | 'connecting' | 'connected' | 'completed' | 'abandoned' | 'no_answer'
  team_id?: string
  agent_id?: string
  initiating_agent_id?: string
  transferred_at: string
  connected_at?: string
  completed_at?: string
  hold_duration: number
  talk_duration: number
  ivr_path?: Record<string, any>
  contact?: {
    id: string
    phone_number: string
    profile_name: string
  }
  agent?: {
    id: string
    full_name: string
    email: string
  }
  initiating_agent?: {
    id: string
    full_name: string
    email: string
  }
  team?: {
    id: string
    name: string
  }
  call_log?: CallLog
  created_at: string
  updated_at: string
}

// Outgoing Calls
export interface CallPermission {
  id: string
  contact_id: string
  whatsapp_account: string
  status: 'pending' | 'accepted' | 'declined' | 'expired'
  message_id?: string
  requested_at: string
  responded_at?: string
  expires_at?: string
}

// Softphone
export interface SipExtension {
  id: string
  user_id: string
  user_name: string
  username: string
  has_password: boolean
  enabled: boolean
}

export interface SipServer {
  wss_url: string
  domain: string
}

export interface SipContact {
  user_id: string
  name: string
  extension: string
  unit_id: string | null
  unit: string
  department: string
  online: boolean
}

export type SipExtensionInput = Pick<SipExtension, 'user_id' | 'username' | 'enabled'> & { password: string }

export interface SipConfig {
  configured: boolean
  wss_url: string
  domain: string
  username: string
  password: string
  display_name: string
}

export interface SipCallEvent {
  status: 'ringing' | 'answered' | 'completed' | 'rejected' | 'missed' | 'failed'
  disconnected_by?: 'client' | 'agent' | 'system'
  outcome_reason?: 'cancelled' | 'busy'
  error_message?: string
}

export const softphoneService = {
  config: () => api.get<ApiEnvelope<SipConfig>>('/sip/config'),
  contacts: () => api.get<ApiEnvelope<{ unit_id: string | null; contacts: SipContact[] }>>('/sip/contacts'),
  createCall: (data: { client_call_ref: string; direction: 'incoming' | 'outgoing'; phone: string; provider_call_id?: string; contact_id?: string }) =>
    api.post<ApiEnvelope<{ id: string }>>('/sip/calls', data),
  updateCall: (id: string, data: SipCallEvent) => api.put(`/sip/calls/${id}`, data),
  heartbeat: (id: string) => api.post(`/sip/calls/${id}/heartbeat`, {}),
  getServer: () => api.get<ApiEnvelope<SipServer>>('/sip/server'),
  saveServer: (data: SipServer) => api.put<ApiEnvelope<SipServer & { passwords_erased: number }>>('/sip/server', data),
  listExtensions: () => api.get<ApiEnvelope<{ extensions: SipExtension[] }>>('/sip/extensions'),
  createExtension: (data: SipExtensionInput) => api.post<ApiEnvelope<SipExtension>>('/sip/extensions', data),
  updateExtension: (id: string, data: SipExtensionInput) => api.put<ApiEnvelope<SipExtension>>(`/sip/extensions/${id}`, data),
  deleteExtension: (id: string) => api.delete(`/sip/extensions/${id}`),
}

export const outgoingCallsService = {
  initiate: (data: { contact_id: string; whatsapp_account: string; sdp_offer: string }) =>
    api.post<{ call_log_id: string; sdp_answer: string }>('/calls/outgoing', data),
  hangup: (callLogId: string) =>
    api.post(`/calls/outgoing/${callLogId}/hangup`),
  requestPermission: (data: { contact_id: string; whatsapp_account: string }) =>
    api.post<{ permission_id: string }>('/calls/permission-request', data),
  getPermission: (contactId: string, whatsappAccount: string) =>
    api.get<CallPermission>(`/calls/permission/${contactId}`, { params: { whatsapp_account: whatsappAccount } }),
  getICEServers: () =>
    api.get<{ ice_servers: Array<{ urls: string[]; username?: string; credential?: string }> }>('/calls/ice-servers'),
}

export const callLogsService = {
  list: (params?: { status?: string; account?: string; contact_id?: string; direction?: string; ivr_flow_id?: string; phone?: string; from?: string; to?: string; page?: number; limit?: number }) =>
    api.get<{ call_logs: CallLog[]; total: number }>('/call-logs', { params }),
  get: (id: string) => api.get<CallLog>(`/call-logs/${id}`),
  getRecordingURL: (id: string) =>
    api.get<{ url: string; duration: number }>(`/call-logs/${id}/recording`),
  hold: (id: string) =>
    api.post<{ status: string }>(`/call-logs/${id}/hold`),
  resume: (id: string) =>
    api.post<{ status: string }>(`/call-logs/${id}/resume`),
}

export const callTransfersService = {
  list: (params?: { status?: string; page?: number; limit?: number }) =>
    api.get<{ call_transfers: CallTransfer[]; total: number }>('/call-transfers', { params }),
  get: (id: string) => api.get<CallTransfer>(`/call-transfers/${id}`),
  connect: (id: string, sdpOffer: string) =>
    api.post<{ sdp_answer: string }>(`/call-transfers/${id}/connect`, { sdp_offer: sdpOffer }),
  hangup: (id: string) =>
    api.post(`/call-transfers/${id}/hangup`),
  initiate: (data: { call_log_id: string; team_id: string; agent_id?: string }) =>
    api.post<{ status: string }>('/call-transfers/initiate', data),
}

export const ivrFlowsService = {
  list: (params?: { search?: string; page?: number; limit?: number }) =>
    api.get<{ ivr_flows: IVRFlow[]; total: number }>('/ivr-flows', { params }),
  get: (id: string) => api.get<IVRFlow>(`/ivr-flows/${id}`),
  create: (data: { whatsapp_account: string; name: string; description?: string; is_call_start?: boolean; menu: IVRFlowData; welcome_audio_url?: string }) =>
    api.post<IVRFlow>('/ivr-flows', data),
  update: (id: string, data: { name?: string; description?: string; is_active?: boolean; is_call_start?: boolean; is_outgoing_end?: boolean; menu?: IVRFlowData; welcome_audio_url?: string }) =>
    api.put<IVRFlow>(`/ivr-flows/${id}`, data),
  delete: (id: string) => api.delete(`/ivr-flows/${id}`),
  uploadAudio: (file: File) => {
    const formData = new FormData()
    formData.append('file', file)
    return api.post('/ivr-flows/audio', formData, {
      headers: { 'Content-Type': 'multipart/form-data' }
    })
  },
  getAudioUrl: (filename: string) => `${api.defaults.baseURL}/ivr-flows/audio/${encodeURIComponent(filename)}`
}

// Occurrences (CRM cases)
//
// Every occurrence endpoint replies through fastglue's SendEnvelope, which
// always wraps the payload as { status, data }. Typing the axios generic as
// ApiEnvelope<T> keeps that wrapper visible to the compiler so callers read
// res.data.data.<field> with no `as any` cast and no defensive
// `res.data.data ?? res.data` fallback.
interface ApiEnvelope<T> {
  status: string
  data: T
}

export interface OccurrenceTransfer {
  id: string
  kind: 'forward' | 'return'
  from_team?: string
  to_team?: string
  to_user?: string
  by: string
  reason: string
  created_at: string
}

export interface OccurrenceParticipant {
  user_id: string
  user_name: string
  capabilities: string[]
  /** 'support' (pessoa de apoio) or 'follower' (participante acompanhando) */
  role: 'support' | 'follower'
  department_id?: string
  department_name?: string
  added_by?: string
  added_at: string
  /** false once removed: the row stays as history */
  active: boolean
  removed_by?: string
  removed_at?: string
}

export interface OccurrenceStage {
  id: string
  name: string
  color: string
  position: number
  is_initial: boolean
  is_closing: boolean
  general_state?: string
  team_id?: string
  allowed_from?: string[] | null
}

export interface InternalTicketInput {
  title: string
  description: string
  ticket_type: 'incident' | 'request'
  impact?: string
  urgency?: string
  team_id?: string
  department_id?: string
  category_id?: string
  requester_department_id?: string
  assigned_user_id?: string
  due_date?: string
  affected_item?: string
  observer_user_ids?: string[]
}

export interface Occurrence {
  id: string
  protocol_number: string
  contact_id?: string
  kind?: 'service' | 'internal'
  ticket_type?: 'incident' | 'request'
  impact?: string
  urgency?: string
  requester_department_id?: string
  requester_department_name?: string
  due_date?: string
  affected_item?: string
  opened_by_name?: string
  opened_by_user_id?: string
  contact_name: string
  contact_phone?: string
  title: string
  description: string
  stage_id: string
  stage_name: string
  general_state?: string
  team_id?: string
  reopened_count?: number
  order_ref?: string
  team_name?: string
  updated_at?: string
  can?: Record<string, boolean>
  priority: 'low' | 'normal' | 'high' | 'urgent'
  assigned_user_id?: string
  assigned_user_name?: string
  opened_at: string
  closed_at?: string
  source_transfer_id?: string
  unit_id?: string
  unit_name?: string
  department_id?: string
  department_name?: string
  category_id?: string
  category_name?: string
  what_happened_id?: string
  what_happened_name?: string
  process_id?: string
  process_name?: string
  sale_channel?: string
  invoice_number?: string
  purchase_date?: string
  product_description?: string
  sla_response_deadline?: string
  sla_resolution_deadline?: string
  sla_breached?: boolean
  first_response_at?: string
}

export interface Unit {
  id: string
  name: string
  code?: string
  cnpj?: string
  type?: string
  active: boolean
  // The X2 store this unit stands for; set only by an administrator (units screen).
  xprocess_cod_empresa?: string
}

export interface Department {
  id: string
  name: string
  active: boolean
  // Sales department: its teams are never a protocol destination.
  commercial?: boolean
}

export interface OccurrenceCategory {
  id: string
  name: string
  parent_id?: string
  position: number
  is_active: boolean
}

export interface OccurrenceEvent {
  id: string
  occurrence_id: string
  type: 'opened' | 'note' | 'stage_change' | 'assignment' | 'protocol_sent' | 'closed' | 'reply' | 'process_message_used' | 'forwarded' | 'participant_added' | 'participant_removed' | 'reopened' | 'scope_regularized' | 'customer_notification'
  content: string
  metadata: Record<string, unknown> | null
  created_by_id?: string
  created_by_name?: string
  created_at: string
}

export type OccurrenceDocumentType = 'nf' | 'cupom'

export interface OccurrenceDocumentItem {
  code: string
  description: string
  quantity: string
}

export interface OccurrenceDocumentInput {
  type: OccurrenceDocumentType
  number: string
  purchase_date?: string
  items: OccurrenceDocumentItem[]
  // Set when the form was pre-filled from the attached file and then confirmed by the person.
  source?: 'xml' | 'pdf_text'
  access_key?: string
}

export interface InvoiceExtraction {
  method: 'xml' | 'pdf_text' | 'none'
  number?: string
  series?: string
  issue_date?: string
  access_key?: string
  issuer?: string
  items: OccurrenceDocumentItem[]
  uncertain: string[]
  warnings: string[]
}

export interface OccurrenceDocument extends OccurrenceDocumentInput {
  id: string
  occurrence_id: string
  attachment_name?: string
  attachment_mime?: string
  created_at: string
}

export const occurrenceDocumentsService = {
  list: (occurrenceId: string) =>
    api.get<ApiEnvelope<{ documents: OccurrenceDocument[] }>>(`/occurrences/${occurrenceId}/documents`),
  create: (occurrenceId: string, data: OccurrenceDocumentInput) =>
    api.post<ApiEnvelope<OccurrenceDocument>>(`/occurrences/${occurrenceId}/documents`, data),
  delete: (occurrenceId: string, documentId: string) =>
    api.delete<ApiEnvelope<{ deleted: boolean }>>(`/occurrences/${occurrenceId}/documents/${documentId}`),
  // Reads an invoice file and PROPOSES form values; nothing is saved.
  extract: (occurrenceId: string, file: File) => {
    const form = new FormData()
    form.append('file', file)
    return api.post<ApiEnvelope<InvoiceExtraction>>(`/occurrences/${occurrenceId}/documents/extract`, form, {
      headers: { 'Content-Type': 'multipart/form-data' }
    })
  },
  uploadAttachment: (occurrenceId: string, documentId: string, file: File) => {
    const form = new FormData()
    form.append('file', file)
    return api.post<ApiEnvelope<OccurrenceDocument>>(`/occurrences/${occurrenceId}/documents/${documentId}/attachment`, form, {
      headers: { 'Content-Type': 'multipart/form-data' }
    })
  },
  downloadAttachment: (occurrenceId: string, documentId: string) =>
    api.get<Blob>(`/occurrences/${occurrenceId}/documents/${documentId}/attachment`, { responseType: 'blob' }),
}

export const occurrencesService = {
  list: (params?: Record<string, string>) =>
    api.get<ApiEnvelope<{ occurrences: Occurrence[]; total: number; has_more: boolean }>>('/occurrences', { params }),
  get: (id: string) => api.get<ApiEnvelope<Occurrence>>(`/occurrences/${id}`),
  create: (data: {
    contact_id: string
    title?: string
    description?: string
    priority?: 'low' | 'normal' | 'high' | 'urgent'
    assigned_user_id?: string
    source_transfer_id?: string
    team_id?: string
    order_ref?: string
    unit_id?: string
    department_id?: string
    category_id?: string
    what_happened_id?: string
    process_id?: string
    sale_channel?: string
    invoice_number?: string
    purchase_date?: string
    product_description?: string
    internal_note?: string
    documents?: OccurrenceDocumentInput[]
  }) => api.post<ApiEnvelope<Occurrence & { documents?: OccurrenceDocument[] }>>('/occurrences', data),
  update: (id: string, data: {
    title: string
    description?: string
    priority?: 'low' | 'normal' | 'high' | 'urgent'
    assigned_user_id?: string | null
    category_id?: string | null
    what_happened_id?: string | null
  }) => api.put<ApiEnvelope<Occurrence>>(`/occurrences/${id}`, data),
  changeStage: (id: string, stageId: string) =>
    api.put<ApiEnvelope<Occurrence>>(`/occurrences/${id}/stage`, { stage_id: stageId }),
  history: (id: string, params: { limit?: number; cursor?: string; types?: string; q?: string }) =>
    api.get(`/occurrences/${id}/history`, { params }),
  listEvents: (id: string) =>
    api.get<ApiEnvelope<{ events: OccurrenceEvent[] }>>(`/occurrences/${id}/events`),
  addNote: (id: string, content: string) =>
    api.post<ApiEnvelope<OccurrenceEvent>>(`/occurrences/${id}/events`, { content }),
  // Atomic: 409 when another agent got there first.
  claim: (id: string) => api.post<ApiEnvelope<Occurrence>>(`/occurrences/${id}/claim`, {}),
  reassign: (id: string, assignedUserId: string) =>
    api.post<ApiEnvelope<Occurrence>>(`/occurrences/${id}/reassign`, { assigned_user_id: assignedUserId }),
  listParticipants: (id: string) =>
    api.get<ApiEnvelope<{ participants: OccurrenceParticipant[] }>>(`/occurrences/${id}/participants`),
  addParticipant: (id: string, userId: string, opts: { role?: 'support' | 'follower'; departmentId?: string; capabilities?: string[] } = {}) =>
    api.post<ApiEnvelope<OccurrenceParticipant>>(`/occurrences/${id}/participants`, {
      user_id: userId, capabilities: opts.capabilities ?? ['comment'], role: opts.role ?? 'follower', department_id: opts.departmentId,
    }),
  listTransfers: (id: string) =>
    api.get<ApiEnvelope<{ transfers: OccurrenceTransfer[]; can_forward: boolean; can_return: boolean; return_to?: string }>>(`/occurrences/${id}/transfers`),
  forward: (id: string, body: { team_id: string; assigned_user_id?: string; reason: string }) =>
    api.post<ApiEnvelope<Occurrence>>(`/occurrences/${id}/forward`, body),
  returnCase: (id: string, reason: string) =>
    api.post<ApiEnvelope<Occurrence>>(`/occurrences/${id}/return`, { reason }),
  teamMembers: (teamId: string) =>
    api.get<ApiEnvelope<{ members: { id: string; full_name: string }[] }>>('/occurrences/forward-targets', { params: { team_id: teamId } }),
  supportDepartments: (id: string) =>
    api.get<ApiEnvelope<{ departments: { id: string; name: string }[] }>>(`/occurrences/${id}/support-options`),
  supportUsers: (id: string, departmentId: string) =>
    api.get<ApiEnvelope<{ users: { id: string; full_name: string }[] }>>(`/occurrences/${id}/support-options`, { params: { department_id: departmentId } }),
  removeParticipant: (id: string, userId: string) =>
    api.delete<ApiEnvelope<{ removed: boolean }>>(`/occurrences/${id}/participants/${userId}`),
  forwardTargets: () =>
    api.get<ApiEnvelope<{ targets: { id: string; name: string; unit_id?: string; unit_name?: string }[] }>>('/occurrences/forward-targets'),
  createInternal: (data: InternalTicketInput) => api.post<ApiEnvelope<Occurrence>>('/occurrences/internal', data),
  summary: (params?: Record<string, string>) =>
    api.get<ApiEnvelope<{ counts: Record<string, number>; total: number }>>('/occurrences/summary', { params }),
  // The ONLY way to send a public message from an occurrence: also stamps the first-response SLA.
  reply: (id: string, content: string) =>
    api.post<ApiEnvelope<{ sent: boolean }>>(`/occurrences/${id}/reply`, { content }),
  // `key` is the Idempotency-Key of ONE intention to send: required by the backend; the same key
  // answers the same send again, a new intention uses a new key.
  sendProtocol: (id: string, message: string | undefined, key: string) =>
    // 200 sent | 202 result "uncertain" or "processing" (not confirmed: may have been delivered) | 502 proven failure
    api.post<ApiEnvelope<{ sent: boolean; protocol_number: string; result?: 'sent' | 'uncertain' | 'failed' | 'processing'; confirmed?: boolean; send_id?: string; message_id?: string }>>(
      `/occurrences/${id}/send-protocol`, message ? { message } : undefined, { headers: { 'Idempotency-Key': key } }),
  // What happened to a send, after a timeout, a refresh or a lost answer. Never sends anything.
  // Same question when the answer to the POST never arrived and the send_id is unknown.
  getProtocolSendByKey: (id: string, key: string) =>
    api.get<ApiEnvelope<{ state: 'processing' | 'sent' | 'failed' | 'uncertain'; sent: boolean; confirmed: boolean; send_id: string; message_id: string }>>(
      `/occurrences/${id}/protocol-sends`, { params: { idempotency_key: key } }),
  getProtocolSend: (id: string, sendId: string) =>
    api.get<ApiEnvelope<{ state: 'processing' | 'sent' | 'failed' | 'uncertain'; sent: boolean; confirmed: boolean; send_id: string; message_id: string }>>(
      `/occurrences/${id}/protocol-sends/${sendId}`),
  // The case's open send (processing, or uncertain until a person settles it), whoever started it and on
  // whichever device. 404 send_not_found = none. Never sends anything.
  getOpenProtocolSend: (id: string) =>
    api.get<ApiEnvelope<{ state: 'processing' | 'uncertain'; send_id: string; own?: boolean }>>(
      `/occurrences/${id}/protocol-sends`, { params: { open: true } }),
  // A person settles an uncertain send after checking the conversation. Sends nothing.
  resolveProtocolSend: (id: string, sendId: string, body: { outcome: 'delivered' | 'not_delivered'; conversation_checked: boolean; note: string }) =>
    api.post<ApiEnvelope<{ state: 'sent' | 'failed'; send_id: string }>>(`/occurrences/${id}/protocol-sends/${sendId}/resolve`, body),
  // Permanent hard delete, restricted to super admins server-side.
  delete: (id: string) => api.delete<ApiEnvelope<{ deleted: boolean }>>(`/occurrences/${id}`),
  listForContact: (contactId: string) =>
    api.get<ApiEnvelope<{ occurrences: Occurrence[] }>>(`/contacts/${contactId}/occurrences`),

  listStages: () => api.get<ApiEnvelope<{ stages: OccurrenceStage[] }>>('/occurrence-stages'),
  createStage: (data: Partial<OccurrenceStage>) => api.post<ApiEnvelope<OccurrenceStage>>('/occurrence-stages', data),
  updateStage: (id: string, data: Partial<OccurrenceStage>) =>
    api.put<ApiEnvelope<OccurrenceStage>>(`/occurrence-stages/${id}`, data),
  reorderStages: (ids: string[], expected: string[]) =>
    api.post<ApiEnvelope<{ ids: string[] }>>('/occurrence-stages/reorder', { ids, expected }),
  deleteStage: (id: string) => api.delete<ApiEnvelope<{ deleted: boolean }>>(`/occurrence-stages/${id}`),
}

// Sales opportunities (Central de Vendas funnel) — see
// internal/models/sales_opportunity.go and internal/handlers/sales_opportunities.go.
// Mirrors the Occurrence types/service above: organization_id is tenant-scoping
// only and intentionally left off, same as Occurrence/OccurrenceEvent.
export type SalesOpportunityStage = 'potencial' | 'abrir_orcamento' | 'direcionada'
export type SalesOpportunityStatus = 'aberta' | 'convertida' | 'perdida' | 'cancelada'
export type SalesDirecionamento = 'visita' | 'whatsapp'
export type SalesConversionSource = 'manual' | 'xprocess'
export type SalesLossReason =
  | 'cliente_desistiu' | 'preco' | 'prazo' | 'indisponibilidade'
  | 'comprou_concorrente' | 'sem_retorno' | 'problema_comercial' | 'outro'

export interface SalesOpportunity {
  id: string
  opportunity_number: string
  contact_id: string
  source_transfer_id?: string
  assigned_user_id?: string
  stage: SalesOpportunityStage
  // The CRM stage (source of truth since CRM etapa 3); `stage` is the legacy enum kept in step.
  stage_id: string
  status: SalesOpportunityStatus
  interest?: string
  estimated_value?: number
  estimated_quantity?: number
  next_task_at?: string
  next_task_note?: string
  xprocess_num_pedido?: string
  xprocess_documento?: string
  unit_of_measure?: 'UN' | 'M' | 'M2' | 'KG' | 'PCT' | 'CX'
  // What actually happened. realized_value is overwritten by X2 when the order is reconciled.
  realized_value?: number
  invoice_number?: string
  order_number?: string
  realized_quantity?: number
  direcionamento?: SalesDirecionamento
  conversion_source?: SalesConversionSource
  loss_reason?: SalesLossReason
  loss_notes?: string
  opened_at: string
  stage_changed_at: string
  converted_at?: string
  lost_at?: string
  cancelled_at?: string
  sla_breached: boolean
  sla_breached_at?: string
  /** opened by the AI agent after qualifying the customer */
  created_by_ai?: boolean
  /** the Meta ad that first brought the customer */
  ad_origin?: { headline?: string; source_id?: string; clicks: number }
  /** the customer's next booked meeting (AI agent, organization calendar) */
  meeting?: { start: string; location?: string }
  // Populated only where the handler preloads the association: list
  // preloads both (assigned_user trimmed to id + name), get only contact.
  contact?: { id: string; profile_name?: string; phone_number?: string; cpf_cnpj?: string }
  assigned_user?: { id: string; full_name: string }
}

export interface SalesOpportunityEvent {
  id: string
  sales_opportunity_id: string
  type: 'opened' | 'stage_changed' | 'direcionamento_changed' | 'converted' | 'lost' | 'cancelled' | 'retriggered' | 'xprocess_linked'
  from_stage?: SalesOpportunityStage
  to_stage?: SalesOpportunityStage
  source: 'manual' | 'xprocess' | 'system'
  created_by_id?: string
  created_by?: { id: string; full_name: string }
  created_at: string
}

/** What the caller may see on the sales screen: all (view_all), their teams' sellers (view_team) or their own. */
export type SalesScope = 'all' | 'team' | 'own'

export interface SalesScopeInfo {
  scope: SalesScope
  sellers: { id: string; name: string }[]
  units: { id: string; name: string }[]
}

export interface SalesSummary {
  total: number
  abertas: number
  potencial: number
  sem_direcionamento: number
  sla_breached: number
  convertida: number
  perdida: number
  conversion_rate: number
  valor_prospecto: number
  valor_convertido: number
  valor_perdido: number
  /** Only with pipeline_id: open deals per stage, same scope and filters as the list (sla_overdue with the SLA on). */
  stages?: { stage_id: string; count: number; value: number; sla_overdue?: number }[]
  /** Only with the sales SLA on: open deals past their stage's SLA, computed live. */
  sla_overdue?: number
  /** Only with pipeline_id (C4): realized value of the period's conversions, how many are reconciled, how many not. */
  valor_realizado?: number
  conciliados?: number
  conciliacao_pendente?: number
  /** Only with interval=day|week|month (and from/to): one point per day/week/month, clipped to the period. */
  series?: SalesSeriesPoint[]
}

export interface SalesSeriesPoint {
  start: string
  end: string
  partial: boolean
  opened: number
  converted: number
  converted_value: number
  lost: number
}

export const salesOpportunitiesService = {
  list: (params?: Record<string, string>) =>
    api.get<ApiEnvelope<{ opportunities: SalesOpportunity[]; total: number; has_more: boolean }>>('/sales-opportunities', { params }),
  /** Indicators, scoped like the list; params: assigned_user_id, unit_id, from, to. */
  forwardTargets: () =>
    api.get<ApiEnvelope<{ targets: { id: string; name: string; unit_id?: string; unit_name?: string }[] }>>('/occurrences/forward-targets'),
  summary: (params?: Record<string, string>) =>
    api.get<ApiEnvelope<SalesSummary>>('/sales-opportunities/summary', { params }),
  /** The Lista's PDF report: every deal of the selection and the screen filters (the list's params, no page). */
  report: (params?: Record<string, string>) =>
    api.get<Blob>('/sales-opportunities/report', { params, responseType: 'blob' }),
  scope: () => api.get<ApiEnvelope<SalesScopeInfo>>('/sales-opportunities/scope'),
  create: (data: { contact_id: string; interest?: string; estimated_value?: number; estimated_quantity?: number; unit_of_measure?: string; stage_id?: string }) =>
    // existing: the contact already had an open deal, returned unchanged (no new deal, stage kept).
    api.post<ApiEnvelope<SalesOpportunity & { existing?: boolean }>>('/sales-opportunities', data),
  // Permanent delete, regardless of stage/status — super admin only, the
  // backend 403s anyone else even with sales_opportunities:delete granted.
  delete: (id: string) => api.delete<ApiEnvelope<{ deleted: boolean }>>(`/sales-opportunities/${id}`),
  get: (id: string) => api.get<ApiEnvelope<SalesOpportunity>>(`/sales-opportunities/${id}`),
  changeStage: (id: string, stage: SalesOpportunityStage) =>
    api.put<ApiEnvelope<SalesOpportunity>>(`/sales-opportunities/${id}/stage`, { stage }),
  /** CRM board: move to a stage by id (400 when it is gone or belongs to another pipeline). */
  moveToStage: (id: string, stageId: string) =>
    api.put<ApiEnvelope<SalesOpportunity>>(`/sales-opportunities/${id}/stage`, { stage_id: stageId }),
  changeDirecionamento: (id: string, direcionamento: SalesDirecionamento) =>
    api.put<ApiEnvelope<SalesOpportunity>>(`/sales-opportunities/${id}/direcionamento`, { direcionamento }),
  updateDetails: (id: string, details: { interest?: string; estimated_value?: number; estimated_quantity?: number; unit_of_measure?: string; realized_value?: number; realized_quantity?: number; invoice_number?: string; order_number?: string; next_task_at?: string; next_task_note?: string }) =>
    api.put<ApiEnvelope<SalesOpportunity>>(`/sales-opportunities/${id}/details`, details),
  convert: (id: string, realized?: { realized_value?: number; realized_quantity?: number }) =>
    api.post<ApiEnvelope<SalesOpportunity>>(`/sales-opportunities/${id}/convert`, realized),
  lose: (id: string, lossReason: SalesLossReason, lossNotes?: string) =>
    api.post<ApiEnvelope<SalesOpportunity>>(`/sales-opportunities/${id}/lose`, { loss_reason: lossReason, loss_notes: lossNotes }),
  listEvents: (id: string) =>
    api.get<ApiEnvelope<{ events: SalesOpportunityEvent[] }>>(`/sales-opportunities/${id}/events`),
}

// CRM pipelines and their editable stages (CRM etapa 4 API). Won/lost are not stages: they stay the opportunity status.
export interface CRMStage {
  id: string
  pipeline_id: string
  name: string
  color: string
  position: number
  requires_direcionamento: boolean
  sla_days?: number
  /** The legacy enum value this stage stands for; absent on user-made stages. */
  legacy_key?: SalesOpportunityStage
}

export interface CRMPipeline {
  id: string
  name: string
  is_default: boolean
  stages: CRMStage[]
}

/** Body of create; position is optional (omitted = last). */
export interface CRMStageInput {
  name: string
  color: string
  requires_direcionamento: boolean
  sla_days?: number | null
  position?: number
}

/** Body of update: any subset of these (at least one). */
export type CRMStagePatch = Partial<Pick<CRMStageInput, 'name' | 'color' | 'requires_direcionamento' | 'sla_days'>>

export const crmService = {
  pipelines: () => api.get<ApiEnvelope<{ pipelines: CRMPipeline[] }>>('/crm/pipelines'),
  createStage: (pipelineId: string, data: CRMStageInput) =>
    api.post<ApiEnvelope<CRMStage>>(`/crm/pipelines/${pipelineId}/stages`, data),
  /** Send only what changed (M3): an absent field is kept, sla_days null clears the SLA. */
  updateStage: (id: string, data: CRMStagePatch) => api.put<ApiEnvelope<CRMStage>>(`/crm/stages/${id}`, data),
  /** ids: every live stage of the pipeline, in the new order. */
  reorderStages: (pipelineId: string, ids: string[]) =>
    api.put<ApiEnvelope<{ ids: string[] }>>(`/crm/pipelines/${pipelineId}/stages/order`, { ids }),
  deleteStage: (id: string, moveToStageId?: string) =>
    api.delete<ApiEnvelope<{ deleted: boolean; moved_deals: number }>>(`/crm/stages/${id}`,
      { params: moveToStageId ? { move_to_stage_id: moveToStageId } : undefined }),
}

// X2 (XProcess) pedido/documento link on a sales opportunity — Task 8's
// GET/PUT /sales-opportunities/{id}/xprocess-link.
export interface SalesOpportunityXProcessLink {
  num_pedido: string
  documento: string
  status_xprocess?: string
  valor_vendido?: number
  // Freight of the order, apart from valor_vendido (which never includes it).
  valor_frete?: number
  cod_empresa?: string
  link_source?: 'agent' | 'auto'
  unit_id?: string
  unit_name?: string
  match_reason?: string
  last_checked_at?: string
  resolved_at?: string
  pending_review: boolean
}

export const salesOpportunityXProcessLinkService = {
  get: (opportunityId: string) =>
    api.get<ApiEnvelope<SalesOpportunityXProcessLink>>(`/sales-opportunities/${opportunityId}/xprocess-link`),
  upsert: (opportunityId: string, payload: { num_pedido: string; documento: string }) =>
    api.put<ApiEnvelope<SalesOpportunityXProcessLink>>(`/sales-opportunities/${opportunityId}/xprocess-link`, payload),
}

// Spec item G: X2 pedidos found live for the opportunity's contact, placed
// after the opportunity was opened and not yet linked to anything —
// "esse cliente comprou recentemente" hint. Identification is automatic
// (this call), linking is always a separate manual action.
export interface SalesOpportunityXProcessCandidate {
  num_pedido: string
  cod_empresa: string
  unit_name?: string
  status: string
  valor_vendido: number
  data_venda: string
}

export const salesOpportunityXProcessCandidatesService = {
  list: (opportunityId: string) =>
    api.get<ApiEnvelope<{ candidates: SalesOpportunityXProcessCandidate[] }>>(`/sales-opportunities/${opportunityId}/xprocess-candidates`),
}

// Units / Departments / Occurrence categories — Fase 3 of the Ocorrências
// backend (see docs/superpowers/specs/2026-09-04-helpdesk-unidade-departamento-sla-design.md).
// List-only: this MVP only needs them to populate the "Abrir protocolo" form
// dropdowns, not the CRUD settings screens (still unbuilt on the frontend).
export interface XProcessLoja {
  cod_empresa: string
  razao_social_empresa: string
  cnpj_empresa: string
  unit_id?: string
  unit_name?: string
  // A presentation hint ("this looks like that unit"), never saved by itself.
  suggested_unit_id?: string
  suggested_unit_name?: string
  // What importing the store would do (same rule as the server's import).
  import_status?: 'new' | 'already_imported' | 'conflict'
  import_name?: string // the name the unit would get
  conflict_reason?: 'cnpj_in_use' | 'name_in_use'
  conflict_unit_id?: string
  conflict_unit_name?: string
}

export interface XProcessImportResult {
  cod_empresa: string
  status: 'created' | 'updated' | 'already_exists' | 'conflict' | 'failed'
  reason?: string
  notes?: string[]
  x2_store?: { cod_empresa: string; razao_social_empresa: string; cnpj_empresa: string }
  unit?: Unit
  existing_unit?: { id: string; name: string; cnpj?: string }
}

export interface XProcessImportResponse {
  summary: { selected: number; created: number; updated: number; already_exists: number; conflicts: number; failed: number }
  results: XProcessImportResult[]
}

export const unitsService = {
  list: () => api.get<ApiEnvelope<{ units: Unit[] }>>('/units'),
  create: (data: { name: string; cnpj?: string; type?: string; active: boolean }) =>
    api.post<ApiEnvelope<Unit>>('/units', data),
  update: (id: string, data: { name: string; cnpj?: string; type?: string; active: boolean }) =>
    api.put<ApiEnvelope<Unit>>(`/units/${id}`, data),
  delete: (id: string) => api.delete<ApiEnvelope<{ deleted: boolean }>>(`/units/${id}`),
  // X2 stores next to the units already linked to them (units:write; calls X2).
  listXProcessLojas: () => api.get<ApiEnvelope<{ lojas: XProcessLoja[] }>>('/units/xprocess-lojas'),
  // Link, change or clear (cod_empresa "") the X2 store of a unit. fill_cnpj copies the
  // store CNPJ into an EMPTY unit CNPJ; it never blocks the link.
  setXProcessLoja: (id: string, data: { cod_empresa: string; fill_cnpj?: boolean }) =>
    api.put<ApiEnvelope<{ unit: Unit; cnpj_filled: boolean; cnpj_note: string }>>(`/units/${id}/xprocess-loja`, data),
  // Create the unit of each X2 store (units:write). Idempotent; clashes come back as
  // "conflict" results, never as a second unit.
  importXProcess: (cod_empresa: string[]) =>
    api.post<ApiEnvelope<XProcessImportResponse>>('/units/xprocess-import', { cod_empresa }),
}

export const departmentsService = {
  list: () => api.get<ApiEnvelope<{ departments: Department[] }>>('/departments'),
  create: (data: { name: string; active: boolean; commercial?: boolean }) =>
    api.post<ApiEnvelope<Department>>('/departments', data),
  update: (id: string, data: { name: string; active: boolean; commercial?: boolean }) =>
    api.put<ApiEnvelope<Department>>(`/departments/${id}`, data),
  delete: (id: string) => api.delete<ApiEnvelope<{ deleted: boolean }>>(`/departments/${id}`),
}

// ---- Knowledge base (Fase 8B-2). The screens consume the API of 8B-1 as is, plus the
// read-only /knowledge/scopes (units and departments as Knowledge needs them, so the
// screens do not depend on occurrences:read).
export type KnowledgeSourceType = 'faq' | 'article' | 'process' | 'text' | 'markdown' | 'manual_html'
export type KnowledgeStatus = 'active' | 'archived'
export type KnowledgeArchivedBy = '' | 'user' | 'import'
export type KnowledgeVisibility = 'organization' | 'unit' | 'department'

export interface KnowledgeDocument {
  id: string
  organization_id: string
  // The server omits a null scope from the JSON: these keys may be ABSENT, not only null.
  unit_id?: string | null
  department_id?: string | null
  visibility: KnowledgeVisibility
  source_type: KnowledgeSourceType
  title: string
  origin?: string
  body?: string // only on GET by id
  content_hash?: string
  status: KnowledgeStatus
  archived_by: KnowledgeArchivedBy
  created_at: string
  updated_at: string
}

// PUT is the complete representation: unit_id and department_id are ALWAYS present (UUID or null).
export interface KnowledgeDocumentInput {
  title?: string
  body?: string
  source_type?: Exclude<KnowledgeSourceType, 'manual_html'>
  unit_id: string | null
  department_id: string | null
  status?: KnowledgeStatus
  expected_updated_at?: string
}

export interface KnowledgeListParams {
  page?: number
  limit?: number
  search?: string
  source_type?: string
  status?: string
  unit_id?: string
  department_id?: string
  /** 'updated' = most recently updated first; default is by title. */
  sort?: 'updated'
}

export interface KnowledgeChunk {
  id: string
  chunk_index: number
  heading: string
  content: string
  char_count: number
  index_version: number
}

export interface KnowledgeCitation {
  title: string
  heading?: string
  source_type: KnowledgeSourceType
  origin?: string
  anchor?: string
}

export interface KnowledgeHit {
  document_id: string
  chunk_id: string
  title: string
  heading?: string
  content: string
  score: number
  citation: KnowledgeCitation
}

export interface KnowledgeScopeItem {
  id: string
  name: string
  active: boolean
}

export interface KnowledgeScopes {
  can_choose_context: boolean
  units: KnowledgeScopeItem[]
  departments: KnowledgeScopeItem[]
  own: { unit_id: string | null; department_id: string | null }
}

export interface KnowledgeIndexStatus {
  documents: number
  chunks: number
  stale_chunks: number
  index_version: number
}

export interface KnowledgeReindexResult {
  documents: number
  chunks: number
  skipped: number
  stale_remaining: number
}

export interface KnowledgeSearchParams {
  q: string
  limit?: number
  unit_id?: string
  department_id?: string
}

// Empty filters are not sent (an empty unit_id would be a malformed parameter).
function knowledgeParams<T extends object>(params: T): Record<string, unknown> {
  return Object.fromEntries(Object.entries(params).filter(([, v]) => v !== undefined && v !== null && v !== ''))
}

export const knowledgeService = {
  list: (params: KnowledgeListParams = {}) =>
    api.get<ApiEnvelope<{ documents: KnowledgeDocument[]; total: number; page: number; limit: number }>>(
      '/knowledge/documents', { params: knowledgeParams(params) }),
  get: (id: string) => api.get<ApiEnvelope<KnowledgeDocument>>(`/knowledge/documents/${id}`),
  create: (data: KnowledgeDocumentInput) => api.post<ApiEnvelope<KnowledgeDocument>>('/knowledge/documents', data),
  update: (id: string, data: KnowledgeDocumentInput) =>
    api.put<ApiEnvelope<KnowledgeDocument>>(`/knowledge/documents/${id}`, data),
  remove: (id: string) => api.delete<ApiEnvelope<{ message: string }>>(`/knowledge/documents/${id}`),
  chunks: (id: string) =>
    api.get<ApiEnvelope<{ chunks: KnowledgeChunk[]; total: number }>>(`/knowledge/documents/${id}/chunks`),
  reindexDocument: (id: string) =>
    api.post<ApiEnvelope<{ chunks: number; index_version: number }>>(`/knowledge/documents/${id}/reindex`),
  reindex: (onlyStale: boolean) =>
    api.post<ApiEnvelope<KnowledgeReindexResult>>('/knowledge/reindex', null, { params: { only_stale: onlyStale } }),
  status: () => api.get<ApiEnvelope<KnowledgeIndexStatus>>('/knowledge/status'),
  scopes: () => api.get<ApiEnvelope<KnowledgeScopes>>('/knowledge/scopes'),
  // Strict mode only: the administrative search tool. The relaxed strategy of the chatbot is not exposed.
  search: (params: KnowledgeSearchParams) =>
    api.get<ApiEnvelope<{ results: KnowledgeHit[] }>>('/knowledge/search', { params: knowledgeParams(params) }),
}

export const occurrenceCategoriesService = {
  list: () => api.get<ApiEnvelope<{ categories: OccurrenceCategory[] }>>('/occurrence-categories'),
  create: (data: { name: string; parent_id?: string | null; position: number; is_active?: boolean }) =>
    api.post<ApiEnvelope<OccurrenceCategory>>('/occurrence-categories', data),
  update: (id: string, data: { name: string; parent_id?: string | null; position: number; is_active?: boolean }) =>
    api.put<ApiEnvelope<OccurrenceCategory>>(`/occurrence-categories/${id}`, data),
  delete: (id: string) => api.delete<ApiEnvelope<{ deleted: boolean }>>(`/occurrence-categories/${id}`),
}

export interface OccurrenceWhatHappened {
  id: string
  name: string
  position: number
  is_active: boolean
  category_id?: string
  category?: OccurrenceCategory
}

export const occurrenceWhatHappenedService = {
  list: () => api.get<ApiEnvelope<{ reasons: OccurrenceWhatHappened[] }>>('/occurrence-what-happened'),
  create: (data: { name: string; position: number; is_active?: boolean; category_id?: string }) =>
    api.post<ApiEnvelope<OccurrenceWhatHappened>>('/occurrence-what-happened', data),
  update: (id: string, data: { name: string; position: number; is_active?: boolean; category_id?: string }) =>
    api.put<ApiEnvelope<OccurrenceWhatHappened>>(`/occurrence-what-happened/${id}`, data),
  delete: (id: string) => api.delete<ApiEnvelope<{ deleted: boolean }>>(`/occurrence-what-happened/${id}`),
}

export interface OccurrenceProcess {
  id: string
  name: string
  description: string
  category_id?: string
  category?: OccurrenceCategory
  what_happened_id?: string
  what_happened?: OccurrenceWhatHappened
  guidance: string
  restrictions: string
  evidence_checklist: string[]
  required_fields: string[]
  response_minutes?: number
  resolution_minutes?: number
  department_id?: string
  is_active: boolean
  position: number
}

export type OccurrenceMessageStage = 'registration' | 'documents' | 'follow_up' | 'forwarding' | 'closing'

export interface OccurrenceProcessMessage {
  id: string
  process_id: string
  stage: OccurrenceMessageStage
  content: string
  is_active: boolean
}

export const occurrenceProcessesService = {
  list: () => api.get<ApiEnvelope<{ processes: OccurrenceProcess[] }>>('/occurrence-processes'),
  resolve: (whatHappenedId: string) =>
    api.get<ApiEnvelope<{ process: OccurrenceProcess | null }>>('/occurrence-processes/resolve', {
      params: { what_happened_id: whatHappenedId },
    }),
  create: (data: Partial<OccurrenceProcess>) => api.post<ApiEnvelope<OccurrenceProcess>>('/occurrence-processes', data),
  update: (id: string, data: Partial<OccurrenceProcess>) =>
    api.put<ApiEnvelope<OccurrenceProcess>>(`/occurrence-processes/${id}`, data),
  delete: (id: string) => api.delete<ApiEnvelope<{ deleted: boolean }>>(`/occurrence-processes/${id}`),
  listMessages: (processId: string) =>
    api.get<ApiEnvelope<{ messages: OccurrenceProcessMessage[] }>>(`/occurrence-processes/${processId}/messages`),
  upsertMessage: (processId: string, stage: OccurrenceMessageStage, data: { content: string; is_active?: boolean }) =>
    api.put<ApiEnvelope<OccurrenceProcessMessage>>(`/occurrence-processes/${processId}/messages/${stage}`, data),
  previewMessage: (processId: string, stage: OccurrenceMessageStage, occurrenceId: string) =>
    api.get<ApiEnvelope<{ content: string; has_template: boolean; is_fallback: boolean }>>(
      `/occurrence-processes/${processId}/messages/${stage}/preview`,
      { params: { occurrence_id: occurrenceId } },
    ),
  logMessageUse: (occurrenceId: string, stage: OccurrenceMessageStage, processName?: string) =>
    api.post<ApiEnvelope<{ logged: boolean }>>(`/occurrences/${occurrenceId}/process-messages/use`, {
      stage, process_name: processName,
    }),
}

export interface OccurrenceSLAPolicy {
  priority: 'low' | 'normal' | 'high' | 'urgent'
  response_minutes: number
  resolution_minutes: number
}

export const occurrenceSLAPoliciesService = {
  list: () => api.get<ApiEnvelope<{ policies: OccurrenceSLAPolicy[] }>>('/occurrence-sla-policies'),
  upsert: (priority: string, data: { response_minutes: number; resolution_minutes: number }) =>
    api.put<ApiEnvelope<OccurrenceSLAPolicy>>(`/occurrence-sla-policies/${priority}`, data),
}

export default api

// ---- WhatsApp consumption (whatsapp_usage:read|write). Amounts are estimates by the internal
// price table; they come back per currency and are never added across currencies.
export interface WhatsAppRate {
  id: string
  country: string
  category: string
  price: number
  currency: string
  valid_from: string
  valid_to?: string | null
  notes?: string
  in_use: boolean
}

export interface WhatsAppRateInput {
  country: string
  category: string
  price: number
  currency: string
  valid_from: string
  valid_to?: string
  notes?: string
}

export interface UsageCurrencyAmount { currency: string; estimated_cost: number; messages: number }

export interface WhatsAppUsageCounts {
  total: number; billed: number; not_billable: number; awaiting_pricing: number; no_rate: number
  unconfirmed: number; failed: number; send_failed: number; pending: number; unclassified: number
  unlinked: number; unlinked_attention: number
}

export interface WhatsAppUsageGroup {
  key: string
  label?: string
  messages: number
  billed: number
  costs: UsageCurrencyAmount[]
}

/** Whether anything is being recorded: the server switch (usage.record_enabled) AND the panel switch. */
export interface WhatsAppUsageRecording {
  enabled: boolean
  server_enabled: boolean
  panel_enabled: boolean
  changed_at: string | null
  since: string | null
}

export interface WhatsAppUsageSummary {
  period: { from: string; to: string; timezone: string }
  recording: WhatsAppUsageRecording
  counts: WhatsAppUsageCounts
  costs: UsageCurrencyAmount[]
  provisional_cost: UsageCurrencyAmount[]
  unlinked_attention_hours: number
  groups?: WhatsAppUsageGroup[]
}

export interface WhatsAppUsageRow {
  id: string
  whatsapp_account: string
  direction: 'incoming' | 'outgoing'
  message_type?: string
  recipient_country?: string
  actor_type: string
  origin_detail?: string
  origin_inferred: boolean
  billing_category?: string
  billable: boolean | null
  billing_state: string
  link_state: 'linked' | 'unlinked'
  estimated_cost: number | null
  estimated_currency?: string
  sent_at: string
  unit_name?: string
  agent_name?: string
}

export interface WhatsAppUsageFilters {
  from?: string
  to?: string
  account?: string
  unit_id?: string
  agent_id?: string
  category?: string
  direction?: string
  billing_state?: string
  link_state?: string
  group_by?: string
  page?: number
  limit?: number
}

export const whatsappUsageService = {
  summary: (params?: WhatsAppUsageFilters) =>
    api.get<ApiEnvelope<WhatsAppUsageSummary>>('/whatsapp-usage/summary', { params }),
  messages: (params?: WhatsAppUsageFilters) =>
    api.get<ApiEnvelope<{ messages: WhatsAppUsageRow[]; total: number; page: number; limit: number }>>('/whatsapp-usage/messages', { params }),
  reprice: () => api.post<ApiEnvelope<{ processed: number; changed: number }>>('/whatsapp-usage/reprice', {}),
  // The panel switch of the measurement (whatsapp_usage:write). It cannot override usage.record_enabled = false.
  setRecording: (enabled: boolean) => api.put<ApiEnvelope<WhatsAppUsageRecording>>('/whatsapp-usage/recording', { enabled }),
}

export const whatsappRatesService = {
  list: () => api.get<ApiEnvelope<{ rates: WhatsAppRate[] }>>('/whatsapp-rates'),
  create: (data: WhatsAppRateInput) => api.post<ApiEnvelope<WhatsAppRate>>('/whatsapp-rates', data),
  update: (id: string, data: WhatsAppRateInput) => api.put<ApiEnvelope<WhatsAppRate>>(`/whatsapp-rates/${id}`, data),
  delete: (id: string) => api.delete<ApiEnvelope<{ deleted: boolean }>>(`/whatsapp-rates/${id}`),
}

// --- Customer communication of a case (WhatsApp template sent by the case's account) ---

export interface OccurrenceNotificationAttempt {
  number: number
  whatsapp_account: string
  template_name: string
  started_at: string
  finished_at?: string
  outcome: string
  provider_message_id?: string
  error?: string
}

export interface OccurrenceNotification {
  id: string
  status: 'prepared' | 'pending' | 'processing' | 'accepted' | 'delivered' | 'read' | 'failed' | 'uncertain' | 'cancelled' | 'skipped'
  reason?: string
  whatsapp_account: string
  template_name: string
  template_language: string
  template_category?: string
  attempts: number
  max_attempts: number
  provider_message_id?: string
  last_error?: string
  accepted_at?: string
  delivered_at?: string
  read_at?: string
  next_attempt_at?: string
  attempt_history: OccurrenceNotificationAttempt[]
  can_retry: boolean
  can_cancel: boolean
}

export interface OccurrenceAutomation {
  id: string
  unit_id?: string
  unit_name?: string
  team_id?: string
  team_name?: string
  event: string
  whatsapp_account: string
  template_name: string
  template_language: string
  fallback_template_name: string
  is_active: boolean
  max_attempts: number
  retry_backoff_secs: number
  on_failure: 'manual_retry' | 'cancel'
  last_run_at?: string
  last_status?: string
  recent_failures: number
}

export const occurrenceNotificationsService = {
  list: (occurrenceId: string) =>
    api.get<ApiEnvelope<{ notifications: OccurrenceNotification[] }>>(`/occurrences/${occurrenceId}/notifications`),
  resolve: (occurrenceId: string, notificationId: string, action: 'retry' | 'cancel', confirmDuplicateRisk = false) =>
    api.post(`/occurrences/${occurrenceId}/notifications/${notificationId}/resolve`, {
      action,
      confirm_duplicate_risk: confirmDuplicateRisk,
    }),
}

export const occurrenceAutomationsService = {
  list: () => api.get<ApiEnvelope<{ configs: OccurrenceAutomation[]; sending_enabled: boolean }>>('/occurrence-channel-config'),
  save: (data: {
    unit_id?: string
    team_id?: string
    whatsapp_account: string
    template_name?: string
    template_language?: string
    fallback_template_name?: string
    is_active?: boolean
    max_attempts?: number
    retry_backoff_secs?: number
    on_failure?: 'manual_retry' | 'cancel'
  }) => api.put<ApiEnvelope<OccurrenceAutomation>>('/occurrence-channel-config', data),
  remove: (id: string) => api.delete(`/occurrence-channel-config/${id}`),
}

export const contactFinderService = {
  // Locates a contact of the organization by phone or name; returns only id, number and name.
  find: (q: string) =>
    api.get<ApiEnvelope<{ contacts: { id: string; phone_number: string; profile_name: string; can_open_conversation: boolean }[] }>>('/contacts/find', { params: { q } }),
}

// --- The case's internal discussion and its WhatsApp channel ---

export interface OccurrenceChatState {
  channel_id: string
  unread: number
  can_post: boolean
  messages: number
}

export interface CaseWhatsAppMessage {
  id: string
  direction: 'incoming' | 'outgoing'
  type: string
  content: string
  status: string
  error?: string
  template_name?: string
  sent_by?: string
  created_at: string
}

export interface CaseWhatsApp {
  configured: boolean
  restricted: boolean
  account?: string
  messages?: CaseWhatsAppMessage[]
  window_open?: boolean
  can_reply?: boolean
  templates?: { name: string; language: string; body: string; params: string[] }[]
}

export const occurrenceChatService = {
  // Internal only: messages between colleagues. Creates the channel on first use.
  open: (occurrenceId: string) => api.get<ApiEnvelope<OccurrenceChatState>>(`/occurrences/${occurrenceId}/chat`),
}

export const caseWhatsAppService = {
  // To the CUSTOMER, from the case's channel account. Not the internal chat.
  get: (occurrenceId: string) => api.get<ApiEnvelope<CaseWhatsApp>>(`/occurrences/${occurrenceId}/whatsapp`),
  sendText: (occurrenceId: string, content: string) =>
    api.post(`/occurrences/${occurrenceId}/whatsapp`, { content }),
  sendTemplate: (occurrenceId: string, template: string, language: string, params: string[]) =>
    api.post(`/occurrences/${occurrenceId}/whatsapp`, { template, language, params }),
}

// General documents of a case (Word, Excel, PDF, images, NF-e XML), apart from invoice/coupon records.
export interface OccurrenceFileItem {
  id: string
  name: string
  mime: string
  kind: 'image' | 'file'
  size_bytes: number
  restricted: boolean
  uploaded_by_id: string
  uploaded_by_name: string
  created_at: string
  can_download: boolean
  can_delete: boolean
  can_preview: boolean
  scan_status?: FileScanStatus
}

export const occurrenceFilesService = {
  list: (occurrenceId: string) => api.get(`/occurrences/${occurrenceId}/files`),
  upload: (occurrenceId: string, file: File, restricted: boolean) => {
    const form = new FormData()
    form.append('file', file)
    form.append('restricted', restricted ? 'true' : 'false')
    return api.post(`/occurrences/${occurrenceId}/files`, form, { headers: { 'Content-Type': 'multipart/form-data' } })
  },
  fromNextcloud: (occurrenceId: string, path: string, restricted: boolean) =>
    api.post(`/occurrences/${occurrenceId}/files/nextcloud`, { path, restricted }),
  remove: (occurrenceId: string, fileId: string) => api.delete(`/occurrences/${occurrenceId}/files/${fileId}`),
  url: (occurrenceId: string, fileId: string, inline = false) => {
    const base = (((window as unknown as { __BASE_PATH__?: string }).__BASE_PATH__) ?? '').replace(/\/$/, '')
    return `${base}/api/occurrences/${occurrenceId}/files/${fileId}/download${inline ? '?inline=1' : ''}`
  }
}

export const occurrenceExportService = {
  options: (occurrenceId: string) => api.get(`/occurrences/${occurrenceId}/export/options`),
  // The file comes back as the response body; the caller saves it.
  run: (occurrenceId: string, sections: string[], format: 'pdf' | 'csv' | 'zip') =>
    api.post<Blob>(`/occurrences/${occurrenceId}/export`, { sections, format }, { responseType: 'blob' }),
}

export interface AntimalwareStatus {
  configured: boolean
  reachable: boolean
  engine: string
  signatures_at?: string
  signatures_age_hours?: number
  signatures_stale?: boolean
  performance?: { scans_24h: number; avg_scan_ms: number }
  backlog?: { pending: number; errors: number; old_unverified: number; old_unverified_bytes: number; pending_bytes: number }
  counts: { source: string; status: FileScanStatus; n: number }[]
  flagged: { id: string; source: string; status: FileScanStatus; signature?: string; last_error?: string; attempts: number; scanned_at?: string; updated_at: string; size_bytes: number }[]
}

export const mediaScanService = {
  /** Scan state of WhatsApp media by message id (only those the caller may see are answered). */
  status: (ids: string[]) => api.get('/media-status', { params: { ids: ids.join(',') } })
}

export const antimalwareService = {
  status: () => api.get('/integrations/antimalware'),
  retry: () => api.post('/integrations/antimalware/retry')
}

export interface RetentionPolicyView {
  category: string
  enabled: boolean
  keep_months: number
  updated_at?: string
  updated_by?: string
}
export interface RetentionSample { id: string; name: string; bytes: number; bucket: string; reason: string; related?: string; reference_at?: string }
export interface RetentionCategoryReport {
  category: string
  applied: boolean
  reason?: string
  months: number
  assumed: boolean
  buckets: Record<string, { count: number; bytes: number }>
  bytes_partial: boolean
  samples: RetentionSample[]
  protected_samples: RetentionSample[]
}
export interface RetentionHold {
  id: string
  scope_type: 'occurrence' | 'contact'
  scope_label: string
  reason: string
  created_by: string
  created_at: string
  active: boolean
}

export const retentionService = {
  get: () => api.get('/retention'),
  putPolicy: (category: string, body: { keep_months: number; enabled: boolean }) => api.put(`/retention/policies/${category}`, body),
  simulate: (body: { categories?: string[]; months?: Record<string, number> }) => api.post('/retention/simulate', body),
  holds: (status: 'active' | 'revoked' | 'all' = 'active') => api.get('/retention/holds', { params: { status } }),
  createHold: (body: { scope_type: string; protocol_number?: string; scope_id?: string; reason: string }) => api.post('/retention/holds', body),
  revokeHold: (id: string, reason: string) => api.post(`/retention/holds/${id}/revoke`, { reason }),
  history: () => api.get('/retention/history')
}
