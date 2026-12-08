import {
  LayoutDashboard,
  MessageSquare,
  Bot,
  FileText,
  Megaphone,
  Settings,
  Users,
  Workflow,
  Sparkles,
  Key,
  UserX,
  BarChart3,
  ShieldCheck,
  LineChart,
  PhoneCall,
  PhoneForwarded,
  ScrollText,
  ClipboardList,
  TrendingUp,
  Receipt,
  BookOpen,
  StickyNote,
  Phone,
  MessagesSquare,
  SquareKanban
} from 'lucide-vue-next'
import type { Component } from 'vue'

export interface NavItem {
  name: string
  path: string
  icon: Component
  /** Tailwind text-colour classes for the icon; children inherit the parent's. */
  color?: string
  permission?: string
  /** Action to check `permission` against — defaults to 'read'. Use
   * 'view_all' for org-wide aggregate views that every holder of the base
   * `read` permission should NOT see (spec §7 for sales_opportunities). */
  permissionAction?: string
  childPermissions?: string[]
  children?: NavItem[]
  /** Grouped submenu (labelled clusters), used instead of `children` when a
   *  flat list would get too long to scan (e.g. Settings). */
  groups?: NavChildGroup[]
}

export interface NavChildGroup {
  label: string
  items: NavItem[]
}

export interface NavSection {
  label: string
  items: NavItem[]
}

export const navigationSections: NavSection[] = [
  {
    label: 'nav.sectionMain',
    items: [
      {
        name: 'nav.dashboard',
        path: '/',
        icon: LayoutDashboard,
        color: 'text-sky-400 light:text-sky-600',
        permission: 'analytics'
      },
      {
        name: 'nav.chat',
        path: '/chat',
        icon: MessageSquare,
        color: 'text-emerald-400 light:text-emerald-600',
        permission: 'chat',
        children: [
          { name: 'nav.conversations', path: '/chat', icon: MessageSquare, permission: 'chat' },
          { name: 'nav.notes', path: '/chat/notes', icon: StickyNote, permission: 'chat' },
          { name: 'nav.phone', path: '/chat/phone', icon: Phone, permission: 'chat' }
        ]
      },
      {
        name: 'nav.teamChat',
        path: '/team-chat',
        icon: MessagesSquare,
        color: 'text-lime-400 light:text-lime-600',
        permission: 'team_chat'
      },
      {
        name: 'nav.crm',
        path: '/crm/occurrences',
        icon: ClipboardList,
        color: 'text-indigo-400 light:text-indigo-600',
        permission: 'occurrences'
      },
      {
        name: 'nav.salesOperation',
        path: '/sales/operation',
        icon: TrendingUp,
        color: 'text-teal-400 light:text-teal-600',
        // One screen for every profile (replaced the separate sales
        // dashboard): the backend scopes it to own / team / all.
        permission: 'sales_opportunities',
        children: [
          { name: 'nav.salesCentral', path: '/sales/operation', icon: TrendingUp, permission: 'sales_opportunities' },
          { name: 'nav.crmPanel', path: '/crm/painel', icon: LayoutDashboard, permission: 'sales_opportunities' },
          { name: 'nav.deals', path: '/crm/deals', icon: SquareKanban, permission: 'sales_opportunities' }
        ]
      },
      {
        name: 'nav.knowledge',
        path: '/knowledge',
        icon: BookOpen,
        color: 'text-amber-400 light:text-amber-600',
        permission: 'knowledge'
      },
    ]
  },
  {
    label: 'nav.sectionMessaging',
    items: [
      {
        name: 'nav.chatbot',
        path: '/chatbot',
        icon: Bot,
        color: 'text-violet-400 light:text-violet-600',
        permission: 'settings.chatbot',
        childPermissions: ['settings.chatbot', 'chatbot.keywords', 'flows.chatbot', 'chatbot.ai', 'transfers'],
        children: [
          { name: 'nav.overview', path: '/chatbot', icon: Bot, permission: 'settings.chatbot' },
          { name: 'nav.keywords', path: '/chatbot/keywords', icon: Key, permission: 'chatbot.keywords' },
          { name: 'nav.flows', path: '/chatbot/flows', icon: Workflow, permission: 'flows.chatbot' },
          { name: 'nav.aiContexts', path: '/chatbot/ai', icon: Sparkles, permission: 'chatbot.ai' },
          { name: 'nav.aiAgents', path: '/chatbot/agents', icon: Bot, permission: 'chatbot.ai' },
          { name: 'nav.transfers', path: '/chatbot/transfers', icon: UserX, permission: 'transfers' }
        ]
      },
      {
        name: 'nav.campaigns',
        path: '/campaigns',
        icon: Megaphone,
        color: 'text-teal-400 light:text-teal-600',
        permission: 'campaigns'
      },
      {
        name: 'nav.templates',
        path: '/templates',
        icon: FileText,
        color: 'text-blue-400 light:text-blue-600',
        permission: 'templates'
      },
      {
        name: 'nav.flows',
        path: '/flows',
        icon: Workflow,
        color: 'text-cyan-400 light:text-cyan-600',
        permission: 'flows.whatsapp'
      },
    ]
  },
  {
    label: 'nav.sectionCalling',
    items: [
      { name: 'nav.callLogs', path: '/calling/logs', icon: PhoneCall, color: 'text-teal-400 light:text-teal-600', permission: 'call_logs' },
      { name: 'nav.ivrFlows', path: '/calling/ivr-flows', icon: Workflow, color: 'text-cyan-400 light:text-cyan-600', permission: 'ivr_flows' },
      { name: 'nav.callTransfers', path: '/calling/transfers', icon: PhoneForwarded, color: 'text-sky-400 light:text-sky-600', permission: 'call_transfers' },
    ]
  },
  {
    label: 'nav.sectionAnalytics',
    items: [
      {
        name: 'nav.agentAnalytics',
        path: '/analytics/agents',
        icon: BarChart3,
        color: 'text-blue-400 light:text-blue-600',
        permission: 'analytics.agents'
      },
      {
        name: 'nav.metaInsights',
        path: '/analytics/meta-insights',
        icon: LineChart,
        color: 'text-violet-400 light:text-violet-600',
        permission: 'analytics'
      },
      {
        name: 'nav.whatsappUsage',
        path: '/analytics/whatsapp-usage',
        icon: Receipt,
        color: 'text-emerald-400 light:text-emerald-600',
        permission: 'whatsapp_usage'
      },
    ]
  },
  {
    label: '',
    items: [
      {
        name: 'nav.settings',
        path: '/settings',
        icon: Settings,
        permission: 'settings.general',
        childPermissions: ['settings.general', 'settings.chatbot', 'accounts', 'contacts', 'canned_responses', 'tags', 'teams', 'users', 'roles', 'api_keys', 'webhooks', 'custom_actions', 'occurrences.stages', 'occurrences.categories', 'occurrences.what_happened', 'occurrences.processes', 'occurrences.sla_policies', 'units', 'departments', 'settings.sso', 'audit_logs'],
        groups: [
          {
            label: 'nav.groupOrganization',
            items: [
              { name: 'nav.general', path: '/settings', icon: Settings, permission: 'settings.general' },
              { name: 'nav.auditLogs', path: '/settings/audit-logs', icon: ScrollText, permission: 'audit_logs' }
            ]
          },
          {
            label: 'nav.groupChannels',
            items: [
              { name: 'nav.accounts', path: '/settings/accounts', icon: Users, permission: 'accounts' }
            ]
          },
          {
            label: 'nav.groupService',
            items: [
              { name: 'nav.groupService', path: '/settings/service', icon: Bot, childPermissions: ['settings.chatbot', 'canned_responses', 'tags', 'contacts'] }
            ]
          },
          {
            label: 'nav.groupOccurrences',
            items: [
              { name: 'nav.groupOccurrences', path: '/settings/occurrences', icon: ClipboardList, childPermissions: ['occurrences.stages', 'occurrences.categories', 'occurrences.what_happened', 'occurrences.processes', 'occurrences.sla_policies'] }
            ]
          },
          {
            label: 'nav.groupAccess',
            items: [
              { name: 'nav.groupAccess', path: '/settings/access', icon: Users, childPermissions: ['teams', 'users', 'roles', 'units', 'departments'] },
              { name: 'nav.sso', path: '/settings/sso', icon: ShieldCheck, permission: 'settings.sso' }
            ]
          },
          {
            label: 'nav.groupIntegrations',
            items: [
              { name: 'nav.groupIntegrations', path: '/settings/integrations', icon: Key, childPermissions: ['settings.chatbot', 'api_keys', 'webhooks', 'custom_actions'] }
            ]
          }
        ]
      }
    ]
  }
]

// Flat list for backward compatibility (used by AppLayout computed)
export const navigationItems: NavItem[] = navigationSections.flatMap(s => s.items)
