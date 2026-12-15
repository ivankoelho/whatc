<script setup lang="ts">
import { formatTime as formatDtTime, formatDate as formatDtDate } from '@/lib/utils'
import { ref, watch, onMounted, onUnmounted, nextTick, computed, defineAsyncComponent } from 'vue'
import { useElementSize } from '@vueuse/core'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useMediaScan } from '@/composables/useMediaScan'
import { useContactsStore, type Contact, type Message } from '@/stores/contacts'
import { useAuthStore } from '@/stores/auth'
import { canChangeConversationStatus, statusChangeErrorKey } from '@/utils/conversationStatus'
import { useUsersStore } from '@/stores/users'
import { useTransfersStore } from '@/stores/transfers'
import { useTeamsStore } from '@/stores/teams'
import { wsService } from '@/services/websocket'
import { contactsService, chatbotService, messagesService, customActionsService, accountsService, cannedResponsesService, getRequestHeaders, type CustomAction, type ActionResult, type CannedResponse, type ConversationNote } from '@/services/api'
import { useTagsStore } from '@/stores/tags'
import { TagBadge } from '@/components/ui/tag-badge'
import { getTagColorClass } from '@/lib/constants'
import { getErrorMessage, isConflictError } from '@/lib/api-utils'
import { compressImage } from '@/lib/imageCompression'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { Checkbox } from '@/components/ui/checkbox'
import OpenProtocolForm from '@/components/crm/OpenProtocolForm.vue'
import { useOccurrencesStore } from '@/stores/occurrences'
import { Avatar, AvatarFallback, AvatarImage } from '@/components/ui/avatar'
import { Badge } from '@/components/ui/badge'
import { ScrollArea } from '@/components/ui/scroll-area'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Spinner } from '@/components/ui/spinner'
import { Separator } from '@/components/ui/separator'
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover'
// Lazy-load emoji picker to reduce initial bundle size
const EmojiPicker = defineAsyncComponent(() => {
  return import('vue3-emoji-picker').then(module => {
    // Import CSS when component loads
    import('vue3-emoji-picker/css')
    return module.default
  })
})
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { toast } from 'vue-sonner'
import {
  Search,
  Send,
  Paperclip,
  FileText,
  FilePlus2,
  Smile,
  MoreVertical,
  Phone,
  PhoneCall,
  PhoneOutgoing,
  Check,
  CheckCheck,
  Clock,
  AlertCircle,
  User,
  UserPlus,
  UserMinus,
  UserX,
  Users,
  Bot,
  Reply,
  X,
  SmilePlus,
  MapPin,
  Pin,
  ExternalLink,
  Loader2,
  ShieldAlert,
  Zap,
  Ticket,
  ArrowLeft,
  BarChart,
  Link,
  Mail,
  Globe,
  Code,
  RotateCw,
  RotateCcw,
  CheckCircle2,
  Filter,
  StickyNote
} from 'lucide-vue-next'
import { getInitials, getAvatarGradient } from '@/lib/utils'
import { useColorMode } from '@/composables/useColorMode'
import { useInfiniteScroll } from '@/composables/useInfiniteScroll'
import { useIsMobile } from '@/composables/useIsMobile'
import CannedResponsePicker from '@/components/chat/CannedResponsePicker.vue'
import ConversationStatusFilter from '@/components/chat/ConversationStatusFilter.vue'
import ConversationListItem from '@/components/chat/ConversationListItem.vue'
import PreviewButtonGroup from '@/components/chatbot/flow-preview/PreviewButtonGroup.vue'
import TemplatePicker from '@/components/chat/TemplatePicker.vue'
import MediaViewerDialog from '@/components/chat/MediaViewerDialog.vue'
import ContactInfoPanel from '@/components/chat/ContactInfoPanel.vue'
import NoteBubble from '@/components/chat/NoteBubble.vue'
import NotesListPopover from '@/components/chat/NotesListPopover.vue'
import { buildTimeline, type TimelineItem } from '@/lib/chat-timeline'
import CallButton from '@/components/calling/CallButton.vue'
import { useSoftphoneStore } from '@/stores/softphone'
import { useNotesStore } from '@/stores/notes'
import { useHeaderMedia } from '@/composables/useHeaderMedia'
import { useTypingNotifier } from '@/composables/useTypingNotifier'
import { CreateContactDialog, ConfirmDialog } from '@/components/shared'
import HeaderMediaUpload from '@/components/shared/HeaderMediaUpload.vue'
import { Info, Lock } from 'lucide-vue-next'

const { t, locale } = useI18n()
const route = useRoute()
const router = useRouter()
const contactsStore = useContactsStore()
// WhatsApp media that is still being checked for malware: a "verifying" card in its place, and a
// controlled refresh until the server releases it.
const { blockedState: mediaBlocked, releasedAt: mediaReleased } = useMediaScan(computed(() => contactsStore.messages))
const { notifyTyping } = useTypingNotifier()
const authStore = useAuthStore()
const usersStore = useUsersStore()
const transfersStore = useTransfersStore()
const teamsStore = useTeamsStore()
const tagsStore = useTagsStore()
const notesStore = useNotesStore()
const { isDark } = useColorMode()

const canWriteContacts = authStore.hasPermission('contacts', 'write')

const messageInput = ref('')
const messagesEndRef = ref<HTMLElement | null>(null)
const messageInputRef = ref<HTMLTextAreaElement | null>(null)
const isSending = ref(false)
// The composer writes either a message to the customer or an internal note (never sent to the customer).
const composerMode = ref<'message' | 'note'>('message')
function setComposerMode(mode: 'message' | 'note') {
  composerMode.value = mode
  if (mode === 'note') contactsStore.clearReplyingTo() // a note answers no message
  nextTick(() => messageInputRef.value?.focus())
}
const isAssignDialogOpen = ref(false)
const isTransferring = ref(false)
const isTransferTeamDialogOpen = ref(false)
const isResuming = ref(false)
const isReturnToBotOpen = ref(false)
// Tracks incoming messages that arrived while the chat is open.
// Surfaced as a "N unread messages" pill at the top of the chat panel
// (WhatsApp-style). Click the pill to jump up to the first message of
// the unread batch; cleared on click or contact switch. See issue #280.
const newMessagesCount = ref(0)
const firstUnreadId = ref<string | null>(null)
const isAtBottom = ref(true)
const SCROLL_BOTTOM_THRESHOLD = 80
// Below md (768px): one pane at a time (list -> conversation -> info) with
// a back button, instead of the desktop's fixed-width 3-column layout —
// the columns' own widths (contactsWidth, ContactInfoPanel's own
// panelWidth) are inline `style`s a `md:` class can't override, so this
// drives which pane is visible via v-if/class instead of pure CSS.
// Declared before isInfoPanelOpen below, which needs its initial value.
//
// The same one-pane mode also covers a wider window whose row cannot hold the list and a usable chat
// (tablet in portrait, expanded sidebar): see isMobile, below the column widths it depends on.
const isPhoneViewport = useIsMobile()

// Desktop: default open, and auto-reopens per contact when that contact has
// configured panel sections (line ~800). Mobile: default closed — opening
// it there means fully replacing the conversation pane, not a bonus 3rd
// column, so it must be an explicit tap, never an automatic side effect of
// switching contacts.
const isInfoPanelOpen = ref(!isPhoneViewport.value)
const contactSessionData = ref<any>(null)

// Resizable contacts column — drag the right edge; width persists across
// reloads and is clamped so both panes stay usable.
const CONTACTS_WIDTH_KEY = 'chat.contactsWidth'
const CONTACTS_MIN_WIDTH = 240
const CONTACTS_MAX_WIDTH = 560
const contactsWidth = ref(320)
const isResizingContacts = ref(false)

// Four areas share the row on desktop: status rail, conversation list, chat and the Contact Info. The
// conversation is what must stay readable, so the others yield, in this order:
//   1. the Contact Info shrinks to its minimum, then the list to its own (flex-shrink weights in the template);
//   2. if the row still does not fit, the Contact Info leaves it and covers the conversation, under the chat
//      header (infoAsOverlay). It covers it whole: a partial sheet would hide the right-aligned outgoing
//      messages. It is never opened that way without a tap;
//   3. if not even list + chat fit, the view shows one pane at a time (isMobile).
// Internal notes are part of the conversation itself (timeline + header list), not a column.
// CHAT_MIN_WIDTH: the chat header needs 377px for its actions (avatar, seven action buttons and its
// padding, measured by e2e/tests/chat/chat-layout.spec.ts) plus about 100px so the contact name stays readable.
// Without the Contact Info in the row it may go down to CHAT_COMPACT_WIDTH before the view gives up the list.
const CHAT_MIN_WIDTH = 480
const CHAT_COMPACT_WIDTH = 400
const STATUS_RAIL_WIDTH = 92 // .page-rail
const INFO_MIN_WIDTH = 280 // ContactInfoPanel's MIN_WIDTH
const layoutRoot = ref<HTMLElement | null>(null)
const chatColumn = ref<HTMLElement | null>(null)
const { width: rowWidth } = useElementSize(layoutRoot)

// Room left for the chat with every other column in the row at its minimum.
const roomForChat = computed(() => rowWidth.value - STATUS_RAIL_WIDTH - CONTACTS_MIN_WIDTH)
// rowWidth is 0 until the first measurement: assume it fits rather than flash the one-pane layout.
const isRowTooNarrow = computed(() => rowWidth.value > 0 && roomForChat.value < CHAT_COMPACT_WIDTH)
const isMobile = computed(() => isPhoneViewport.value || isRowTooNarrow.value)
const infoFitsRow = computed(() => rowWidth.value === 0 || roomForChat.value - INFO_MIN_WIDTH >= CHAT_MIN_WIDTH)
const infoAsOverlay = computed(() => !isMobile.value && isInfoPanelOpen.value && !infoFitsRow.value)
const chatMinWidth = computed(() => Math.min(CHAT_MIN_WIDTH, Math.max(CHAT_COMPACT_WIDTH, roomForChat.value)))

// One pane at a time: the Contact Info replaces the conversation, so it only opens by an explicit tap.
// Entering this mode (rotation, resize) or switching contact always lands on the conversation.
watch(isMobile, (mobile) => {
  if (mobile) isInfoPanelOpen.value = false
}, { immediate: true })
watch(() => contactsStore.currentContact?.id, () => {
  composerMode.value = 'message'
  if (isMobile.value || !infoFitsRow.value) isInfoPanelOpen.value = false
})

function startContactsResize(e: MouseEvent) {
  isResizingContacts.value = true
  const startX = e.clientX
  const startWidth = contactsWidth.value
  const onMove = (ev: MouseEvent) => {
    contactsWidth.value = Math.min(
      CONTACTS_MAX_WIDTH,
      Math.max(CONTACTS_MIN_WIDTH, startWidth + ev.clientX - startX),
    )
  }
  const onUp = () => {
    isResizingContacts.value = false
    localStorage.setItem(CONTACTS_WIDTH_KEY, String(contactsWidth.value))
    document.body.style.userSelect = ''
    document.body.style.cursor = ''
    window.removeEventListener('mousemove', onMove)
    window.removeEventListener('mouseup', onUp)
  }
  document.body.style.userSelect = 'none'
  document.body.style.cursor = 'col-resize'
  window.addEventListener('mousemove', onMove)
  window.addEventListener('mouseup', onUp)
}

// Multi-account state
const selectedAccount = ref<string | null>(null)
const contactAccounts = ref<string[]>([])
const orgAccounts = ref<any[]>([])
const isBusinessCallingEnabled = computed(() =>
  orgAccounts.value.find(account => account.name === selectedAccount.value)?.business_calling_enabled === true
)

// Phone call to the contact. Hidden when the organization masks numbers: only digits can be dialed.
const softphone = useSoftphoneStore()
const phoneNumberToDial = computed(() => {
  const phone = contactsStore.currentContact?.phone_number ?? ''
  return softphone.canDial && /^\+?\d{8,15}$/.test(phone) ? phone : ''
})

// File upload state
const fileInputRef = ref<HTMLInputElement | null>(null)
const selectedFile = ref<File | null>(null)
const filePreviewUrl = ref<string | null>(null)
const isMediaDialogOpen = ref(false)
const mediaCaption = ref('')
const isUploadingMedia = ref(false)

// In-app media viewer (lightbox) state — see MediaViewerDialog.vue
const mediaViewerOpen = ref(false)
const mediaViewerIndex = ref(0)

// Cache for media blob URLs (message_id -> blob URL)


// Canned responses slash command state
const cannedPickerOpen = ref(false)
const cannedSearchQuery = ref('')

// Canned response preview dialog state
const cannedDialogOpen = ref(false)
const selectedCannedResponse = ref<CannedResponse | null>(null)
const cannedParamNames = ref<string[]>([])
const cannedParamValues = ref<Record<string, string>>({})
const isSendingCanned = ref(false)
// Tokens that the chat already knows how to fill from the current contact /
// signed-in agent. Shared by canned responses (resolved client-side into the
// outgoing message) and templates (pre-filled into the param payload so the
// backend forwards the resolved value to Meta).
const AUTO_RESOLVED_CONTEXT_TOKENS = new Set(['contact_name', 'phone_number', 'user_name', 'agent_name'])

// Sticky date header state
const stickyDate = ref('')
const showStickyDate = ref(false)
let stickyDateTimeout: ReturnType<typeof setTimeout> | null = null

// Emoji picker state
const emojiPickerOpen = ref(false)

// Template picker state
const templatePickerRef = ref<HTMLElement | null>(null)
const templateDialogOpen = ref(false)
const selectedTemplate = ref<any>(null)
const templateParamNames = ref<string[]>([])
const templateParamValues = ref<Record<string, string>>({})
// Name of the TEXT-header variable (max 1 per Meta) and its value. Kept in
// its own ref so a positional {{1}} in the header doesn't collide with a
// {{1}} body parameter — both can be filled independently.
const templateHeaderParamName = ref<string | null>(null)
const templateHeaderParamValue = ref('')
const templateButtonUrlParams = ref<{ index: number; text: string; value: string; type: string }[]>([])
const isSendingTemplate = ref(false)
const templateHeaderType = computed(() => selectedTemplate.value?.header_type)
const {
  file: templateHeaderFile,
  previewUrl: templateHeaderPreview,
  needsMedia: templateNeedsHeaderMedia,
  acceptTypes: templateHeaderAccept,
  handleFileChange: handleTemplateHeaderFile,
  clear: clearTemplateHeaderMedia,
} = useHeaderMedia(templateHeaderType)

// Custom actions state
const customActions = ref<CustomAction[]>([])
const executingActionId = ref<string | null>(null)

// Tags filter state
const isTagFilterOpen = ref(false)

// Conversation status state
const isChangingStatus = ref(false)
const isConversationResolved = computed(
  () => contactsStore.currentContact?.contact_status === 'resolved'
)
// Concluding is part of attending: chat:write is enough (see canSetContactStatus in the backend)
const conversationState = computed(() => {
  const c = contactsStore.currentContact
  const status = c?.contact_status ?? 'new'
  const base = status === 'resolved' ? t('chat.statusResolved') : status === 'in_progress' ? t('chat.statusInProgress') : t('chat.statusNew')
  const owner = status === 'resolved' || !c?.assigned_user_id
    ? ''
    : c.assigned_user_id === authStore.user?.id ? t('chat.stateWithYou') : (c.assigned_user_name || '')
  const tone = status === 'resolved'
    ? 'bg-white/[0.08] text-white/60 light:bg-gray-100 light:text-gray-600'
    : status === 'in_progress'
      ? 'bg-emerald-500/15 text-emerald-300 light:bg-emerald-50 light:text-emerald-700'
      : 'bg-sky-500/15 text-sky-300 light:bg-sky-50 light:text-sky-700'
  return { label: owner ? `${base} · ${owner}` : base, tone }
})
const canChangeStatus = computed(() => canChangeConversationStatus((r, a) => authStore.hasPermission(r, a)))

async function toggleConversationStatus() {
  const contact = contactsStore.currentContact
  if (!contact || isChangingStatus.value) return

  const next = isConversationResolved.value ? 'in_progress' : 'resolved'
  isChangingStatus.value = true
  try {
    await contactsStore.updateContactStatus(contact.id, next)
    toast.success(next === 'resolved'
      ? t('chat.conversationResolved')
      : t('chat.conversationReopened'))
  } catch (e) {
    toast.error(t(statusChangeErrorKey(e)))
  } finally {
    isChangingStatus.value = false
  }
}

// Concluding asks first, with an optional closing message to the customer (a free text message only goes out
// while the 24h window is open). Reopening needs no question.
const isConcludeOpen = ref(false)
const sendClosingMessage = ref(true)
const closingMessage = ref('')

function onStatusButton() {
  if (isConversationResolved.value) return toggleConversationStatus()
  sendClosingMessage.value = !isServiceWindowExpired.value
  closingMessage.value = t('chat.closingMessageDefault')
  isConcludeOpen.value = true
}

async function confirmConclude() {
  const contact = contactsStore.currentContact
  if (!contact || isChangingStatus.value) return
  const body = closingMessage.value.trim()
  if (sendClosingMessage.value && !isServiceWindowExpired.value && body) {
    isChangingStatus.value = true
    try {
      await contactsStore.sendMessage(contact.id, 'text', { body }, undefined, selectedAccount.value || undefined)
    } catch (e) {
      // Not concluded: the dialog stays open so the agent can retry or untick the message.
      toast.error(sendFailureMessage(e))
      return
    } finally {
      isChangingStatus.value = false
    }
  }
  await toggleConversationStatus()
  isConcludeOpen.value = false
}

// Service window state
const isServiceWindowExpired = computed(() => {
  const contact = contactsStore.currentContact
  if (!contact) return false
  return contact.service_window_open === false
})

function openTemplatePicker() {
  const btn = templatePickerRef.value?.querySelector('button')
  btn?.click()
}

// Add contact dialog state
const isAddContactOpen = ref(false)

function openAddContactDialog() {
  isAddContactOpen.value = true
}

async function onContactCreated(contact: any) {
  // Refresh contacts and select the new one
  await contactsStore.fetchContacts()
  if (contact?.id) {
    router.push({ name: 'chat-conversation', params: { contactId: contact.id } })
  }
}

// Infinite scroll for contacts (load more at bottom)
const contactsScroll = useInfiniteScroll({
  direction: 'bottom',
  onLoadMore: () => contactsStore.loadMoreContacts(),
  hasMore: computed(() => contactsStore.hasMoreContacts),
  isLoading: computed(() => contactsStore.isLoadingMoreContacts)
})

// Infinite scroll for messages (load older at top)
const messagesScroll = useInfiniteScroll({
  direction: 'top',
  onLoadMore: async () => {
    if (!contactsStore.currentContact) return
    await messagesScroll.preserveScrollPosition(async () => {
      await contactsStore.fetchOlderMessages(contactsStore.currentContact!.id, selectedAccount.value || undefined)
      await nextTick()
      // Load media for any new messages
      try {
      } catch (e) {
        console.error('Error loading media:', e)
      }
    })
  },
  hasMore: computed(() => contactsStore.hasMoreMessages),
  isLoading: computed(() => contactsStore.isLoadingOlderMessages),
  onScroll: (event) => {
    const el = event.target as HTMLElement
    updateStickyDate(el)
    updateAtBottom(el)
  }
})

function updateAtBottom(el: HTMLElement) {
  const distanceFromBottom = el.scrollHeight - el.clientHeight - el.scrollTop
  isAtBottom.value = distanceFromBottom < SCROLL_BOTTOM_THRESHOLD
}

const contactId = computed(() => route.params.contactId as string | undefined)

// Agent currently typing a reply in the active conversation, if any
const typingAgent = computed(() => {
  const contactId = contactsStore.currentContact?.id
  if (!contactId) return null
  return contactsStore.typingByContact[contactId] || null
})

// Show the agent name only when the sender changes from the previous message.
// Repeating the same name on consecutive bubbles is noise.
function shouldShowSenderName(message: Message, index: number): boolean {
  if (message.direction !== 'outgoing' || !message.sent_by_user_name) return false
  if (index === 0) return true
  const previous = contactsStore.messages[index - 1]
  return previous.direction !== 'outgoing' || previous.sent_by_user_name !== message.sent_by_user_name
}

// Get active transfer for current contact from the store (reactive)
const activeTransfer = computed(() => {
  if (!contactsStore.currentContact) return null
  return transfersStore.getActiveTransferForContact(contactsStore.currentContact.id)
})

const activeTransferId = computed(() => activeTransfer.value?.id || null)

// Mirror the server's gate on PUT /api/contacts/{id}/assign, which requires
// contacts:write (plus a visibility check it makes itself). This used to compare
// the role *name* against 'admin'/'manager', so a custom role could hold
// contacts:write and still never be offered the button.
const canAssignContacts = computed(() => authStore.hasPermission('contacts', 'write'))

// Get list of users for assignment
const assignableUsers = computed(() => {
  return usersStore.users.filter(u => u.is_active)
})

// Icon mapping for custom actions
const actionIconMap: Record<string, any> = {
  'ticket': Ticket,
  'user': User,
  'bar-chart': BarChart,
  'link': Link,
  'phone': Phone,
  'mail': Mail,
  'file-text': FileText,
  'external-link': ExternalLink,
  'zap': Zap,
  'globe': Globe,
  'code': Code
}

function getActionIcon(iconName: string) {
  return actionIconMap[iconName] || Zap
}

async function fetchCustomActions() {
  try {
    const response = await customActionsService.list()
    const data = (response.data as any).data || response.data
    customActions.value = (data.custom_actions || []).filter((a: CustomAction) => a.is_active)
  } catch (error) {
    // Silently fail - custom actions are optional
    console.error('Failed to fetch custom actions:', error)
  }
}

function toggleTagFilter(tagName: string) {
  const index = contactsStore.selectedTags.indexOf(tagName)
  if (index === -1) {
    contactsStore.selectedTags.push(tagName)
  } else {
    contactsStore.selectedTags.splice(index, 1)
  }
  // Refetch contacts with new filter
  contactsStore.fetchContacts()
}

function clearTagFilter() {
  contactsStore.selectedTags = []
  contactsStore.fetchContacts()
}

async function executeCustomAction(action: CustomAction) {
  if (!contactsStore.currentContact || executingActionId.value) return

  executingActionId.value = action.id
  try {
    const response = await customActionsService.execute(action.id, contactsStore.currentContact.id)
    let result: ActionResult = (response.data as any).data || response.data

    // JavaScript actions are now executed server-side via goja.
    // The response already contains structured result fields (toast, clipboard, redirect_url, message).

    // Handle different result types
    if (result.redirect_url) {
      // Open URL action result - prepend base path for relative URLs
      let redirectUrl = result.redirect_url
      if (redirectUrl.startsWith('/api/')) {
        const basePath = ((window as any).__BASE_PATH__ ?? '').replace(/\/$/, '')
        redirectUrl = basePath + redirectUrl
      }
      try {
        const parsed = new URL(redirectUrl, window.location.origin)
        if (parsed.protocol === 'http:' || parsed.protocol === 'https:') {
          window.open(parsed.href, '_blank')
        }
      } catch {
        // Invalid URL, ignore
      }
    }

    if (result.clipboard) {
      // Copy to clipboard
      await navigator.clipboard.writeText(result.clipboard)
      toast.success(t('common.copiedToClipboard'))
    }

    if (result.toast) {
      // Show toast notification
      if (result.toast.type === 'success') {
        toast.success(result.toast.message)
      } else if (result.toast.type === 'error') {
        toast.error(result.toast.message)
      } else {
        toast.info(result.toast.message)
      }
    } else if (result.success && !result.redirect_url && !result.clipboard) {
      // Default success message
      toast.success(result.message || t('chat.actionExecuted'))
    } else if (!result.success) {
      toast.error(result.message || t('chat.actionFailed'))
    }
  } catch (error: any) {
    const message = error.response?.data?.message || 'Failed to execute action'
    toast.error(message)
  } finally {
    executingActionId.value = null
  }
}

// Search state for assignment dialog
const assignSearchQuery = ref('')
// Filter the agent picker by role ("type") so a long list stays navigable.
// Shared by the assign and transfer-to-agent dialogs (only one open at a time).
const assignRoleFilter = ref('_all')
// Team-transfer dialog: pick an agent to transfer to, and search teams.
const isTransferAgentDialogOpen = ref(false)
const teamSearchQuery = ref('')

// Distinct role names present among assignable users, for the role filter.
const assignableRoles = computed(() => {
  const names = new Set<string>()
  for (const u of assignableUsers.value) {
    const n = u.role?.name
    if (n) names.add(n)
  }
  return Array.from(names).sort()
})

// Filtered users for the assign / transfer-to-agent dialogs (role + search).
const filteredAssignableUsers = computed(() => {
  const query = assignSearchQuery.value.toLowerCase().trim()
  const role = assignRoleFilter.value
  return assignableUsers.value.filter(u => {
    if (role !== '_all' && u.role?.name !== role) return false
    if (!query) return true
    return u.full_name.toLowerCase().includes(query) || u.email.toLowerCase().includes(query)
  })
})

// Teams filtered client-side by the dialog's search box.
const filteredTeams = computed(() => {
  const q = teamSearchQuery.value.toLowerCase().trim()
  if (!q) return teamsStore.teams
  return teamsStore.teams.filter(tm => tm.name.toLowerCase().includes(q))
})

// Reset the shared agent-picker filters when either dialog closes.
function resetAgentPickerFilters() {
  assignSearchQuery.value = ''
  assignRoleFilter.value = '_all'
}

// Openers: ensure the picker data is loaded even for users who can transfer
// but were not covered by the on-mount fetch (which is gated on canAssign).
// The directory needs users:read; handing a conversation over needs transfers:write.
async function loadAgentPicker() {
  if (authStore.hasPermission('users', 'read')) await usersStore.fetchUsers()
  else await usersStore.fetchAssignableAgents()
}
// The full teams list needs teams:read; handing a conversation over needs transfers:write.
async function loadTransferTeams() {
  if (authStore.hasPermission('teams', 'read')) await teamsStore.fetchTeams({ limit: 100 })
  else await teamsStore.fetchTransferTeams()
}
function openTransferAgentDialog() {
  if (usersStore.users.length === 0) loadAgentPicker().catch(() => {})
  isTransferAgentDialogOpen.value = true
}
function openTransferTeamDialog() {
  // Fetch up to the backend's max page so all teams show, not just the first 50.
  loadTransferTeams().catch(() => {})
  teamSearchQuery.value = ''
  isTransferTeamDialogOpen.value = true
}

// Fetch contacts on mount (WebSocket is connected in AppLayout)
onMounted(async () => {
  // Restore the persisted contacts-column width.
  const savedContactsWidth = Number(localStorage.getItem(CONTACTS_WIDTH_KEY))
  if (savedContactsWidth >= CONTACTS_MIN_WIDTH && savedContactsWidth <= CONTACTS_MAX_WIDTH) {
    contactsWidth.value = savedContactsWidth
  }

  // Teams populate the "Transfer to team" picker in the conversation menu.
  if (teamsStore.teams.length === 0) loadTransferTeams().catch(() => {})

  // Ensure auth session is restored
  if (!authStore.isAuthenticated) {
    authStore.restoreSession()
  }

  await contactsStore.fetchContacts()

  // Setup infinite scroll for contacts list
  await nextTick()
  contactsScroll.setup()

  // Fetch transfers to track active transfers
  transfersStore.fetchTransfers({ status: 'active' })

  // Fetch users if can assign contacts
  if (canAssignContacts.value) {
    loadAgentPicker().catch(() => {
      // Silently fail if user list can't be loaded
    })
  }

  // Fetch custom actions for admins/managers
  if (canAssignContacts.value) {
    fetchCustomActions()
  }

  // Fetch org-level WhatsApp accounts for account tabs
  try {
    const res = await accountsService.list()
    orgAccounts.value = res.data.data?.accounts || []
  } catch {
    orgAccounts.value = []
  }

  // Fetch available tags for filtering (if not already loaded)
  if (tagsStore.tags.length === 0) {
    tagsStore.fetchTags().catch(() => {})
  }

  // Seed the "New" pill counter; WebSocket events trigger resyncs from here.
  // The 24h window ages conversations out without any event, so also re-read
  // it periodically and when the tab becomes visible again.
  contactsStore.activateStatusCounts()
  document.addEventListener('visibilitychange', onCountsVisible)

  if (contactId.value) {
    await selectContact(contactId.value)
  }

  // Auto-scroll to the unread divider and mark messages read when the agent
  // returns — covers both tab-switch (visibilitychange) and OS window focus
  // (focus event), since "tab visible but window unfocused" is a real state
  // and we don't want to send blue-tick receipts when no one is looking.
  // See issue #280.
  document.addEventListener('visibilitychange', onUserActive)
  window.addEventListener('focus', onUserActive)
})

function onUserActive() {
  if (document.visibilityState !== 'visible' || !document.hasFocus()) return
  if (!firstUnreadId.value) return
  if (contactsStore.currentContact) {
    contactsService.markRead(contactsStore.currentContact.id)
      .catch(() => { /* non-critical */ })
  }
  nextTick(() => {
    const el = document.getElementById(`message-${firstUnreadId.value}`)
    if (el) {
      el.scrollIntoView({ behavior: 'smooth', block: 'start' })
    }
  })
}

function onCountsVisible() {
  if (document.visibilityState === 'visible') contactsStore.scheduleStatusCountsRefresh()
}

// Pinned conversations are grouped at the top unless a search is active.
// Status/tag filters keep the grouping, applied to the filtered result.
const MAX_PINNED = 3 // mirrors the backend limit (the server is the enforcer)
const isSearching = computed(() => contactsStore.searchQuery.trim() !== '')
const pinnedGroup = computed(() =>
  isSearching.value ? [] : contactsStore.sortedContacts.filter(c => c.is_pinned))
const restGroup = computed(() =>
  isSearching.value ? contactsStore.sortedContacts : contactsStore.sortedContacts.filter(c => !c.is_pinned))
// n/3 is only truthful when the list is not narrowed: under a filter the
// group shows just the pins that match, so the counter would undercount.
const pinnedCounterVisible = computed(() =>
  contactsStore.statusFilter === 'all' && contactsStore.selectedTags.length === 0)
const isCurrentPinned = computed(() => !!contactsStore.currentContact?.is_pinned)

// Pin/unpin a conversation for the current user (max 3, enforced by the server).
async function togglePin(contact: Contact) {
  const next = !contact.is_pinned
  // Pinning moves the row to another group (it is re-created in the DOM), which
  // would drop keyboard focus to <body>. Remember it and put it back.
  const hadFocus = !!document.activeElement?.closest('[data-testid="pin-toggle"]')
  try {
    await contactsStore.setPinned(contact.id, next)
    if (hadFocus) {
      await nextTick()
      document.querySelector<HTMLElement>(`[data-testid="pin-toggle"][data-contact-id="${contact.id}"]`)?.focus()
    }
  } catch (error: any) {
    toast.error(error?.response?.status === 409 ? t('chat.pinLimitReached') : t('chat.pinFailed'))
  }
}

onUnmounted(() => {
  contactsStore.deactivateStatusCounts()
  document.removeEventListener('visibilitychange', onCountsVisible)
  // Leaving the chat view entirely: the route-param watcher only clears the
  // *outgoing* contact when switching between conversations, so the one still
  // open here would keep a live typing entry. The 3s TTL covers it in
  // practice; clear it so store state cannot outlive the view.
  const openContactId = contactsStore.currentContact?.id
  if (openContactId) {
    contactsStore.clearTyping(openContactId)
  }
  wsService.setCurrentContact(null)
  // Clear current contact when leaving chat view so notifications work on other pages
  contactsStore.setCurrentContact(null)
  notesStore.clearNotes()
  // Clear sticky date timeout
  if (stickyDateTimeout) clearTimeout(stickyDateTimeout)
  document.removeEventListener('visibilitychange', onUserActive)
  window.removeEventListener('focus', onUserActive)
})

function updateStickyDate(scrollContainer: HTMLElement) {
  // Find all date separator elements
  const dateSeparators = scrollContainer.querySelectorAll('[data-date-separator]')
  if (dateSeparators.length === 0) return

  const containerRect = scrollContainer.getBoundingClientRect()
  const containerTop = containerRect.top + 60 // Offset for sticky header position

  // Find the last date separator that's above the viewport top
  let currentDate = ''
  for (const separator of dateSeparators) {
    const rect = separator.getBoundingClientRect()
    if (rect.top < containerTop) {
      currentDate = separator.getAttribute('data-date-separator') || ''
    } else {
      break
    }
  }

  // Show sticky date if we have scrolled past at least one date separator
  if (currentDate && scrollContainer.scrollTop > 50) {
    stickyDate.value = currentDate
    showStickyDate.value = true

    // Hide after scrolling stops
    if (stickyDateTimeout) clearTimeout(stickyDateTimeout)
    stickyDateTimeout = setTimeout(() => {
      showStickyDate.value = false
    }, 1500)
  } else {
    showStickyDate.value = false
  }
}

// Watch for route changes
watch(contactId, async (newId, oldId) => {
  // The open contact is changing (covers every way a conversation gets
  // opened — sidebar click, the WS toast's "View" action, agent-transfer
  // navigation, deep links — since they all route through this param).
  // Clear the outgoing contact's typing entry so a not-yet-expired
  // indicator can't flash back in if the same contact is reopened shortly
  // after (the store's TTL alone doesn't guarantee that).
  if (oldId && oldId !== newId) {
    contactsStore.clearTyping(oldId)
  }
  if (newId) {
    notesStore.notes = []
    notesStore.hasMore = false
    await selectContact(newId)
  } else {
    wsService.setCurrentContact(null)
    contactsStore.setCurrentContact(null)
    contactsStore.clearMessages()
    notesStore.clearNotes()
  }
})

async function selectContact(id: string) {
  // Direct deep links to /chat/:id may target a contact that isn't in the
  // currently-loaded (paginated) list — fall back to fetching it directly.
  let contact = contactsStore.contacts.find(c => c.id === id)
  if (!contact) {
    contact = await contactsStore.fetchContact(id)
  }
  if (contact) {
    // Reset unread pill — fetchMessages will mark everything read on the server
    newMessagesCount.value = 0
    firstUnreadId.value = null
    isAtBottom.value = true

    // Remove old scroll listener before switching contacts
    messagesScroll.cleanup()

    // Reset account selection when switching contacts
    selectedAccount.value = null
    contactAccounts.value = []
    contactsStore.setAccountFilter(null)

    contactsStore.setCurrentContact(contact)
    await contactsStore.fetchMessages(id)

    // Discover distinct accounts from the unfiltered message set
    const accounts = new Set<string>()
    for (const msg of contactsStore.messages) {
      if (msg.whatsapp_account) accounts.add(msg.whatsapp_account)
    }
    contactAccounts.value = Array.from(accounts).sort()

    // Auto-select account and filter client-side (avoids a second fetch)
    if (orgAccounts.value.length > 1) {
      // Find account of the most recent incoming message
      for (let i = contactsStore.messages.length - 1; i >= 0; i--) {
        const msg = contactsStore.messages[i]
        if (msg.direction === 'incoming' && msg.whatsapp_account) {
          selectedAccount.value = msg.whatsapp_account
          break
        }
      }
      // Fallback to contact's default account, then first org account
      if (!selectedAccount.value) {
        selectedAccount.value = contact.whatsapp_account || contactAccounts.value[0] || orgAccounts.value[0]?.name
      }
      if (selectedAccount.value) {
        contactsStore.setAccountFilter(selectedAccount.value)
        // Filter messages client-side instead of re-fetching
        contactsStore.messages = contactsStore.messages.filter(
          (m: any) => m.whatsapp_account === selectedAccount.value
        )
      }
    } else if (contactAccounts.value.length === 1) {
      selectedAccount.value = contactAccounts.value[0]
    } else if (contact.whatsapp_account) {
      selectedAccount.value = contact.whatsapp_account
    }

    // Tell WebSocket server which contact we're viewing
    wsService.setCurrentContact(id)
    // Wait for DOM to render messages before scrolling
    await nextTick()
    // Load media for messages after messages are fetched
    try {
    } catch (e) {
      console.error('Error loading media:', e)
    }
    // Scroll after a brief delay to ensure content is rendered (instant on initial load)
    setTimeout(() => {
      scrollToBottom(true)
      // Setup scroll listener for infinite scroll after initial scroll
      messagesScroll.setup()
    }, 50)

    // Fetch notes and session data in parallel (independent requests)
    const [, sessionResult] = await Promise.all([
      notesStore.fetchNotes(id),
      contactsService.getSessionData(id).catch(() => null)
    ])
    if (sessionResult) {
      contactSessionData.value = sessionResult.data.data || sessionResult.data
      // Mobile: never auto-open (see isInfoPanelOpen's declaration) — it
      // would hijack navigation, jumping straight past the conversation
      // the agent just tapped into.
      if (!isMobile.value && infoFitsRow.value && contactSessionData.value?.panel_config?.sections?.length > 0) {
        isInfoPanelOpen.value = true
      }
    } else {
      contactSessionData.value = null
    }
  }
}

// Watch for new messages. WhatsApp Web style: while the browser tab is
// focused on this chat the user is "watching", so auto-scroll if they're
// at the bottom. When they're on another tab, pile up unread and surface
// a divider above the first message that arrived while away (issue #280).
// The two branches are mutually exclusive — auto-scrolling while the tab
// is hidden races with the divider state.
watch(() => contactsStore.messages.length, (newLen, oldLen) => {
  if (newLen <= oldLen) return
  const latest = contactsStore.messages[newLen - 1]
  const isIncoming = latest?.direction === 'incoming'
  // "Not actively looking" covers both other-tab (hidden) and other-window
  // (visible but unfocused). The divider should pile in either case.
  const userAway = typeof document !== 'undefined'
    && (document.visibilityState === 'hidden' || !document.hasFocus())
  if (isIncoming && userAway) {
    if (newMessagesCount.value === 0) {
      firstUnreadId.value = latest.id
    }
    newMessagesCount.value += 1
    return
  }
  // Outgoing (the agent replied) — they've seen the unread, drop the divider.
  if (!isIncoming && newMessagesCount.value > 0) {
    newMessagesCount.value = 0
    firstUnreadId.value = null
  }
  if (isAtBottom.value || !isIncoming) {
    scrollToBottom()
  }
})

// Watch for messages changes to load media
watch(() => contactsStore.messages, () => {
  try {
  } catch (e) {
    console.error('Error loading media:', e)
  }
}, { deep: true })

async function switchAccount(accountName: string) {
  if (!contactsStore.currentContact || accountName === selectedAccount.value) return
  selectedAccount.value = accountName
  contactsStore.setAccountFilter(accountName)
  await contactsStore.fetchMessages(contactsStore.currentContact.id, { account: accountName })
  await nextTick()
  try {
  } catch (e) {
    console.error('Error loading media:', e)
  }
  scrollToBottom(true)
}

function handleContactClick(contact: Contact) {
  // Typing cleanup for the outgoing contact now happens in the contactId
  // watcher above, which fires for every route into this view (this click,
  // the WS toast's "View" action, agent-transfer navigation, deep links).
  router.push(`/chat/${contact.id}`)
}

// Mobile back button (Chat Area's header): returns to the full-width
// Contacts List pane, same as clearing the route the desktop layout never
// needed to.
function handleMobileBack() {
  router.push('/chat')
}

// 409 from a send means another agent owns this conversation (or just claimed
// it); the message was NOT sent. Say that, instead of a generic failure.
function sendFailureMessage(error: unknown): string {
  return isConflictError(error)
    ? t('chat.conversationOwnedByAnother')
    : getErrorMessage(error, t('chat.sendMessageFailed'))
}

async function sendMessage() {
  if (composerMode.value === 'note') return saveNoteFromComposer()
  if (!messageInput.value.trim() || !contactsStore.currentContact) return

  isSending.value = true
  try {
    await contactsStore.sendMessage(
      contactsStore.currentContact.id,
      'text',
      { body: messageInput.value },
      contactsStore.replyingTo?.id,
      selectedAccount.value || undefined
    )
    messageInput.value = ''
    contactsStore.clearReplyingTo()
    resetTextareaHeight()
    await nextTick()
    scrollToBottom()
  } catch (error) {
    toast.error(sendFailureMessage(error))
  } finally {
    isSending.value = false
  }
}

// Saves the composer text as an internal note: it goes to the notes store only, never through sendMessage.
// The composer then goes back to Message, so the next text is not a note by accident.
async function saveNoteFromComposer() {
  const content = messageInput.value.trim()
  if (!content || !contactsStore.currentContact || isSending.value) return
  isSending.value = true
  try {
    await notesStore.createNote(contactsStore.currentContact.id, content)
    messageInput.value = ''
    composerMode.value = 'message'
    resetTextareaHeight()
    await nextTick()
    scrollToBottom()
  } catch {
    toast.error(t('chat.noteAddFailed'))
  } finally {
    isSending.value = false
  }
}

const retryingMessageId = ref<string | null>(null)

async function retryMessage(message: Message) {
  if (!contactsStore.currentContact || retryingMessageId.value) return

  retryingMessageId.value = message.id
  try {
    // Get the message content based on type
    const content = message.content || {}

    await contactsStore.sendMessage(
      contactsStore.currentContact.id,
      message.message_type,
      content,
      undefined,
      message.whatsapp_account || selectedAccount.value || undefined
    )

    // Remove the failed message from the list after successful retry
    const messages = (contactsStore.messages as any).get?.(contactsStore.currentContact.id) as Message[] | undefined
    if (messages) {
      const index = messages.findIndex((m: Message) => m.id === message.id)
      if (index !== -1) {
        messages.splice(index, 1)
      }
    }

    toast.success(t('chat.messageSent'))
  } catch (error) {
    toast.error(sendFailureMessage(error))
  } finally {
    retryingMessageId.value = null
  }
}

function autoResizeTextarea() {
  const textarea = messageInputRef.value
  if (!textarea) return
  textarea.style.height = 'auto'
  textarea.style.height = Math.min(textarea.scrollHeight, 120) + 'px'
}

function handleComposerInput() {
  autoResizeTextarea()
  const contactId = contactsStore.currentContact?.id
  // Writing a note is not replying: other agents are not told someone is typing.
  if (contactId && composerMode.value === 'message') notifyTyping(contactId)
}

function resetTextareaHeight() {
  const textarea = messageInputRef.value
  if (!textarea) return
  textarea.style.height = 'auto'
}

function getReplyPreviewContent(message: Message): string {
  if (!message.reply_to_message) return ''
  const reply = message.reply_to_message
  if (reply.message_type === 'text') {
    const body = reply.content?.body || ''
    return body.length > 50 ? body.substring(0, 50) + '...' : body
  }
  if (reply.message_type === 'button_reply') {
    const body = typeof reply.content === 'string' ? reply.content : (reply.content?.body || '')
    return body.length > 50 ? body.substring(0, 50) + '...' : body
  }
  if (reply.message_type === 'interactive') {
    const body = typeof reply.content === 'string' ? reply.content : ((reply as any).interactive_data?.body || reply.content?.body || '')
    return body.length > 50 ? body.substring(0, 50) + '...' : body
  }
  if (reply.message_type === 'template') {
    const body = reply.content?.body || ''
    return body.length > 50 ? body.substring(0, 50) + '...' : body
  }
  if (reply.message_type === 'image') return '[Photo]'
  if (reply.message_type === 'video') return '[Video]'
  if (reply.message_type === 'audio') return '[Audio]'
  if (reply.message_type === 'document') return '[Document]'
  if (reply.message_type === 'location') return '[Location]'
  if (reply.message_type === 'contacts') return '[Contact]'
  if (reply.message_type === 'sticker') return '[Sticker]'
  return '[Message]'
}

function highlightElement(el: HTMLElement) {
  el.scrollIntoView({ behavior: 'smooth', block: 'center' })
  el.classList.add('highlight-message')
  setTimeout(() => el.classList.remove('highlight-message'), 2000)
}

function scrollToMessage(messageId: string | undefined) {
  if (!messageId) return
  const messageEl = document.getElementById(`message-${messageId}`)
  if (messageEl) highlightElement(messageEl)
}

// From the notes list: load older messages until the note's moment is in the conversation, then go to it.
async function jumpToNote(note: ConversationNote) {
  const contactId = contactsStore.currentContact?.id
  if (!contactId) return
  const noteAt = new Date(note.created_at).getTime()
  while (
    contactsStore.hasMoreMessages &&
    contactsStore.currentContact?.id === contactId &&
    (!contactsStore.messages.length || new Date(contactsStore.messages[0].created_at).getTime() > noteAt)
  ) {
    const before = contactsStore.messages.length
    await contactsStore.fetchOlderMessages(contactId, selectedAccount.value || undefined)
    if (contactsStore.messages.length === before) break // nothing more came: stop rather than loop
  }
  await nextTick()
  const el = document.getElementById(`note-${note.id}`)
  if (el) highlightElement(el)
}

function extractCannedTokens(content: string): string[] {
  const seen = new Set<string>()
  const matches = content.matchAll(/\{\{\s*([\w.-]+)\s*\}\}/g)
  for (const m of matches) seen.add(m[1])
  return Array.from(seen)
}

// Collect tokens from the message body AND every button field, so the param
// dialog prompts for custom tokens used anywhere on the response.
function extractCannedTokensFromResponse(r: CannedResponse): string[] {
  const seen = new Set<string>(extractCannedTokens(r.content))
  for (const btn of r.buttons || []) {
    for (const t of extractCannedTokens(btn.title || '')) seen.add(t)
    for (const t of extractCannedTokens(btn.url || '')) seen.add(t)
    for (const t of extractCannedTokens(btn.phone_number || '')) seen.add(t)
  }
  return Array.from(seen)
}

// Resolve a single context token (contact_name / phone_number / user_name /
// agent_name) against the current chat. Returns null for any key that isn't
// in AUTO_RESOLVED_CONTEXT_TOKENS so callers can fall back to their own param
// dict.
function resolveContextToken(key: string): string | null {
  const contact = contactsStore.currentContact
  if (key === 'contact_name') return contact?.profile_name || contact?.name || 'there'
  if (key === 'phone_number') return contact?.phone_number || ''
  if (key === 'user_name' || key === 'agent_name') return authStore.user?.full_name || ''
  return null
}

// Shared {{...}} resolver used by the body preview and the button fields, so
// `{{phone_number}}` works inside a button URL the same way it does in content.
function resolveCannedTokens(text: string): string {
  if (!text) return text
  return text.replace(/\{\{\s*([\w.-]+)\s*\}\}/g, (_match, key: string) => {
    const ctx = resolveContextToken(key)
    if (ctx !== null) return ctx
    const value = cannedParamValues.value[key]
    return value ? value : `{{${key}}}`
  })
}

const cannedPreview = computed(() =>
  selectedCannedResponse.value ? resolveCannedTokens(selectedCannedResponse.value.content) : '',
)

// Resolved buttons (with {{...}} substitution applied) for the dialog preview.
// Empty array when no response is selected or it has no buttons.
const cannedPreviewButtons = computed(() => {
  const raw = selectedCannedResponse.value?.buttons || []
  return raw.map(b => ({
    ...b,
    title: resolveCannedTokens(b.title),
    ...(b.url !== undefined ? { url: resolveCannedTokens(b.url) } : {}),
    ...(b.phone_number !== undefined ? { phone_number: resolveCannedTokens(b.phone_number) } : {}),
  }))
})

function handleCannedSelect(response: CannedResponse) {
  selectedCannedResponse.value = response
  const tokens = extractCannedTokensFromResponse(response).filter(
    t => !AUTO_RESOLVED_CONTEXT_TOKENS.has(t)
  )
  cannedParamNames.value = tokens
  cannedParamValues.value = Object.fromEntries(tokens.map(t => [t, '']))
  // Drop the slash command (or any stray text) so the textarea starts clean.
  messageInput.value = ''
  resetTextareaHeight()
  cannedPickerOpen.value = false
  cannedSearchQuery.value = ''
  cannedDialogOpen.value = true
}

async function sendCannedResponse() {
  if (!contactsStore.currentContact || !selectedCannedResponse.value) return

  const missing = cannedParamNames.value.some(n => !cannedParamValues.value[n]?.trim())
  if (missing) {
    toast.error(t('chat.parameterRequired'))
    return
  }

  const body = cannedPreview.value
  const responseId = selectedCannedResponse.value.id
  // Substitute {{...}} tokens in every button field — same rules as the body —
  // so URLs like https://x.com/u/{{phone_number}} resolve at send time.
  const buttons = (selectedCannedResponse.value.buttons || []).map(b => ({
    ...b,
    title: resolveCannedTokens(b.title),
    ...(b.url !== undefined ? { url: resolveCannedTokens(b.url) } : {}),
    ...(b.phone_number !== undefined ? { phone_number: resolveCannedTokens(b.phone_number) } : {}),
  }))
  const replyButtons = buttons.filter(b => !b.type || b.type === 'reply')
  const urlButtons = buttons.filter(b => b.type === 'url')

  // WhatsApp Cloud API supports: 1-3 reply buttons (interactive.button),
  // 4-10 reply rows (interactive.list — backend's SendInteractiveButtons
  // auto-picks the right shape), a single cta_url, or a single voice_call
  // (Business Calling click-to-call). Phone buttons and multi-URL / mixed
  // combos aren't representable; the detail-page validator blocks save for
  // those, so the text fallback here is just a safety net.
  const voiceCallButtons = buttons.filter(b => b.type === 'voice_call')
  const flowButtons = buttons.filter(b => b.type === 'flow')
  let sendType: 'text' | 'interactive' = 'text'
  let interactive: {
    type: 'button' | 'list' | 'cta_url' | 'voice_call' | 'flow'
    body: string
    buttons?: Array<{ id: string; title: string }>
    button_text?: string
    url?: string
    display_text?: string
    ttl_minutes?: number
    flow_id?: string
    first_screen?: string
  } | undefined

  if (buttons.length === 1 && flowButtons.length === 1) {
    const f = flowButtons[0]
    sendType = 'interactive'
    interactive = {
      type: 'flow',
      body,
      // The button title is the CTA label shown to the customer.
      button_text: resolveCannedTokens(f.title),
      flow_id: f.flow_id,
      first_screen: f.screen,
    }
  } else if (buttons.length === 1 && voiceCallButtons.length === 1) {
    const vc = voiceCallButtons[0]
    sendType = 'interactive'
    interactive = {
      type: 'voice_call',
      body,
      // {{...}} tokens already resolved in the canned-preview path; the
      // button title is what becomes Meta's display_text. Backend
      // truncates to 20 chars and stamps the agent-id payload.
      display_text: resolveCannedTokens(vc.title),
      ttl_minutes: vc.ttl_minutes ?? 15,
    }
  } else if (buttons.length > 0 && replyButtons.length === buttons.length && replyButtons.length <= 10) {
    sendType = 'interactive'
    interactive = {
      type: replyButtons.length <= 3 ? 'button' : 'list',
      body,
      buttons: replyButtons.map(b => ({ id: b.id, title: b.title })),
    }
  } else if (buttons.length === 1 && urlButtons.length === 1) {
    sendType = 'interactive'
    interactive = {
      type: 'cta_url',
      body,
      button_text: urlButtons[0].title,
      url: urlButtons[0].url || '',
    }
  }

  isSendingCanned.value = true
  try {
    await contactsStore.sendMessage(
      contactsStore.currentContact.id,
      sendType,
      sendType === 'interactive' ? { body } : { body },
      contactsStore.replyingTo?.id,
      selectedAccount.value || undefined,
      interactive ? { interactive } : undefined,
    )
    cannedResponsesService.use(responseId).catch(() => {})
    contactsStore.clearReplyingTo()
    cannedDialogOpen.value = false
    selectedCannedResponse.value = null
    cannedParamNames.value = []
    cannedParamValues.value = {}
    await nextTick()
    scrollToBottom()
  } catch (error) {
    toast.error(sendFailureMessage(error))
  } finally {
    isSendingCanned.value = false
  }
}

function closeCannedPicker() {
  cannedPickerOpen.value = false
  cannedSearchQuery.value = ''
}

function insertEmoji(emoji: string) {
  messageInput.value += emoji
  emojiPickerOpen.value = false
}

// Template message handling
function getTemplateBodyContent(tpl: any): string {
  return tpl.body_content || ''
}

const templatePreview = computed(() => {
  if (!selectedTemplate.value) return ''
  const body = getTemplateBodyContent(selectedTemplate.value)
  return body.replace(/\{\{\s*([\w.-]+)\s*\}\}/g, (_match, key: string) => {
    const supplied = templateParamValues.value[key]
    if (supplied) return supplied
    const ctx = resolveContextToken(key)
    if (ctx !== null) return ctx
    return `{{${key}}}`
  })
})

// Show the header input only when the user has to fill it. Context-token
// names (contact_name, phone_number, …) auto-resolve and stay hidden — same
// rule body params follow via templateParamNames filtering.
const showHeaderParamInput = computed(() =>
  !!templateHeaderParamName.value &&
  !AUTO_RESOLVED_CONTEXT_TOKENS.has(templateHeaderParamName.value)
)

function extractButtonUrlParams(buttons: any[]): { index: number; text: string; value: string; type: string }[] {
  if (!buttons?.length) return []
  return buttons
    .map((btn: any, index: number) => {
      if (btn.type === 'COPY_CODE') {
        return { index, text: btn.text || 'Copy Code', value: btn.example?.[0] || '', type: 'COPY_CODE' }
      }
      if (btn.type !== 'URL' || !btn.url) return null
      const hasParams = /\{\{[^}]+\}\}/.test(btn.url)
      if (!hasParams) return null
      return { index, text: btn.text || 'URL Button', value: '', type: 'URL' }
    })
    .filter((b): b is { index: number; text: string; value: string; type: string } => b !== null)
}

function handleTemplateWithParams(template: any, paramNames: string[]) {
  selectedTemplate.value = template
  // Pre-fill body context tokens from the conversation; keep them in the
  // payload dict so the backend forwards them to Meta, but hide them from
  // the dialog so the agent doesn't have to type values we already know —
  // same pattern as canned responses (see handleCannedSelect).
  const initial: Record<string, string> = {}
  for (const name of paramNames) {
    const resolved = resolveContextToken(name)
    initial[name] = resolved ?? ''
  }
  templateParamValues.value = initial
  templateParamNames.value = paramNames.filter(n => !AUTO_RESOLVED_CONTEXT_TOKENS.has(n))

  // Identify the TEXT-header variable (max 1) and pre-fill from context.
  // Context-token names (contact_name / phone_number / agent_name / user_name)
  // resolve automatically and stay hidden from the dialog — same convention
  // as body params.
  templateHeaderParamName.value = null
  templateHeaderParamValue.value = ''
  if (template.header_type === 'TEXT' && template.header_content) {
    const m = template.header_content.match(/\{\{([^}]+)\}\}/)
    if (m) {
      const name = m[1].trim()
      templateHeaderParamName.value = name
      templateHeaderParamValue.value = resolveContextToken(name) ?? ''
    }
  }

  clearTemplateHeaderMedia()
  templateButtonUrlParams.value = extractButtonUrlParams(template.buttons)
  templateDialogOpen.value = true
}

async function sendTemplateMessage() {
  if (!contactsStore.currentContact || !selectedTemplate.value) return

  // Validate header param (separate ref so it can hold its own value even
  // when the body has a {{1}} that would otherwise collide). Auto-resolved
  // context tokens are exempt — their value comes from the conversation.
  if (showHeaderParamInput.value && !templateHeaderParamValue.value.trim()) {
    toast.error(t('chat.parameterRequired'))
    return
  }

  // Validate all body params are filled
  const missingBody = templateParamNames.value.some(n => !templateParamValues.value[n]?.trim())
  if (missingBody) {
    toast.error(t('chat.parameterRequired'))
    return
  }

  // Validate header media if required
  if (templateNeedsHeaderMedia.value && !templateHeaderFile.value) {
    toast.error(t('chat.headerMediaRequired'))
    return
  }

  // Validate all button URL params are filled
  const missingButton = templateButtonUrlParams.value.some(b => !b.value?.trim())
  if (missingButton) {
    toast.error(t('chat.parameterRequired'))
    return
  }

  // Build button params map: button index -> value
  const buttonParams: Record<string, string> | undefined =
    templateButtonUrlParams.value.length > 0
      ? Object.fromEntries(templateButtonUrlParams.value.map(b => [String(b.index), b.value]))
      : undefined

  // Header value goes in its own payload field so a positional {{1}} header
  // doesn't overwrite a positional {{1}} body parameter in the flat map.
  const headerParams: Record<string, string> | undefined =
    templateHeaderParamName.value && templateHeaderParamValue.value
      ? { [templateHeaderParamName.value]: templateHeaderParamValue.value }
      : undefined

  isSendingTemplate.value = true
  try {
    await contactsStore.sendTemplate(
      contactsStore.currentContact.id,
      selectedTemplate.value.name,
      templateParamValues.value,
      selectedAccount.value || undefined,
      templateHeaderFile.value || undefined,
      buttonParams,
      headerParams
    )
    toast.success(t('chat.templateSent'))
    templateDialogOpen.value = false
    selectedTemplate.value = null
    templateParamNames.value = []
    templateParamValues.value = {}
    templateHeaderParamName.value = null
    templateHeaderParamValue.value = ''
    clearTemplateHeaderMedia()
    templateButtonUrlParams.value = []
  } catch (error: any) {
    const message = error.response?.data?.message || t('chat.templateSendFailed')
    toast.error(message)
  } finally {
    isSendingTemplate.value = false
  }
}

// Reaction handling
const reactionPickerMessageId = ref<string | null>(null)
const quickReactionEmojis = ['👍', '❤️', '😂', '😮', '😢', '🙏']

async function sendReaction(messageId: string, emoji: string) {
  if (!contactsStore.currentContact) return

  try {
    const response = await messagesService.sendReaction(
      contactsStore.currentContact.id,
      messageId,
      emoji
    )
    // Update will come via WebSocket, but we can update locally for immediate feedback
    const data = response.data.data || response.data
    contactsStore.updateMessageReactions(messageId, data.reactions)
  } catch (error) {
    toast.error(t('chat.reactionFailed'))
  }
  reactionPickerMessageId.value = null
}

function _toggleReactionPicker(messageId: string) {
  if (reactionPickerMessageId.value === messageId) {
    reactionPickerMessageId.value = null
  } else {
    reactionPickerMessageId.value = messageId
  }
}
void _toggleReactionPicker // Suppress unused warning

function replyToMessage(message: Message) {
  composerMode.value = 'message'
  contactsStore.setReplyingTo(message)
  nextTick(() => {
    messageInputRef.value?.focus()
  })
}

// Watch for slash commands in message input
watch(messageInput, (val) => {
  if (val.startsWith('/')) {
    const query = val.slice(1) // Remove the leading /
    cannedSearchQuery.value = query
    cannedPickerOpen.value = true
  } else if (cannedPickerOpen.value) {
    // Close picker if user removes the /
    cannedPickerOpen.value = false
    cannedSearchQuery.value = ''
  }
})

async function assignContactToUser(userId: string | null) {
  if (!contactsStore.currentContact) return

  try {
    await contactsService.assign(contactsStore.currentContact.id, userId)
    toast.success(userId ? t('chat.contactAssigned') : t('chat.contactUnassigned'))
    // Update current contact with new assignment
    contactsStore.currentContact = {
      ...contactsStore.currentContact,
      assigned_user_id: userId || undefined
    }
    // Refresh contacts list
    await contactsStore.fetchContacts()
  } catch (error: any) {
    const message = error.response?.data?.message || t('chat.assignFailed')
    toast.error(message)
  }
}

async function transferToAgent(agentId: string) {
  if (!contactsStore.currentContact) return

  isTransferring.value = true
  isTransferAgentDialogOpen.value = false
  try {
    // A conversation that is already being attended is HANDED OVER (the active transfer moves to the new
    // agent); only a conversation with no attendance gets a new transfer.
    if (activeTransferId.value) {
      await chatbotService.assignTransfer(activeTransferId.value, agentId)
    } else {
      await chatbotService.createTransfer({
        contact_id: contactsStore.currentContact.id,
        whatsapp_account: (contactsStore.currentContact as any).whatsapp_account,
        agent_id: agentId,
        source: 'manual'
      })
    }
    toast.success(t('chat.transferSuccess'), {
      description: t('chat.transferSuccessDesc')
    })
    // Refresh transfers store (WebSocket will also update, but this ensures immediate sync)
    await transfersStore.fetchTransfers({ status: 'active' })
  } catch (error: any) {
    const message = error.response?.data?.message || t('chat.transferFailed')
    toast.error(message)
  } finally {
    isTransferring.value = false
  }
}

async function transferToTeam(teamId: string) {
  if (!contactsStore.currentContact) return

  isTransferring.value = true
  isTransferTeamDialogOpen.value = false
  try {
    // Same rule as above: an active attendance is handed over to the team (its strategy picks an available
    // agent, or the team's queue holds it), not duplicated.
    if (activeTransferId.value) {
      await chatbotService.assignTransfer(activeTransferId.value, null, teamId)
    } else {
      await chatbotService.createTransfer({
        contact_id: contactsStore.currentContact.id,
        whatsapp_account: (contactsStore.currentContact as any).whatsapp_account,
        team_id: teamId,
        source: 'manual'
      })
    }
    toast.success(t('chat.transferSuccess'), {
      description: t('chat.transferSuccessDesc')
    })
    await transfersStore.fetchTransfers({ status: 'active' })
  } catch (error: any) {
    const message = error.response?.data?.message || t('chat.transferFailed')
    toast.error(message)
  } finally {
    isTransferring.value = false
  }
}

async function resumeChatbot() {
  if (!activeTransferId.value) return

  const currentContactId = contactsStore.currentContact?.id
  isResuming.value = true
  try {
    await chatbotService.resumeTransfer(activeTransferId.value)
    toast.success(t('chat.resumeSuccess'), {
      description: t('chat.resumeSuccessDesc')
    })
    // Refresh transfers store to update UI
    await transfersStore.fetchTransfers({ status: 'active' })
    // Refresh contacts list (assignment may have changed)
    await contactsStore.fetchContacts()

    // Check if current contact is still in the list (may have been unassigned)
    if (currentContactId) {
      const stillExists = contactsStore.contacts.some(c => c.id === currentContactId)
      if (!stillExists) {
        // Contact no longer visible to this user, navigate away
        contactsStore.setCurrentContact(null)
        contactsStore.clearMessages()
        router.push('/chat')
      }
    }
  } catch (error: any) {
    const message = error.response?.data?.message || t('chat.resumeFailed')
    toast.error(message)
  } finally {
    isResuming.value = false
  }
}

function scrollToBottom(instant = false) {
  nextTick(() => {
    if (messagesEndRef.value) {
      messagesEndRef.value.scrollIntoView({
        behavior: instant ? 'instant' : 'smooth',
        block: 'end'
      })
    }
  })
}


function getMessageStatusIcon(status: string) {
  switch (status) {
    case 'sent':
      return Check
    case 'delivered':
      return CheckCheck
    case 'read':
      return CheckCheck
    case 'failed':
      return AlertCircle
    default:
      return Clock
  }
}

function getMessageStatusClass(status: string) {
  switch (status) {
    case 'read':
      return 'text-blue-400' // Bright blue for read
    case 'failed':
      return 'text-destructive'
    default:
      return 'text-muted-foreground' // Gray for sent/delivered
  }
}

function formatMessageTime(dateStr: string) {
  return formatDtTime(dateStr)
}

function formatContactTime(dateStr?: string) {
  if (!dateStr) return ''
  const date = new Date(dateStr)
  const now = new Date()
  const diffDays = Math.floor((now.getTime() - date.getTime()) / 86400000)

  if (diffDays === 0) {
    return formatDtTime(dateStr)
  } else if (diffDays === 1) {
    return t('chat.yesterday')
  } else if (diffDays < 7) {
    return date.toLocaleDateString(locale.value, { weekday: 'short' })
  }
  return formatDtDate(dateStr)
}

function getDateLabel(dateStr: string): string {
  const date = new Date(dateStr)
  const now = new Date()
  const today = new Date(now.getFullYear(), now.getMonth(), now.getDate())
  const messageDate = new Date(date.getFullYear(), date.getMonth(), date.getDate())
  const diffDays = Math.floor((today.getTime() - messageDate.getTime()) / 86400000)

  if (diffDays === 0) {
    return t('chat.today')
  } else if (diffDays === 1) {
    return t('chat.yesterday')
  }
  return `${date.toLocaleDateString(locale.value, { weekday: 'long' })}, ${formatDtDate(dateStr)}`
}

// Messages and internal notes in one list, ordered by time.
// Attendance markers (concluded / reopened), from the contact's status history.
interface StatusEvent { id: string; from_status: string; to_status: string; actor_type: string; actor_name?: string; reason: string; occurred_at: string }
const statusEvents = ref<StatusEvent[]>([])

async function fetchStatusEvents(contactId: string) {
  try {
    const res = await contactsService.getStatusEvents(contactId)
    if (contactsStore.currentContact?.id === contactId) statusEvents.value = (res.data.data || res.data).events || []
  } catch {
    statusEvents.value = [] // markers are a nicety: the conversation works without them
  }
}

// Refetched when the contact changes or its status moves (from here, another agent, or automatically).
watch(
  () => [contactsStore.currentContact?.id, contactsStore.currentContact?.contact_status] as const,
  ([id], prev) => {
    if (id !== prev?.[0]) statusEvents.value = []
    if (id) fetchStatusEvents(id)
  },
  { immediate: true },
)

// Protocols (occurrences) opened for this contact also mark the conversation, with a link to the protocol.
const occurrencesStore = useOccurrencesStore()
const canReadOccurrences = computed(() => authStore.hasPermission('occurrences', 'read'))
const canOpenProtocol = computed(() => authStore.hasPermission('occurrences', 'write'))
const isProtocolOpen = ref(false)
watch(
  () => contactsStore.currentContact?.id,
  (id) => {
    if (id && canReadOccurrences.value) occurrencesStore.fetchContactOccurrences(id).catch(() => {})
  },
  { immediate: true },
)
const protocolMarkers = computed(() => occurrencesStore.contactOccurrences
  .filter((o) => o.contact_id === contactsStore.currentContact?.id)
  .map((o) => ({
    id: `protocol-${o.id}`,
    created_at: o.opened_at,
    icon: FileText,
    text: t('chat.markerProtocolOpened', { number: o.protocol_number }),
    to: `/crm/occurrences/${o.id}`,
  })))

const statusMarkers = computed(() => statusEvents.value.flatMap((e) => {
  const who = e.actor_name || ''
  let text = ''
  if (e.to_status === 'resolved') {
    text = who ? t('chat.markerResolvedBy', { name: who }) : t('chat.markerResolvedAuto')
  } else if (e.from_status === 'resolved') {
    text = e.reason === 'inbound_reopen' ? t('chat.markerReopenedByCustomer')
      : who ? t('chat.markerReopenedBy', { name: who }) : t('chat.markerReopened')
  }
  return text ? [{ id: e.id, created_at: e.occurred_at, icon: e.to_status === 'resolved' ? CheckCircle2 : RotateCcw, text, to: '' }] : []
}))

const timeline = computed(() =>
  buildTimeline(contactsStore.messages, notesStore.notes, contactsStore.hasMoreMessages, [...statusMarkers.value, ...protocolMarkers.value]))

function timelineAt(item: TimelineItem): string {
  return item.kind === 'message' ? item.message.created_at : item.kind === 'note' ? item.note.created_at : item.marker.created_at
}

function shouldShowDateSeparator(index: number): boolean {
  if (index === 0) return true
  const currentDate = new Date(timelineAt(timeline.value[index]))
  const prevDate = new Date(timelineAt(timeline.value[index - 1]))
  return currentDate.toDateString() !== prevDate.toDateString()
}

function getMessageContent(message: Message): string {
  if (message.message_type === 'text') {
    return message.content?.body || ''
  }
  if (message.message_type === 'button_reply' || message.message_type === 'nfm_reply') {
    // Button/flow reply stores the response text in content
    if (typeof message.content === 'string') {
      return message.content
    }
    return message.content?.body || ''
  }
  if (message.message_type === 'interactive' || message.message_type === 'flow') {
    // Interactive/flow messages store body text in content (string) or content.body or interactive_data.body
    if (typeof message.content === 'string') {
      return message.content
    }
    if (message.interactive_data?.body) {
      return message.interactive_data.body
    }
    return message.content?.body || '[Interactive Message]'
  }
  // For media messages, return caption if available (media is displayed inline)
  if (message.message_type === 'image' || message.message_type === 'video' || message.message_type === 'sticker') {
    return message.content?.body || ''
  }
  if (message.message_type === 'audio') {
    return '' // Audio doesn't have captions
  }
  if (message.message_type === 'document') {
    return message.content?.body || ''
  }
  if (message.message_type === 'template') {
    // Show actual content if available (campaign messages), otherwise fallback
    return message.content?.body || '[Template Message]'
  }
  if (message.message_type === 'location') {
    return '' // Location is displayed as a map/card, not text
  }
  if (message.message_type === 'contacts') {
    return '' // Contacts are displayed as a card, not text
  }
  if (message.message_type === 'unsupported') {
    return '' // Displayed as a visual card, not text
  }
  return '[Message]'
}

interface LocationData {
  latitude: number
  longitude: number
  name?: string
  address?: string
}

interface ContactData {
  name: string
  phones?: string[]
}

function getLocationData(message: Message): LocationData | null {
  if (message.message_type !== 'location') return null
  try {
    // Content is stored as JSON string in body
    const body = message.content?.body || message.content
    if (typeof body === 'string') {
      return JSON.parse(body)
    }
    return body as LocationData
  } catch {
    return null
  }
}

function getContactsData(message: Message): ContactData[] {
  if (message.message_type !== 'contacts') return []
  try {
    // Content is stored as JSON string in body
    const body = message.content?.body || message.content
    if (typeof body === 'string') {
      return JSON.parse(body)
    }
    return body as ContactData[]
  } catch {
    return []
  }
}

function getGoogleMapsUrl(location: LocationData): string {
  return `https://www.google.com/maps?q=${location.latitude},${location.longitude}`
}

function getInteractiveButtons(message: Message): Array<{ id: string; title: string; type: string; url: string }> {
  if (!message.interactive_data) {
    return []
  }
  // Support both interactive and template messages with buttons
  if (message.message_type !== 'interactive' && message.message_type !== 'template') {
    return []
  }
  // Handle both "buttons" (<=3) and "rows" (>3 list format)
  const items = message.interactive_data.buttons || message.interactive_data.rows
  if (!items || !Array.isArray(items)) {
    return []
  }
  return items.map((btn: any) => ({
    id: btn.reply?.id || btn.id || '',
    title: btn.reply?.title || btn.title || btn.text || '',
    type: btn.type || 'QUICK_REPLY',
    url: btn.url || ''
  }))
}

interface CTAUrlData {
  type: 'cta_url'
  body: string
  button_text: string
  url: string
}

function getCTAUrlData(message: Message): CTAUrlData | null {
  if (message.message_type !== 'interactive' || !message.interactive_data) {
    return null
  }
  if (message.interactive_data.type !== 'cta_url') {
    return null
  }
  return {
    type: 'cta_url',
    body: message.interactive_data.body || '',
    button_text: (message.interactive_data as any).button_text || 'Open',
    url: (message.interactive_data as any).url || ''
  }
}

interface VoiceCallData {
  display_text: string
  ttl_minutes?: number
}

function getVoiceCallData(message: Message): VoiceCallData | null {
  if (message.message_type !== 'interactive' || !message.interactive_data) {
    return null
  }
  if (message.interactive_data.type !== 'voice_call') {
    return null
  }
  return {
    display_text: (message.interactive_data as any).display_text || 'Call',
    ttl_minutes: (message.interactive_data as any).ttl_minutes,
  }
}

function getFlowButtonText(message: Message): string | null {
  if (message.message_type !== 'flow') {
    return null
  }
  if (!message.interactive_data) {
    return null
  }
  return (message.interactive_data as any).button_text || 'Open'
}

function isMediaMessage(message: Message): boolean {
  return ['image', 'video', 'audio', 'document'].includes(message.message_type)
}

function getMediaUrl(message: Message): string {
  if (!message.media_url) return ''
  const basePath = ((window as any).__BASE_PATH__ ?? '').replace(/\/$/, '')
  const released = mediaReleased[message.id]
  return `${basePath}/api/media/${message.id}${released ? `?r=${released}` : ''}`
}

// Every media attachment in the open conversation, in chronological order, that
// the in-app viewer can show (images, stickers, video, documents/PDF, plus
// template header media). This is the gallery the lightbox pages through.
const viewableMedia = computed(() =>
  contactsStore.messages.filter(
    m =>
      !!m.media_url &&
      (['image', 'sticker', 'video', 'document'].includes(m.message_type) ||
        m.message_type === 'template'),
  ),
)

// Only PDFs gain anything from the lightbox — docx/xlsx/zip have no inline
// viewer, so routing them through the modal would just add a click before the
// same download. Those bubbles keep their one-click download link; the viewer
// still shows them (with a download card) when paging through the gallery.
function isPreviewableDocument(message: Message): boolean {
  const mime = message.media_mime_type || ''
  const name = (message.media_filename || '').toLowerCase()
  return mime.includes('pdf') || name.endsWith('.pdf')
}

// Open the in-app viewer at the clicked attachment instead of a new browser tab.
function openMediaPreview(message: Message) {
  const idx = viewableMedia.value.findIndex(m => m.id === message.id)
  if (idx === -1) return
  mediaViewerIndex.value = idx
  mediaViewerOpen.value = true
}

function handleImageError(event: Event) {
  const img = event.target as HTMLImageElement
  img.style.display = 'none'
}

function handleMediaError(event: Event, mediaType: string) {
  console.error(`Failed to load ${mediaType}:`, event)
}

// File upload functions
function openFilePicker() {
  fileInputRef.value?.click()
}

async function handleFileSelect(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = '' // reset so the same file can be selected again
  if (!file) return

  // Validate file type
  const allowedTypes = ['image/', 'video/', 'audio/', 'application/pdf', 'application/msword', 'application/vnd.openxmlformats-officedocument']
  const isAllowed = allowedTypes.some(type => file.type.startsWith(type))
  if (!isAllowed) {
    toast.error(t('chat.unsupportedFileType'), {
      description: t('chat.unsupportedFileTypeDesc')
    })
    return
  }

  // Compress images client-side so they fit the Cloud API's 5 MB image limit
  // (Meta accepts only jpeg/png for `image` messages). No-op for non-images.
  let outFile = file
  if (file.type.startsWith('image/')) {
    try {
      outFile = await compressImage(file)
    } catch {
      outFile = file
    }
  }

  // Per-type size validation: images 5 MB (Meta's limit), other media 14.5 MB
  // (under the 15 MB fasthttp request body cap).
  const type = getMediaType(outFile.type)
  const maxSize = type === 'image' ? 5 * 1024 * 1024 : 14.5 * 1024 * 1024
  if (outFile.size > maxSize) {
    toast.error(t('chat.fileTooLarge'), {
      description: type === 'image' ? t('chat.fileTooLargeImage') : t('chat.fileTooLargeMedia')
    })
    return
  }

  selectedFile.value = outFile
  mediaCaption.value = ''

  // Create preview URL for images and videos
  if (outFile.type.startsWith('image/') || outFile.type.startsWith('video/')) {
    filePreviewUrl.value = URL.createObjectURL(outFile)
  } else {
    filePreviewUrl.value = null
  }

  isMediaDialogOpen.value = true
}

function closeMediaDialog() {
  isMediaDialogOpen.value = false
  if (filePreviewUrl.value) {
    URL.revokeObjectURL(filePreviewUrl.value)
    filePreviewUrl.value = null
  }
  selectedFile.value = null
  mediaCaption.value = ''
}

function getMediaType(mimeType: string): string {
  if (mimeType.startsWith('image/')) return 'image'
  if (mimeType.startsWith('video/')) return 'video'
  if (mimeType.startsWith('audio/')) return 'audio'
  return 'document'
}

async function sendMediaMessage() {
  if (!selectedFile.value || !contactsStore.currentContact) return

  isUploadingMedia.value = true
  try {
    const formData = new FormData()
    formData.append('file', selectedFile.value)
    formData.append('contact_id', contactsStore.currentContact.id)
    formData.append('type', getMediaType(selectedFile.value.type))
    if (mediaCaption.value.trim()) {
      formData.append('caption', mediaCaption.value.trim())
    }
    if (selectedAccount.value) {
      formData.append('whatsapp_account', selectedAccount.value)
    }

    const basePath = ((window as any).__BASE_PATH__ ?? '').replace(/\/$/, '')
    const response = await fetch(`${basePath}/api/messages/media`, {
      method: 'POST',
      credentials: 'include',
      headers: getRequestHeaders({ csrf: true }),
      body: formData
    })

    if (!response.ok) {
      const error = await response.json()
      throw new Error(error.message || 'Failed to send media')
    }

    const result = await response.json()

    // Add the message to the store (addMessage has duplicate checking for WebSocket)
    if (result.data) {
      contactsStore.addMessage(result.data)
      scrollToBottom()
    }

    toast.success(t('chat.mediaSent'))
    closeMediaDialog()
  } catch (error: any) {
    toast.error(t('chat.mediaFailed'), {
      description: error.message || t('chat.mediaFailedDesc')
    })
  } finally {
    isUploadingMedia.value = false
  }
}
</script>

<template>
  <div ref="layoutRoot" class="relative flex h-full bg-[#0a0a0b] light:bg-gray-50">
    <!-- Status rail (Bitrix's All / Tasks / CoPilot column) — desktop only;
         mobile keeps the pills inside the list header. -->
    <ConversationStatusFilter
      v-if="!isMobile"
      rail
      :model-value="contactsStore.statusFilter"
      :new-count="contactsStore.newCount"
      @update:model-value="contactsStore.setStatusFilter"
    />

    <!-- Contacts List — on mobile, this pane takes the full screen and
         hides once a contact is selected (Chat Area below takes over). -->
    <div
      v-if="!isMobile || !contactsStore.currentContact"
      class="relative border-r border-white/[0.08] light:border-gray-200 flex flex-col bg-[#0a0a0b] light:bg-white"
      :class="isMobile && 'w-full'"
      :style="!isMobile && { width: contactsWidth + 'px', minWidth: CONTACTS_MIN_WIDTH + 'px' }"
    >
      <!-- Drag-to-resize handle (right edge) — desktop only, the mobile pane is always full-width -->
      <div
        v-if="!isMobile"
        class="absolute top-0 right-0 z-20 h-full w-1 cursor-col-resize select-none transition-colors hover:bg-emerald-500/40"
        :class="{ 'bg-emerald-500/50': isResizingContacts }"
        role="separator"
        aria-orientation="vertical"
        :aria-label="$t('chat.resizeContacts')"
        @mousedown.prevent="startContactsResize"
      ></div>
      <!-- Search Header -->
      <div class="p-2 border-b border-white/[0.08] light:border-gray-200">
        <div class="flex items-center gap-2">
          <div class="relative flex-1">
            <Search class="absolute left-2.5 top-1/2 -translate-y-1/2 h-3.5 w-3.5 text-white/40 light:text-gray-400" />
            <Input
              v-model="contactsStore.searchQuery"
              :placeholder="$t('chat.searchContacts') + '...'"
              class="pl-8 h-8 text-sm bg-white/[0.04] border-white/[0.1] text-white placeholder:text-white/40 light:bg-gray-50 light:border-gray-200 light:text-gray-900 light:placeholder:text-gray-400"
            />
          </div>
          <!-- Add Contact -->
          <Tooltip v-if="canWriteContacts">
            <TooltipTrigger as-child>
              <Button
                variant="ghost"
                size="icon"
                :aria-label="$t('chat.addContact')"
                class="h-8 w-8 shrink-0 text-white/40 hover:text-white hover:bg-white/[0.08] light:text-gray-500 light:hover:text-gray-900 light:hover:bg-gray-100"
                @click="openAddContactDialog"
              >
                <UserPlus class="h-4 w-4" />
              </Button>
            </TooltipTrigger>
            <TooltipContent>{{ $t('chat.addContact') }}</TooltipContent>
          </Tooltip>
          <!-- Tag Filter -->
          <Popover v-model:open="isTagFilterOpen">
            <PopoverTrigger as-child>
              <Button
                variant="ghost"
                size="icon"
                class="h-8 w-8 shrink-0 relative"
                :aria-label="$t('chat.filterByTags')"
                :class="contactsStore.selectedTags.length > 0 ? 'text-emerald-400 bg-emerald-500/10' : 'text-white/40 hover:text-white hover:bg-white/[0.08] light:text-gray-500 light:hover:text-gray-900 light:hover:bg-gray-100'"
              >
                <Filter class="h-4 w-4" />
                <span v-if="contactsStore.selectedTags.length > 0" class="absolute -top-1 -right-1 h-4 w-4 rounded-full bg-emerald-500 text-[10px] text-white flex items-center justify-center">
                  {{ contactsStore.selectedTags.length }}
                </span>
              </Button>
            </PopoverTrigger>
            <PopoverContent align="end" class="w-56 p-2">
              <div class="space-y-2">
                <div class="flex items-center justify-between px-1">
                  <span class="text-sm font-medium">{{ $t('chat.filterByTags') }}</span>
                  <Button
                    v-if="contactsStore.selectedTags.length > 0"
                    variant="ghost"
                    size="sm"
                    class="h-6 px-2 text-xs"
                    @click="clearTagFilter"
                  >
                    {{ $t('common.clear') }}
                  </Button>
                </div>
                <Separator />
                <div v-if="tagsStore.tags.length === 0" class="py-2 text-center text-sm text-muted-foreground">
                  {{ $t('chat.noTagsAvailable') }}
                </div>
                <div v-else class="space-y-1 max-h-48 overflow-y-auto">
                  <button
                    v-for="tag in tagsStore.tags"
                    :key="tag.name"
                    class="w-full flex items-center gap-2 px-2 py-1.5 rounded-md text-sm hover:bg-white/[0.08] light:hover:bg-gray-100 transition-colors"
                    :class="contactsStore.selectedTags.includes(tag.name) && 'bg-white/[0.08] light:bg-gray-100'"
                    @click="toggleTagFilter(tag.name)"
                  >
                    <span :class="['w-2 h-2 rounded-full shrink-0', getTagColorClass(tag.color).split(' ')[0]]" />
                    <span class="flex-1 text-left truncate">{{ tag.name }}</span>
                    <Check
                      v-if="contactsStore.selectedTags.includes(tag.name)"
                      class="h-4 w-4 text-emerald-400 shrink-0"
                    />
                  </button>
                </div>
              </div>
            </PopoverContent>
          </Popover>
        </div>
        <!-- Active tag filters -->
        <div v-if="contactsStore.selectedTags.length > 0" class="flex flex-wrap gap-1 mt-2">
          <TagBadge
            v-for="tagName in contactsStore.selectedTags"
            :key="tagName"
            :color="tagsStore.getTagByName(tagName)?.color"
            class="cursor-pointer hover:opacity-80"
            @click="toggleTagFilter(tagName)"
          >
            {{ tagName }}
            <X class="h-3 w-3 ml-1" />
          </TagBadge>
        </div>
      </div>

      <!-- Status filter (mobile; desktop uses the rail) -->
      <ConversationStatusFilter
        v-if="isMobile"
        :model-value="contactsStore.statusFilter"
        :new-count="contactsStore.newCount"
        @update:model-value="contactsStore.setStatusFilter"
      />

      <!-- Contacts -->
      <ScrollArea :ref="(el: any) => contactsScroll.scrollAreaRef.value = el" orientation="vertical" class="flex-1">
        <div class="py-1 w-full">
          <!-- Pinned group: header, the pinned rows, a hairline, then the rest.
               No group while searching (a search is one flat result list; the
               pin mark on the row still says which ones are pinned). -->
          <div v-if="pinnedGroup.length" role="group" :aria-label="$t('chat.pinnedGroupLabel')">
            <div class="flex items-center gap-1.5 px-3 pb-1 pt-1.5 text-[11px] tracking-wide text-white/50 light:text-gray-500">
              <Pin class="h-3 w-3" aria-hidden="true" />
              <span class="font-medium">{{ $t('chat.pinnedSection') }}</span>
              <span
                v-if="pinnedCounterVisible"
                data-testid="pinned-counter"
                class="ml-auto text-white/40 light:text-gray-500"
                :aria-label="$t('chat.pinnedCounterLabel', { n: pinnedGroup.length, max: MAX_PINNED })"
              >{{ pinnedGroup.length }}/{{ MAX_PINNED }}</span>
            </div>
            <ConversationListItem
              v-for="contact in pinnedGroup"
              :key="contact.id"
              :contact="contact"
              :active="contactsStore.currentContact?.id === contact.id"
              :format-time="formatContactTime"
              :get-initials="getInitials"
              :get-avatar-gradient="getAvatarGradient"
              @click="handleContactClick(contact)"
              @toggle-pin="togglePin"
            />
            <div v-if="restGroup.length" data-testid="pinned-divider" class="mx-3 my-1 border-t border-white/[0.12] light:border-gray-300" role="separator" />
          </div>
          <ConversationListItem
            v-for="contact in restGroup"
            :key="contact.id"
            :contact="contact"
            :active="contactsStore.currentContact?.id === contact.id"
            :format-time="formatContactTime"
            :get-initials="getInitials"
            :get-avatar-gradient="getAvatarGradient"
            @click="handleContactClick(contact)"
            @toggle-pin="togglePin"
          />

          <!-- Loading indicator for infinite scroll -->
          <div v-if="contactsStore.isLoadingMoreContacts" class="p-3 text-center">
            <Loader2 class="h-5 w-5 mx-auto animate-spin text-white/40 light:text-gray-400" />
          </div>

          <div v-if="contactsStore.sortedContacts.length === 0" class="p-3 text-center text-white/40 light:text-gray-500">
            <User class="h-6 w-6 mx-auto mb-1.5 opacity-50" />
            <p class="text-sm">{{ $t('chat.noContacts') }}</p>
          </div>
        </div>
      </ScrollArea>
    </div>

    <!-- Chat Area — on mobile, only rendered once a contact is picked (the
         Contacts List above takes the full screen otherwise), and hidden in
         turn once isInfoPanelOpen hands the screen to ContactInfoPanel. -->
    <div
      v-if="!isMobile || contactsStore.currentContact"
      ref="chatColumn"
      class="relative min-w-0 flex-1 flex flex-col bg-[#0f0f10] light:bg-gray-50"
      :class="isMobile && contactsStore.currentContact && isInfoPanelOpen && 'hidden'"
      :style="!isMobile && { minWidth: chatMinWidth + 'px' }"
    >
      <!-- No Contact Selected -->
      <div
        v-if="!contactsStore.currentContact"
        class="flex-1 flex items-center justify-center text-white/40 light:text-gray-500"
      >
        <div class="text-center">
          <div class="h-16 w-16 rounded-2xl bg-gradient-to-br from-emerald-500 to-green-600 flex items-center justify-center mx-auto mb-4 shadow-lg shadow-emerald-500/20">
            <Send class="h-8 w-8 text-white" />
          </div>
          <h3 class="font-medium text-lg mb-1 text-white light:text-gray-900">{{ $t('chat.selectConversation') }}</h3>
          <p class="text-sm text-white/50 light:text-gray-500">{{ $t('chat.chooseContact') }}</p>
        </div>
      </div>

      <!-- Chat Interface -->
      <template v-else>
        <!-- Chat Header -->
        <div class="chat-header h-14 flex-shrink-0 px-4 max-md:px-2 max-md:h-auto max-md:flex-wrap max-md:py-1 border-b border-white/[0.08] light:border-gray-200 flex items-center justify-between bg-[#0f0f10] light:bg-white">
          <div class="flex min-w-0 items-center gap-2 max-md:w-full">
            <Button
              v-if="isMobile"
              variant="ghost"
              size="icon"
              class="h-8 w-8 -ml-2 shrink-0 text-white/50 hover:text-white hover:bg-white/[0.08] light:text-gray-500 light:hover:text-gray-900 light:hover:bg-gray-100"
              :aria-label="$t('common.back')"
              @click="handleMobileBack"
            >
              <ArrowLeft class="h-4 w-4" />
            </Button>
            <Avatar class="h-8 w-8 shrink-0 ring-2 ring-white/[0.1] light:ring-gray-200">
              <AvatarImage :src="contactsStore.currentContact.avatar_url" />
              <AvatarFallback :class="'text-xs bg-gradient-to-br text-white ' + getAvatarGradient(contactsStore.currentContact.name || contactsStore.currentContact.phone_number)">
                {{ getInitials(contactsStore.currentContact.name || contactsStore.currentContact.phone_number) }}
              </AvatarFallback>
            </Avatar>
            <div class="min-w-0">
              <div class="flex items-center gap-1.5">
                <p class="truncate text-sm font-medium text-white light:text-gray-900">
                  {{ contactsStore.currentContact.name || contactsStore.currentContact.phone_number }}
                </p>
                <Badge v-if="activeTransferId" class="text-[10px] h-5 bg-orange-500/20 text-orange-400 light:bg-orange-100 light:text-orange-700">
                  {{ $t('chat.paused') }}
                </Badge>
                <Badge v-if="contactsStore.currentContact?.marketing_opt_out" class="text-[10px] h-5 bg-red-500/20 text-red-400 light:bg-red-100 light:text-red-700" :title="$t('chat.marketingOptOut')">
                  {{ $t('chat.marketingOptOut', 'Marketing Opt-out') }}
                </Badge>
              </div>
              <p class="flex min-w-0 items-center gap-1.5 text-[11px] text-white/50 light:text-gray-500">
                <!-- Where the attendance stands, in words: new agents could not tell it from the icons -->
                <span
                  data-testid="conversation-state"
                  class="shrink-0 rounded-full px-1.5 py-px font-medium"
                  :class="conversationState.tone"
                  :aria-label="$t('chat.conversationStatus', { status: conversationState.label })"
                >{{ conversationState.label }}</span>
                <span class="truncate">{{ contactsStore.currentContact.phone_number }}</span>
              </p>
            </div>
          </div>
          <div class="flex shrink-0 items-center gap-1 max-md:w-full max-md:flex-wrap max-md:justify-end">
            <CallButton
              v-if="contactsStore.currentContact?.phone_number && selectedAccount && isBusinessCallingEnabled"
              :contact-id="contactsStore.currentContact.id"
              :contact-phone="contactsStore.currentContact.phone_number"
              :contact-name="contactsStore.currentContact.name || contactsStore.currentContact.phone_number"
              :whatsapp-account="selectedAccount"
            />
            <Tooltip v-if="phoneNumberToDial">
              <TooltipTrigger as-child>
                <Button variant="ghost" size="icon" class="h-8 w-8 text-white/50 hover:text-white hover:bg-white/[0.08] light:text-gray-500 light:hover:text-gray-900 light:hover:bg-gray-100" :disabled="softphone.callState !== 'idle'" :aria-label="$t('phone.callByPhone')" data-testid="chat-phone-call" @click="softphone.dial(phoneNumberToDial, { name: contactsStore.currentContact.name, contactId: contactsStore.currentContact.id })">
                  <PhoneOutgoing class="h-4 w-4" aria-hidden="true" />
                </Button>
              </TooltipTrigger>
              <TooltipContent>{{ $t('phone.callByPhone') }}</TooltipContent>
            </Tooltip>
            <!-- Custom Action Buttons -->
            <Tooltip v-for="action in customActions" :key="action.id">
              <TooltipTrigger as-child>
                <Button
                  variant="ghost"
                  size="icon"
                  class="h-8 w-8 text-white/50 hover:text-white hover:bg-white/[0.08] light:text-gray-500 light:hover:text-gray-900 light:hover:bg-gray-100"
                  :disabled="executingActionId === action.id"
                  :aria-label="action.name"
                  @click="executeCustomAction(action)"
                >
                  <Loader2 v-if="executingActionId === action.id" class="h-4 w-4 animate-spin" />
                  <component v-else :is="getActionIcon(action.icon)" class="h-4 w-4" />
                </Button>
              </TooltipTrigger>
              <TooltipContent>{{ action.name }}</TooltipContent>
            </Tooltip>
            <!-- Pin for the open conversation: the touch alternative to the list's
                 hover action. 44px target on coarse pointers. -->
            <Tooltip>
              <TooltipTrigger as-child>
                <Button
                  variant="ghost"
                  size="icon"
                  data-testid="header-pin-toggle"
                  class="h-8 w-8 [@media(pointer:coarse)]:h-11 [@media(pointer:coarse)]:w-11 text-white/50 hover:text-white hover:bg-white/[0.08] light:text-gray-500 light:hover:text-gray-900 light:hover:bg-gray-100"
                  :class="isCurrentPinned && 'text-white light:text-gray-900'"
                  :aria-pressed="isCurrentPinned"
                  :aria-label="isCurrentPinned ? $t('chat.unpinConversation') : $t('chat.pinConversation')"
                  @click="contactsStore.currentContact && togglePin(contactsStore.currentContact)"
                >
                  <Pin class="h-4 w-4" :class="isCurrentPinned && 'fill-current'" aria-hidden="true" />
                </Button>
              </TooltipTrigger>
              <TooltipContent>{{ isCurrentPinned ? $t('chat.unpinConversation') : $t('chat.pinConversation') }}</TooltipContent>
            </Tooltip>
            <!-- Labelled, not icon-only: resolving a conversation is a
                 consequential action and deserves a visible name. -->
            <Button
              v-if="canChangeStatus"
              variant="ghost"
              size="sm"
              class="h-8 gap-1.5 px-2.5 text-xs font-medium"
              :class="isConversationResolved
                ? 'text-white/60 hover:text-white hover:bg-white/[0.08] light:text-gray-500 light:hover:text-gray-900 light:hover:bg-gray-100'
                : 'bg-emerald-600 text-white hover:bg-emerald-500 hover:text-white light:bg-emerald-600 light:text-white light:hover:bg-emerald-700'"
              :disabled="isChangingStatus"
              :aria-label="isConversationResolved ? $t('chat.reopenConversation') : $t('chat.resolveConversation')"
              :title="isConversationResolved ? $t('chat.reopenConversation') : $t('chat.resolveConversation')"
              @click="onStatusButton"
            >
              <component :is="isConversationResolved ? RotateCcw : CheckCircle2" class="h-4 w-4" />
              <!-- Always a word: the full one when the header is wide, the short one when it is narrow (phone, or side panels open). -->
              <span class="chat-header-label">{{ isConversationResolved ? $t('chat.reopenConversation') : $t('chat.resolveConversation') }}</span>
              <span class="chat-header-label-short">{{ isConversationResolved ? $t('chat.reopenShort') : $t('chat.resolveShort') }}</span>
            </Button>
            <!-- Internal notes: a list to read them all here; the notes themselves are in the timeline -->
            <NotesListPopover :contact-id="contactsStore.currentContact.id" @jump="jumpToNote">
              <Button
                variant="ghost"
                size="icon"
                id="notes-button"
                class="h-8 w-8 relative text-white/50 hover:text-white hover:bg-white/[0.08] light:text-gray-500 light:hover:text-gray-900 light:hover:bg-gray-100 data-[state=open]:bg-amber-500/10 data-[state=open]:text-amber-400 light:data-[state=open]:bg-amber-50 light:data-[state=open]:text-amber-600"
                :aria-label="$t('chat.internalNotes')"
                :title="$t('chat.internalNotes')"
              >
                <StickyNote class="h-4 w-4" aria-hidden="true" />
                <span
                  v-if="notesStore.notes.length > 0"
                  id="notes-badge"
                  class="absolute -top-0.5 -right-0.5 h-4 min-w-[16px] rounded-full bg-amber-500 text-[10px] text-white flex items-center justify-center px-1"
                >
                  {{ notesStore.notes.length }}
                </span>
              </Button>
            </NotesListPopover>
            <Tooltip>
              <TooltipTrigger as-child>
                <Button
                  variant="ghost"
                  size="icon"
                  id="info-button"
                  class="h-8 w-8 text-white/50 hover:text-white hover:bg-white/[0.08] light:text-gray-500 light:hover:text-gray-900 light:hover:bg-gray-100"
                  :class="isInfoPanelOpen && 'bg-white/[0.08] text-white light:bg-gray-100 light:text-gray-900'"
                  :aria-label="$t('chat.contactInfo')"
                  :aria-pressed="isInfoPanelOpen"
                  @click="isInfoPanelOpen = !isInfoPanelOpen"
                >
                  <Info class="h-4 w-4" aria-hidden="true" />
                </Button>
              </TooltipTrigger>
              <TooltipContent>{{ $t('chat.contactInfo') }}</TooltipContent>
            </Tooltip>
            <DropdownMenu>
              <DropdownMenuTrigger as-child>
                <Button variant="ghost" size="icon" class="h-8 w-8 text-white/50 hover:text-white hover:bg-white/[0.08] light:text-gray-500 light:hover:text-gray-900 light:hover:bg-gray-100" :aria-label="$t('chat.contactOptions')">
                  <MoreVertical class="h-4 w-4" aria-hidden="true" />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" class="w-72">
                <DropdownMenuLabel class="text-xs font-normal text-muted-foreground">{{ $t('chat.menuOwnerGroup') }}</DropdownMenuLabel>
                <DropdownMenuItem v-if="canAssignContacts" class="items-start" @click="isAssignDialogOpen = true">
                  <UserPlus class="mr-2 mt-0.5 h-4 w-4 shrink-0" />
                  <div>
                    <div>{{ $t('chat.assignToAgent') }}</div>
                    <div class="text-xs text-muted-foreground">{{ $t('chat.assignToAgentHint') }}</div>
                  </div>
                </DropdownMenuItem>
                <DropdownMenuItem class="items-start" :disabled="isTransferring" @click="openTransferAgentDialog">
                  <UserX class="mr-2 mt-0.5 h-4 w-4 shrink-0" />
                  <div>
                    <div>{{ $t('chat.transferToAgent') }}</div>
                    <div class="text-xs text-muted-foreground">{{ $t('chat.transferToAgentHint') }}</div>
                  </div>
                </DropdownMenuItem>
                <DropdownMenuItem class="items-start" :disabled="isTransferring" @click="openTransferTeamDialog">
                  <Users class="mr-2 mt-0.5 h-4 w-4 shrink-0" />
                  <div>
                    <div>{{ $t('chat.transferToTeam') }}</div>
                    <div class="text-xs text-muted-foreground">{{ $t('chat.transferToTeamHint') }}</div>
                  </div>
                </DropdownMenuItem>
                <!-- Ends the attendance and releases the contact: last, apart, in red, and only after a confirmation.
                     It used to be a one-click ▶ in the header that new agents took for "start". -->
                <template v-if="activeTransferId">
                  <DropdownMenuSeparator />
                  <DropdownMenuLabel class="text-xs font-normal text-muted-foreground">{{ $t('chat.menuEndGroup') }}</DropdownMenuLabel>
                  <DropdownMenuItem
                    data-testid="return-to-bot"
                    class="items-start text-destructive focus:text-destructive"
                    :disabled="isResuming"
                    @click="isReturnToBotOpen = true"
                  >
                    <Bot class="mr-2 mt-0.5 h-4 w-4 shrink-0" />
                    <div>
                      <div>{{ $t('chat.returnToBot') }}</div>
                      <div class="text-xs opacity-80">{{ $t('chat.returnToBotHint') }}</div>
                    </div>
                  </DropdownMenuItem>
                </template>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        </div>

        <!-- Account Tabs (shown when contact has messages from multiple WhatsApp accounts) -->
        <div
          v-if="orgAccounts.length > 1 && selectedAccount"
          class="flex-shrink-0 overflow-x-auto px-4 max-md:px-2 py-2 border-b border-white/[0.08] light:border-gray-200 bg-[#0a0a0b] light:bg-gray-50"
        >
          <div class="inline-flex items-center gap-1 rounded-lg bg-white/[0.06] light:bg-gray-100 p-1">
            <button
              v-for="acct in orgAccounts"
              :key="acct.name"
              :class="[
                'rounded-md px-3 py-1 text-xs font-medium whitespace-nowrap transition-all',
                acct.name === selectedAccount
                  ? 'bg-emerald-600 text-white shadow-sm'
                  : 'bg-white/[0.08] text-white/70 hover:text-white/90 hover:bg-white/[0.12] light:bg-gray-200 light:text-gray-600 light:hover:text-gray-800 light:hover:bg-gray-300'
              ]"
              @click="switchAccount(acct.name)"
            >
              {{ acct.name }}
            </button>
          </div>
        </div>

        <!-- Messages -->
        <div class="relative flex-1 min-h-0 overflow-hidden">
          <!-- Loading overlay while switching contacts / loading the first page -->
          <Spinner v-if="contactsStore.isLoadingMessages" overlay />

          <!-- Sticky date header -->
          <Transition name="sticky-date">
            <div
              v-if="showStickyDate"
              class="absolute top-2 left-1/2 -translate-x-1/2 z-10 px-3 py-1 bg-white/[0.08] light:bg-gray-200 backdrop-blur-sm rounded-full text-[11px] text-white/50 light:text-gray-600 font-medium shadow-sm"
            >
              {{ stickyDate }}
            </div>
          </Transition>

          <ScrollArea :ref="(el: any) => messagesScroll.scrollAreaRef.value = el" orientation="vertical" class="h-full p-3 chat-background">
            <div class="space-y-2">
              <!-- Loading indicator for older messages -->
              <div v-if="contactsStore.isLoadingOlderMessages" class="flex justify-center py-2">
                <div class="flex items-center gap-2 text-white/40 light:text-gray-500 text-sm">
                  <div class="h-4 w-4 animate-spin rounded-full border-2 border-current border-t-transparent" />
                  <span>{{ $t('chat.loadingOlderMessages') }}...</span>
                </div>
              </div>
              <!-- Messages and internal notes, in one timeline ordered by time (see buildTimeline) -->
              <template
                v-for="(item, ti) in timeline"
                :key="item.kind === 'message' ? item.message.id : item.kind === 'note' ? `note-${item.note.id}` : `status-${item.marker.id}`"
              >
                <!-- Date separator -->
                <div
                  v-if="shouldShowDateSeparator(ti)"
                  class="flex items-center justify-center my-4"
                  :data-date-separator="getDateLabel(timelineAt(item))"
                >
                  <div class="px-3 py-1 bg-white/[0.06] light:bg-gray-200 rounded-full text-[11px] text-white/40 light:text-gray-600 font-medium">
                    {{ getDateLabel(timelineAt(item)) }}
                  </div>
                </div>

                <NoteBubble v-if="item.kind === 'note'" :note="item.note" :contact-id="contactsStore.currentContact!.id" />

                <!-- Marker, like the date separator: "concluded by X · 14:32", "reopened", "protocol N opened" (a link) -->
                <div v-else-if="item.kind === 'status'" class="flex items-center justify-center my-3" data-testid="status-marker">
                  <component
                    :is="item.marker.to ? 'RouterLink' : 'div'"
                    :to="item.marker.to || undefined"
                    class="flex items-center gap-1.5 px-3 py-1 rounded-full border text-[11px] font-medium border-white/10 bg-white/[0.04] text-white/60 light:border-gray-200 light:bg-white light:text-gray-600"
                    :class="item.marker.to && 'hover:text-white hover:underline light:hover:text-gray-900'"
                  >
                    <component :is="item.marker.icon" class="h-3.5 w-3.5" aria-hidden="true" />
                    {{ item.marker.text }} · {{ formatMessageTime(item.marker.created_at) }}
                  </component>
                </div>

                <!-- One-item loop: names the message and its index for the (long) bubble markup below -->
                <template v-else v-for="{ message, index } in [item]" :key="message.id">

                <!-- Unread divider (WhatsApp-style; appears above the first
                     message that arrived while the tab was hidden) -->
                <div
                  v-if="newMessagesCount > 0 && message.id === firstUnreadId"
                  class="flex items-center justify-center my-4"
                >
                  <div class="px-3 py-1 bg-white/[0.06] light:bg-gray-200 rounded-full text-[11px] text-white/40 light:text-gray-600 font-medium">
                    {{ newMessagesCount }} {{ newMessagesCount === 1 ? $t('chat.unreadMessage', 'unread message') : $t('chat.unreadMessages', 'unread messages') }}
                  </div>
                </div>

              <!-- Message bubble -->
              <div
                :id="`message-${message.id}`"
                :class="[
                  'flex',
                  message.direction === 'outgoing' ? 'justify-end' : 'justify-start'
                ]"
              >
              <!-- The bubble, not the whole row, is what shows the actions: hover or a tap on the text itself -->
              <div
                tabindex="-1"
                :class="[
                  'chat-bubble group outline-none',
                  message.direction === 'outgoing' ? 'chat-bubble-outgoing' : 'chat-bubble-incoming'
                ]"
              >
                <!-- Which agent sent this, shown once per run of messages -->
                <div
                  v-if="shouldShowSenderName(message, index)"
                  class="text-[11px] font-medium text-white/50 light:text-gray-500 mb-0.5"
                >
                  {{ message.sent_by_user_name }}
                  <!-- An AI agent is labelled as such, never as a person -->
                  <span
                    v-if="message.sender_type === 'ai_agent'"
                    class="ml-1 rounded bg-emerald-500/20 px-1 py-px text-[10px] font-semibold uppercase tracking-wide text-emerald-300 light:text-emerald-700"
                    data-testid="ai-sender-badge"
                  >{{ $t('aiAgents.aiBadge') }}</span>
                </div>
                <!-- Reply preview (if this message is replying to another) -->
                <div
                  v-if="message.is_reply && message.reply_to_message"
                  class="reply-preview cursor-pointer text-xs"
                  @click="scrollToMessage(message.reply_to_message_id)"
                >
                  <p class="font-medium">
                    {{ message.reply_to_message.direction === 'incoming' ? (contactsStore.currentContact?.profile_name || contactsStore.currentContact?.name || 'Customer') : 'You' }}
                  </p>
                  <p class="truncate">
                    {{ getReplyPreviewContent(message) }}
                  </p>
                </div>
                <!-- Media not cleared by the antimalware scan: its state, nothing about the scanner -->
                <div
                  v-if="message.media_url && mediaBlocked(message.id)" class="mb-2 flex items-center gap-2 rounded-lg bg-background/50 px-3 py-2 text-sm"
                  :class="mediaBlocked(message.id) === 'infected' ? 'text-destructive' : 'text-muted-foreground'"
                  :data-testid="`media-scan-${message.id}`" :data-scan="mediaBlocked(message.id)"
                >
                  <Loader2 v-if="mediaBlocked(message.id) === 'pending'" class="h-4 w-4 shrink-0 animate-spin" aria-hidden="true" />
                  <ShieldAlert v-else class="h-4 w-4 shrink-0" aria-hidden="true" />
                  <span>{{ t(`fileScan.${mediaBlocked(message.id)}`) }}</span>
                </div>
                <!-- Template header media (image/video/document shown above template text) -->
                <div v-else-if="message.message_type === 'template' && message.media_url" class="mb-2">
                  <img
                    v-if="message.media_mime_type?.startsWith('image/')"
                    :src="getMediaUrl(message)"
                    alt="Template header"
                    class="max-w-[min(280px,100%)] max-h-[300px] rounded-lg cursor-pointer object-cover"
                    @click="openMediaPreview(message)"
                    @error="handleImageError($event)"
                  />
                  <video
                    v-else-if="message.media_mime_type?.startsWith('video/')"
                    :src="getMediaUrl(message)"
                    controls
                    class="max-w-[min(280px,100%)] max-h-[300px] rounded-lg"
                  />
                  <button
                    v-else-if="isPreviewableDocument(message)"
                    type="button"
                    class="flex items-center gap-2 px-3 py-2 bg-background/50 rounded-lg hover:bg-background/80 transition-colors cursor-pointer text-left w-full"
                    @click="openMediaPreview(message)"
                  >
                    <FileText class="h-5 w-5 shrink-0 text-muted-foreground" />
                    <span class="min-w-0 text-sm truncate max-w-[200px]">{{ message.media_filename || 'Document' }}</span>
                  </button>
                  <a
                    v-else
                    :href="getMediaUrl(message)"
                    :download="message.media_filename || 'document'"
                    class="flex items-center gap-2 px-3 py-2 bg-background/50 rounded-lg hover:bg-background/80 transition-colors"
                  >
                    <FileText class="h-5 w-5 shrink-0 text-muted-foreground" />
                    <span class="min-w-0 text-sm truncate max-w-[200px]">{{ message.media_filename || 'Document' }}</span>
                  </a>
                </div>
                <!-- Image message -->
                <div v-else-if="message.message_type === 'image' && message.media_url" class="mb-2">
                  <img
                    :src="getMediaUrl(message)"
                    :alt="message.content?.body || 'Image'"
                    class="max-w-[min(280px,100%)] max-h-[300px] rounded-lg cursor-pointer object-cover"
                    @click="openMediaPreview(message)"
                    @error="handleImageError($event)"
                  />
                </div>
                <!-- Sticker message -->
                <div v-else-if="message.message_type === 'sticker' && message.media_url" class="mb-2">
                  <img
                    :src="getMediaUrl(message)"
                    alt="Sticker"
                    class="max-w-[min(128px,100%)] max-h-[128px] cursor-pointer"
                    @click="openMediaPreview(message)"
                    @error="handleImageError($event)"
                  />
                </div>
                <!-- Video message -->
                <div v-else-if="message.message_type === 'video' && message.media_url" class="mb-2">
                  <video
                    :src="getMediaUrl(message)"
                    controls
                    class="max-w-[min(280px,100%)] max-h-[300px] rounded-lg"
                    @error="handleMediaError($event, 'video')"
                  />
                </div>
                <!-- Audio message -->
                <div v-else-if="message.message_type === 'audio' && message.media_url" class="mb-2">
                  <audio
                    :src="getMediaUrl(message)"
                    controls
                    class="max-w-[min(280px,100%)]"
                    @error="handleMediaError($event, 'audio')"
                  />
                </div>
                <!-- Document message -->
                <div v-else-if="message.message_type === 'document' && message.media_url" class="mb-2">
                  <button
                    v-if="isPreviewableDocument(message)"
                    type="button"
                    class="flex items-center gap-2 px-3 py-2 bg-background/50 rounded-lg hover:bg-background/80 transition-colors cursor-pointer text-left w-full"
                    @click="openMediaPreview(message)"
                  >
                    <FileText class="h-5 w-5 shrink-0 text-muted-foreground" />
                    <span class="min-w-0 text-sm truncate max-w-[200px]">
                      {{ message.media_filename || 'Document' }}
                    </span>
                  </button>
                  <a
                    v-else
                    :href="getMediaUrl(message)"
                    :download="message.media_filename || 'document'"
                    class="flex items-center gap-2 px-3 py-2 bg-background/50 rounded-lg hover:bg-background/80 transition-colors"
                  >
                    <FileText class="h-5 w-5 shrink-0 text-muted-foreground" />
                    <span class="min-w-0 text-sm truncate max-w-[200px]">
                      {{ message.media_filename || 'Document' }}
                    </span>
                  </a>
                </div>
                <!-- Location message -->
                <div v-else-if="message.message_type === 'location' && getLocationData(message)" class="mb-2">
                  <a
                    :href="getGoogleMapsUrl(getLocationData(message)!)"
                    target="_blank"
                    rel="noopener noreferrer"
                    class="flex items-center gap-3 px-3 py-3 bg-background/50 rounded-lg hover:bg-background/80 transition-colors"
                  >
                    <div class="h-10 w-10 rounded-full bg-red-900/30 light:bg-red-100 flex items-center justify-center shrink-0">
                      <MapPin class="h-5 w-5 text-red-500" />
                    </div>
                    <div class="flex-1 min-w-0">
                      <p v-if="getLocationData(message)?.name" class="text-sm font-medium truncate">
                        {{ getLocationData(message)?.name }}
                      </p>
                      <p v-else class="text-sm font-medium">{{ $t('chat.location') }}</p>
                      <p v-if="getLocationData(message)?.address" class="text-xs text-muted-foreground truncate">
                        {{ getLocationData(message)?.address }}
                      </p>
                      <p class="text-xs text-muted-foreground">
                        {{ getLocationData(message)?.latitude.toFixed(6) }}, {{ getLocationData(message)?.longitude.toFixed(6) }}
                      </p>
                    </div>
                    <ExternalLink class="h-4 w-4 text-muted-foreground shrink-0" />
                  </a>
                </div>
                <!-- Contacts message -->
                <div v-else-if="message.message_type === 'contacts' && getContactsData(message).length > 0" class="mb-2 space-y-2">
                  <div
                    v-for="(contact, idx) in getContactsData(message)"
                    :key="idx"
                    class="flex items-center gap-3 px-3 py-2 bg-background/50 rounded-lg"
                  >
                    <div class="h-10 w-10 rounded-full bg-primary/10 flex items-center justify-center shrink-0">
                      <User class="h-5 w-5 text-primary" />
                    </div>
                    <div class="flex-1 min-w-0">
                      <p class="text-sm font-medium truncate">{{ contact.name }}</p>
                      <div v-if="contact.phones?.length" class="flex items-center gap-1 text-xs text-muted-foreground">
                        <Phone class="h-3 w-3" />
                        <span class="truncate">{{ contact.phones.join(', ') }}</span>
                      </div>
                    </div>
                  </div>
                </div>
                <!-- Unsupported message -->
                <div v-else-if="message.message_type === 'unsupported'" class="mb-2">
                  <div class="flex items-center gap-2 px-3 py-2 bg-muted/50 rounded-lg text-muted-foreground">
                    <AlertCircle class="h-4 w-4 shrink-0" />
                    <span class="text-sm italic">{{ $t('chat.unsupportedMessage') }}</span>
                  </div>
                </div>
                <!-- Button reply - WhatsApp style -->
                <div v-if="message.message_type === 'button_reply'" class="button-reply-bubble">
                  <span class="whitespace-pre-wrap break-words">{{ getMessageContent(message) }}</span>
                  <span class="chat-bubble-time"><span>{{ formatMessageTime(message.created_at) }}</span></span>
                </div>
                <!-- Text content (for text messages or captions) -->
                <span v-else-if="getMessageContent(message)" class="whitespace-pre-wrap break-words">{{ getMessageContent(message) }}<span class="chat-bubble-time"><span>{{ formatMessageTime(message.created_at) }}</span><component v-if="message.direction === 'outgoing'" :is="getMessageStatusIcon(message.status)" :class="['h-4 w-4 status-icon', getMessageStatusClass(message.status)]" /></span></span>
                <!-- Fallback for media without URL -->
                <span v-else-if="isMediaMessage(message) && !message.media_url" class="text-muted-foreground italic">[{{ message.message_type.charAt(0).toUpperCase() + message.message_type.slice(1) }}]<span class="chat-bubble-time"><span>{{ formatMessageTime(message.created_at) }}</span><component v-if="message.direction === 'outgoing'" :is="getMessageStatusIcon(message.status)" :class="['h-4 w-4 status-icon', getMessageStatusClass(message.status)]" /></span></span>
                <!-- Interactive buttons - WhatsApp style -->
                <div
                  v-if="getInteractiveButtons(message).length > 0"
                  class="interactive-buttons mt-2 -mx-2 -mb-1.5 border-t"
                >
                  <template v-for="(btn, index) in getInteractiveButtons(message)" :key="btn.id">
                    <a
                      v-if="btn.type === 'URL' && btn.url"
                      :href="btn.url"
                      target="_blank"
                      rel="noopener noreferrer"
                      :class="['py-2 text-sm text-center font-medium cursor-pointer flex items-center justify-center gap-1.5', index > 0 && 'border-t']"
                    >
                      <ExternalLink class="h-3.5 w-3.5" />
                      {{ btn.title }}
                    </a>
                    <div
                      v-else
                      :class="['py-2 text-sm text-center font-medium cursor-pointer', index > 0 && 'border-t']"
                    >
                      {{ btn.title }}
                    </div>
                  </template>
                </div>
                <!-- CTA URL button - WhatsApp style -->
                <a
                  v-if="getCTAUrlData(message)"
                  :href="getCTAUrlData(message)?.url"
                  target="_blank"
                  rel="noopener noreferrer"
                  class="interactive-buttons mt-2 -mx-2 -mb-1.5 border-t block"
                >
                  <div class="py-2 text-sm text-center font-medium cursor-pointer flex items-center justify-center gap-1.5">
                    <ExternalLink class="h-3.5 w-3.5" />
                    {{ getCTAUrlData(message)?.button_text }}
                  </div>
                </a>
                <!-- Voice call button - WhatsApp style, non-clickable in our chat -->
                <div
                  v-if="getVoiceCallData(message)"
                  class="interactive-buttons mt-2 -mx-2 -mb-1.5 border-t"
                >
                  <div class="py-2 text-sm text-center font-medium flex items-center justify-center gap-1.5">
                    <PhoneCall class="h-3.5 w-3.5" />
                    {{ getVoiceCallData(message)?.display_text }}
                  </div>
                </div>
                <!-- Flow button - WhatsApp style -->
                <div
                  v-if="getFlowButtonText(message)"
                  class="interactive-buttons mt-2 -mx-2 -mb-1.5 border-t"
                >
                  <div class="py-2 text-sm text-center font-medium">
                    {{ getFlowButtonText(message) }}
                  </div>
                </div>
                <!-- Time for messages without text content -->
                <span v-if="!getMessageContent(message) && !(isMediaMessage(message) && !message.media_url)" class="chat-bubble-time block clear-both">
                  <span>{{ formatMessageTime(message.created_at) }}</span>
                  <component
                    v-if="message.direction === 'outgoing'"
                    :is="getMessageStatusIcon(message.status)"
                    :class="['h-4 w-4 status-icon', getMessageStatusClass(message.status)]"
                  />
                </span>
                <!-- Reactions display -->
                <div
                  v-if="message.reactions && message.reactions.length > 0"
                  class="reactions-display flex flex-wrap gap-1 mt-1"
                >
                  <span
                    v-for="(reaction, idx) in message.reactions"
                    :key="idx"
                    class="reaction-badge"
                    :title="reaction.from_phone || reaction.from_user || ''"
                  >
                    {{ reaction.emoji }}
                  </span>
                </div>
                <!-- Failed message error (not for template messages) -->
                <span
                  v-if="message.status === 'failed' && message.direction === 'outgoing' && message.message_type !== 'template'"
                  class="flex items-center gap-1 mt-1 text-xs text-destructive"
                >
                  <AlertCircle class="h-3 w-3" />
                  <span>{{ message.error_message || 'Failed to send' }}</span>
                </span>
                <!-- Failed template message indicator (no retry) -->
                <span
                  v-if="message.status === 'failed' && message.direction === 'outgoing' && message.message_type === 'template'"
                  class="flex items-center gap-1 mt-1 text-xs text-destructive"
                >
                  <AlertCircle class="h-3 w-3" />
                  <span>{{ message.error_message || 'Failed to send' }}</span>
                </span>
                <!-- Message actions: a small toolbar floating on the bubble's top corner, shown on hover,
                     keyboard focus or a tap on the message. It takes no room beside the bubble, so both sides
                     of the conversation sit flush with their margins. -->
                <div class="absolute -top-3 right-2 z-10 flex items-center gap-0.5 rounded-full border border-white/10 light:border-gray-200 bg-[#1c1c1f] light:bg-white px-0.5 shadow-md opacity-0 pointer-events-none group-hover:opacity-100 group-hover:pointer-events-auto group-focus-within:opacity-100 group-focus-within:pointer-events-auto transition-opacity">
                  <Popover :open="reactionPickerMessageId === message.id" @update:open="(open: boolean) => reactionPickerMessageId = open ? message.id : null">
                    <PopoverTrigger as-child>
                      <Button variant="ghost" size="icon" class="h-6 w-6 rounded-full [@media(pointer:coarse)]:h-7 [@media(pointer:coarse)]:w-7" :aria-label="$t('chat.addReaction')">
                        <SmilePlus class="h-3 w-3" aria-hidden="true" />
                      </Button>
                    </PopoverTrigger>
                    <PopoverContent side="top" class="w-auto p-2">
                      <div class="flex gap-1">
                        <button
                          v-for="emoji in quickReactionEmojis"
                          :key="emoji"
                          class="text-lg hover:bg-muted p-1 rounded cursor-pointer"
                          @click="sendReaction(message.id, emoji)"
                        >
                          {{ emoji }}
                        </button>
                      </div>
                    </PopoverContent>
                  </Popover>
                  <Button
                    variant="ghost"
                    size="icon"
                    class="h-6 w-6 rounded-full [@media(pointer:coarse)]:h-7 [@media(pointer:coarse)]:w-7"
                    :aria-label="$t('chat.reply')"
                    @click="replyToMessage(message)"
                  >
                    <Reply class="h-3 w-3" aria-hidden="true" />
                  </Button>
                  <Button
                    v-if="message.direction === 'outgoing' && message.status === 'failed' && message.message_type !== 'template'"
                    variant="ghost"
                    size="icon"
                    class="h-6 w-6 rounded-full text-destructive hover:text-destructive"
                    :disabled="retryingMessageId === message.id"
                    @click="retryMessage(message)"
                    :title="$t('chat.retrySending')"
                  >
                    <Loader2 v-if="retryingMessageId === message.id" class="h-3 w-3 animate-spin" />
                    <RotateCw v-else class="h-3 w-3" />
                  </Button>
                </div>
              </div>
            </div>
                </template>
            </template>
            <!-- Another agent is composing a reply in this conversation -->
            <div
              v-if="typingAgent"
              class="flex items-center gap-1.5 px-3 py-1.5 text-xs text-white/50 light:text-gray-500"
              aria-live="polite"
            >
              <span class="flex gap-0.5">
                <span class="w-1 h-1 rounded-full bg-white/40 light:bg-gray-400 animate-bounce [animation-delay:0ms]" />
                <span class="w-1 h-1 rounded-full bg-white/40 light:bg-gray-400 animate-bounce [animation-delay:150ms]" />
                <span class="w-1 h-1 rounded-full bg-white/40 light:bg-gray-400 animate-bounce [animation-delay:300ms]" />
              </span>
              {{ $t('chat.agentTyping', { name: typingAgent.user_name }) }}
            </div>
            <div ref="messagesEndRef" />
          </div>
        </ScrollArea>
        </div>

        <!-- Service window expired banner -->
        <div
          v-if="isServiceWindowExpired"
          class="px-4 py-2.5 border-t border-red-500/20 bg-red-500/10 flex items-center gap-2"
        >
          <Clock class="h-4 w-4 text-red-500 shrink-0" />
          <span class="text-sm text-red-500 flex-1">{{ $t('chat.serviceWindowExpired') }}</span>
          <Button variant="outline" size="sm" class="border-red-500/30 text-red-500 hover:bg-red-500/10 shrink-0" @click="openTemplatePicker">
            {{ $t('chat.sendTemplateAction') }}
          </Button>
        </div>

        <!-- Reply indicator -->
        <div
          v-if="contactsStore.replyingTo"
          class="px-4 py-2 border-t border-white/[0.08] light:border-gray-200 bg-white/[0.04] light:bg-gray-50 flex items-center justify-between"
        >
          <div class="flex-1 min-w-0">
            <p class="text-xs font-medium text-white/50 light:text-gray-500">
              Replying to {{ contactsStore.replyingTo.direction === 'incoming' ? (contactsStore.currentContact?.profile_name || contactsStore.currentContact?.name || 'Customer') : 'Yourself' }}
            </p>
            <p class="text-sm truncate text-white/70 light:text-gray-700">
              {{ getMessageContent(contactsStore.replyingTo) || '[Media]' }}
            </p>
          </div>
          <button class="w-6 h-6 rounded hover:bg-white/[0.08] light:hover:bg-gray-200 flex items-center justify-center shrink-0 transition-colors" @click="contactsStore.clearReplyingTo">
            <X class="h-4 w-4 text-white/50 light:text-gray-500" />
          </button>
        </div>

        <!-- Message Input -->
        <div class="p-4 pt-2 max-md:p-2 border-t border-white/[0.08] light:border-gray-200 bg-[#0f0f10] light:bg-white">
          <!-- Message or internal note: the note mode is amber end to end, so it cannot pass for a message -->
          <div class="mb-2 inline-flex gap-0.5 rounded-lg bg-white/[0.06] light:bg-gray-100 p-0.5 text-xs" role="group">
            <button
              type="button"
              data-testid="composer-mode-message"
              :aria-pressed="composerMode === 'message'"
              class="rounded-md px-3 py-1 transition-colors"
              :class="composerMode === 'message' ? 'bg-white/[0.1] text-white light:bg-white light:text-gray-900 light:shadow-sm' : 'text-white/50 light:text-gray-500 hover:text-white light:hover:text-gray-900'"
              @click="setComposerMode('message')"
            >
              {{ $t('chat.composerMessage') }}
            </button>
            <button
              type="button"
              data-testid="composer-mode-note"
              :aria-pressed="composerMode === 'note'"
              class="flex items-center gap-1 rounded-md px-3 py-1 transition-colors"
              :class="composerMode === 'note' ? 'bg-amber-500/15 text-amber-400 light:bg-amber-100 light:text-amber-700' : 'text-white/50 light:text-gray-500 hover:text-white light:hover:text-gray-900'"
              @click="setComposerMode('note')"
            >
              <Lock class="h-3 w-3" aria-hidden="true" />
              {{ $t('chat.composerNote') }}
            </button>
            <!-- Not a mode: opens the protocol form for this contact, the composer stays as it is -->
            <button
              v-if="canOpenProtocol"
              type="button"
              data-testid="composer-open-protocol"
              class="flex items-center gap-1 rounded-md px-3 py-1 transition-colors text-white/50 light:text-gray-500 hover:text-white light:hover:text-gray-900"
              @click="isProtocolOpen = true"
            >
              <FilePlus2 class="h-3 w-3" aria-hidden="true" />
              {{ $t('chat.composerProtocol') }}
            </button>
          </div>
          <form
            @submit.prevent="sendMessage"
            class="flex items-center gap-2 max-md:flex-wrap max-md:gap-1 p-2 rounded-xl border"
            :class="composerMode === 'note'
              ? 'bg-amber-500/10 border-amber-500/40 light:bg-amber-50 light:border-amber-300'
              : 'bg-white/[0.06] light:bg-gray-100 border-white/[0.08] light:border-gray-200'"
          >
            <Tooltip>
              <TooltipTrigger as-child>
                <span>
                  <Popover v-model:open="emojiPickerOpen">
                    <PopoverTrigger as-child>
                      <button type="button" :aria-label="$t('chat.emojiPicker')" class="w-9 h-9 rounded-lg hover:bg-white/[0.08] light:hover:bg-gray-200 flex items-center justify-center transition-colors">
                        <Smile class="w-[18px] h-[18px] text-white/40 light:text-gray-500" />
                      </button>
                    </PopoverTrigger>
                    <PopoverContent side="top" align="start" class="w-auto p-0">
                      <EmojiPicker
                        :native="true"
                        :disable-skin-tones="true"
                        :theme="isDark ? 'dark' : 'light'"
                        @select="insertEmoji($event.i)"
                      />
                    </PopoverContent>
                  </Popover>
                </span>
              </TooltipTrigger>
              <TooltipContent>{{ $t('chat.emoji') }}</TooltipContent>
            </Tooltip>
            <Tooltip v-if="composerMode === 'message'">
              <TooltipTrigger as-child>
                <span>
                  <CannedResponsePicker
                    :external-open="cannedPickerOpen"
                    :external-search="cannedSearchQuery"
                    @select="handleCannedSelect"
                    @close="closeCannedPicker"
                  />
                </span>
              </TooltipTrigger>
              <TooltipContent>{{ $t('chat.cannedResponses') }}</TooltipContent>
            </Tooltip>
            <Tooltip v-if="composerMode === 'message'">
              <TooltipTrigger as-child>
                <span ref="templatePickerRef">
                  <TemplatePicker
                    :selected-account="selectedAccount"
                    @select-with-params="handleTemplateWithParams"
                  />
                </span>
              </TooltipTrigger>
              <TooltipContent>{{ $t('chat.sendTemplate') }}</TooltipContent>
            </Tooltip>
            <Tooltip v-if="composerMode === 'message'">
              <TooltipTrigger as-child>
                <button type="button" class="w-9 h-9 rounded-lg hover:bg-white/[0.08] light:hover:bg-gray-200 flex items-center justify-center transition-colors" :aria-label="$t('chat.attachFile')" @click="openFilePicker">
                  <Paperclip class="w-[18px] h-[18px] text-white/40 light:text-gray-500" />
                </button>
              </TooltipTrigger>
              <TooltipContent>{{ $t('chat.attachFile') }}</TooltipContent>
            </Tooltip>
            <input
              ref="fileInputRef"
              type="file"
              accept="image/*,video/*,audio/*,.pdf,.doc,.docx"
              class="hidden"
              @change="handleFileSelect"
            />
            <textarea
              ref="messageInputRef"
              v-model="messageInput"
              :placeholder="composerMode === 'note' ? $t('chat.notePlaceholder') : $t('chat.typeMessage') + '...'"
              rows="1"
              class="flex-1 max-md:order-first max-md:basis-full max-md:px-2 bg-transparent text-[14px] text-white light:text-gray-900 placeholder:text-white/30 light:placeholder:text-gray-400 focus:outline-none resize-none min-h-[36px] max-h-[120px] py-2 overflow-y-auto"
              @keydown.enter.exact.prevent="sendMessage"
              @input="handleComposerInput"
            />
            <button
              type="submit"
              :aria-label="composerMode === 'note' ? $t('chat.saveNoteAction') : $t('chat.send')"
              class="max-md:ml-auto w-9 h-9 rounded-lg flex items-center justify-center transition-colors disabled:opacity-50"
              :class="composerMode === 'note' ? 'bg-amber-500 hover:bg-amber-400' : 'bg-emerald-600 hover:bg-emerald-500 light:bg-emerald-500 light:hover:bg-emerald-600'"
              :disabled="!messageInput.trim() || isSending"
            >
              <Send class="w-4 h-4 text-white" />
            </button>
          </form>
        </div>
      </template>
    </div>

    <!-- Contact Info Panel — Oportunidades/Ocorrências render as sections of
         this same column (spec item 4), not separate side panels. -->
    <!-- The wrapper is invisible (`contents`) while the panel is a column of the row. When the
         columns cannot all fit (see infoAsOverlay) the panel moves INTO the chat column, over the
         conversation and under the chat header (top-14 = the header's h-14): it never covers the
         header's actions nor the Notes panel, and it does not squeeze the chat. -->
    <Teleport :to="chatColumn ?? 'body'" :disabled="!infoAsOverlay || !chatColumn">
      <div
        v-if="contactsStore.currentContact && isInfoPanelOpen"
        data-testid="contact-info-slot"
        :data-overlay="infoAsOverlay"
        :class="infoAsOverlay ? 'absolute inset-x-0 bottom-0 top-14 z-30' : 'contents'"
      >
        <ContactInfoPanel
          :contact="contactsStore.currentContact"
          :full-width="isMobile || infoAsOverlay"
          :session-data="contactSessionData"
          :source-transfer-id="activeTransferId ?? undefined"
          @close="isInfoPanelOpen = false"
          @tags-updated="(tags) => contactsStore.updateContactTags(contactsStore.currentContact!.id, tags)"
          @name-updated="(name) => contactsStore.updateContactName(contactsStore.currentContact!.id, name)"
          @registration-updated="(registration) => contactsStore.updateContactRegistration(contactsStore.currentContact!.id, registration)"
        />
      </div>
    </Teleport>

    <!-- Template Params Dialog -->
    <Dialog v-model:open="templateDialogOpen">
      <DialogContent class="max-w-sm">
        <DialogHeader>
          <DialogTitle>{{ templateParamNames.length > 0 ? $t('chat.fillParameters') : $t('chat.preview') }}</DialogTitle>
          <DialogDescription>
            {{ selectedTemplate?.display_name || selectedTemplate?.name }}
          </DialogDescription>
        </DialogHeader>
        <div class="py-4 space-y-3">
          <!-- Header media upload -->
          <HeaderMediaUpload
            v-if="templateNeedsHeaderMedia"
            :file="templateHeaderFile"
            :preview-url="templateHeaderPreview"
            :accept-types="templateHeaderAccept"
            :label="selectedTemplate?.header_type === 'IMAGE' ? $t('chat.headerImage') : selectedTemplate?.header_type === 'VIDEO' ? $t('chat.headerVideo') : $t('chat.headerDocument')"
            @change="handleTemplateHeaderFile"
            @clear="clearTemplateHeaderMedia"
          />

          <div v-if="showHeaderParamInput" class="space-y-1">
            <label class="text-sm font-medium flex items-center gap-1.5">
              <span>{{ templateHeaderParamName }}</span>
              <span class="text-[10px] uppercase tracking-wider text-muted-foreground bg-muted px-1.5 py-0.5 rounded">
                {{ $t('chat.headerParamBadge', 'Header') }}
              </span>
            </label>
            <Input
              v-model="templateHeaderParamValue"
              :placeholder="templateHeaderParamName ?? ''"
              class="h-9"
            />
          </div>
          <div v-for="param in templateParamNames" :key="param" class="space-y-1">
            <label class="text-sm font-medium">{{ param }}</label>
            <Input
              v-model="templateParamValues[param]"
              :placeholder="param"
              class="h-9"
            />
          </div>
          <div v-for="(btnParam, idx) in templateButtonUrlParams" :key="`btn-${btnParam.index}`" class="space-y-1">
            <label class="text-sm font-medium">
              {{ btnParam.type === 'COPY_CODE' ? `Coupon Code (${btnParam.text})` : $t('chat.urlButtonParam', { button: btnParam.text }) }}
            </label>
            <Input
              v-model="templateButtonUrlParams[idx].value"
              :placeholder="btnParam.type === 'COPY_CODE' ? 'WELCOME10' : $t('chat.urlButtonParamPlaceholder')"
              class="h-9"
            />
          </div>
          <div v-if="templatePreview" class="space-y-1">
            <label class="text-xs font-medium text-muted-foreground">{{ $t('chat.preview') }}</label>
            <div class="chat-bubble chat-bubble-outgoing ml-auto" style="max-width: 100%;">
              <img v-if="templateHeaderPreview" :src="templateHeaderPreview" class="rounded-lg mb-2 max-h-40 w-full object-cover" />
              <span class="whitespace-pre-wrap break-words text-sm">{{ templatePreview }}</span>
              <div
                v-if="selectedTemplate?.buttons?.length"
                class="interactive-buttons mt-2 -mx-2 -mb-1.5 border-t"
              >
                <div
                  v-for="(btn, index) in selectedTemplate.buttons"
                  :key="index"
                  :class="['py-2 text-sm text-center font-medium', Number(index) > 0 && 'border-t']"
                >
                  {{ btn.text }}
                </div>
              </div>
            </div>
          </div>
        </div>
        <div class="flex justify-end gap-2">
          <Button variant="outline" @click="templateDialogOpen = false">{{ $t('common.cancel') }}</Button>
          <Button @click="sendTemplateMessage" :disabled="isSendingTemplate">
            <Loader2 v-if="isSendingTemplate" class="h-4 w-4 mr-2 animate-spin" />
            {{ $t('chat.send') }}
          </Button>
        </div>
      </DialogContent>
    </Dialog>

    <!-- Canned Response Preview Dialog -->
    <Dialog v-model:open="cannedDialogOpen">
      <DialogContent class="max-w-sm">
        <!-- DialogContent doesn't forward $attrs (multi-root via DialogPortal),
             so wrap the body in a div carrying the stable id used by e2e. -->
        <div id="canned-response-dialog">
        <DialogHeader>
          <DialogTitle>{{ cannedParamNames.length > 0 ? $t('chat.fillParameters') : $t('chat.preview') }}</DialogTitle>
          <DialogDescription>
            {{ selectedCannedResponse?.name }}
          </DialogDescription>
        </DialogHeader>
        <div class="py-4 space-y-3">
          <div v-for="param in cannedParamNames" :key="param" class="space-y-1">
            <label class="text-sm font-medium" :for="`canned-response-param-${param}`">{{ param }}</label>
            <Input
              :id="`canned-response-param-${param}`"
              v-model="cannedParamValues[param]"
              :placeholder="param"
              class="h-9 canned-response-param"
            />
          </div>
          <div v-if="cannedPreview || cannedPreviewButtons.length" class="space-y-1">
            <label class="text-xs font-medium text-muted-foreground">{{ $t('chat.preview') }}</label>
            <div id="canned-response-preview" class="chat-bubble chat-bubble-outgoing ml-auto" style="max-width: 100%;">
              <span v-if="cannedPreview" class="whitespace-pre-wrap break-words text-sm">{{ cannedPreview }}</span>
              <PreviewButtonGroup
                v-if="cannedPreviewButtons.length"
                :buttons="cannedPreviewButtons"
                disabled
              />
            </div>
          </div>
        </div>
        <div class="flex justify-end gap-2">
          <Button id="canned-response-cancel" variant="outline" @click="cannedDialogOpen = false">{{ $t('common.cancel') }}</Button>
          <Button id="canned-response-send" :disabled="isSendingCanned" @click="sendCannedResponse">
            <Loader2 v-if="isSendingCanned" class="h-4 w-4 mr-2 animate-spin" />
            {{ $t('chat.send') }}
          </Button>
        </div>
        </div>
      </DialogContent>
    </Dialog>

    <!-- Assign Contact Dialog -->
    <Dialog v-model:open="isProtocolOpen">
      <DialogContent class="sm:max-w-2xl max-h-[85vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{{ $t('occurrences.openProtocolTitle') }}</DialogTitle>
          <DialogDescription>{{ $t('occurrences.openProtocolDesc') }}</DialogDescription>
        </DialogHeader>
        <!-- Stays open after saving: the form continues into its review-and-send step -->
        <OpenProtocolForm
          v-if="isProtocolOpen && contactsStore.currentContact"
          class="max-w-none border-0 shadow-none"
          :contact-id="contactsStore.currentContact.id"
          :contact-phone="contactsStore.currentContact.phone_number"
          :contact-name="contactsStore.currentContact.profile_name || contactsStore.currentContact.name"
          :source-transfer-id="activeTransferId || undefined"
          closable
          @cancel="isProtocolOpen = false"
        />
      </DialogContent>
    </Dialog>

    <Dialog v-model:open="isConcludeOpen">
      <DialogContent class="max-w-md">
        <DialogHeader>
          <DialogTitle>{{ $t('chat.concludeTitle') }}</DialogTitle>
          <DialogDescription>{{ $t('chat.concludeDesc') }}</DialogDescription>
        </DialogHeader>
        <div class="space-y-2 py-2">
          <label class="flex items-center gap-2 text-sm" :class="isServiceWindowExpired && 'opacity-60'">
            <Checkbox
              data-testid="conclude-send-message"
              :checked="sendClosingMessage"
              :disabled="isServiceWindowExpired"
              @update:checked="(v) => (sendClosingMessage = v === true)"
            />
            {{ $t('chat.concludeSendMessage') }}
          </label>
          <p v-if="isServiceWindowExpired" class="text-xs text-muted-foreground">{{ $t('chat.concludeWindowClosed') }}</p>
          <Textarea
            v-else-if="sendClosingMessage"
            v-model="closingMessage"
            data-testid="conclude-message"
            :rows="3"
            class="text-sm"
          />
        </div>
        <div class="flex justify-end gap-2">
          <Button variant="outline" :disabled="isChangingStatus" @click="isConcludeOpen = false">{{ $t('common.cancel') }}</Button>
          <Button class="bg-emerald-600 text-white hover:bg-emerald-500" :disabled="isChangingStatus" data-testid="conclude-confirm" @click="confirmConclude">
            {{ sendClosingMessage && !isServiceWindowExpired ? $t('chat.concludeAndSend') : $t('chat.resolveConversation') }}
          </Button>
        </div>
      </DialogContent>
    </Dialog>

    <Dialog v-model:open="isAssignDialogOpen" @update:open="(open) => !open && resetAgentPickerFilters()">
      <DialogContent class="max-w-md max-h-[85vh] flex flex-col">
        <DialogHeader class="shrink-0">
          <DialogTitle>{{ $t('chat.assignContact') }}</DialogTitle>
          <DialogDescription>
            {{ $t('chat.assignContactDesc') }}
          </DialogDescription>
        </DialogHeader>
        <div class="py-4 space-y-3 flex-1 min-h-0 flex flex-col">
          <!-- Filter by role (type) — only when there is more than one to pick -->
          <Select v-if="assignableRoles.length > 1" v-model="assignRoleFilter">
            <SelectTrigger class="h-9"><SelectValue :placeholder="$t('chat.filterByRole')" /></SelectTrigger>
            <SelectContent>
              <SelectItem value="_all">{{ $t('chat.allRoles') }}</SelectItem>
              <SelectItem v-for="r in assignableRoles" :key="r" :value="r">{{ r }}</SelectItem>
            </SelectContent>
          </Select>
          <!-- Search input -->
          <div class="relative">
            <Search class="absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
            <Input
              v-model="assignSearchQuery"
              :placeholder="$t('chat.searchUsers') + '...'"
              class="pl-9 h-9"
            />
          </div>
          <Button
            v-if="contactsStore.currentContact?.assigned_user_id"
            variant="outline"
            class="w-full justify-start"
            @click="assignContactToUser(null); isAssignDialogOpen = false"
          >
            <UserMinus class="mr-2 h-4 w-4" />
            {{ $t('chat.unassignContact') }}
          </Button>
          <Separator />
          <ScrollArea orientation="vertical" class="flex-1 min-h-0">
            <div class="space-y-1">
              <Button
                v-for="user in filteredAssignableUsers"
                :key="user.id"
                :variant="contactsStore.currentContact?.assigned_user_id === user.id ? 'secondary' : 'ghost'"
                class="w-full justify-start"
                @click="assignContactToUser(user.id); isAssignDialogOpen = false"
              >
                <User class="mr-2 h-4 w-4 shrink-0" />
                <span class="truncate min-w-0 flex-1 text-left">{{ user.full_name }}</span>
                <Check
                  v-if="contactsStore.currentContact?.assigned_user_id === user.id"
                  class="ml-auto h-4 w-4 text-primary shrink-0"
                />
                <Badge v-else variant="outline" class="ml-auto shrink-0 text-xs">
                  {{ user.role?.name }}
                </Badge>
              </Button>
              <p v-if="filteredAssignableUsers.length === 0" class="text-sm text-muted-foreground text-center py-4">
                {{ $t('chat.noUsersFound') }}
              </p>
            </div>
          </ScrollArea>
        </div>
      </DialogContent>
    </Dialog>

    <!-- Transfer to agent (pick a specific agent) -->
    <Dialog v-model:open="isTransferAgentDialogOpen" @update:open="(open) => !open && resetAgentPickerFilters()">
      <DialogContent class="max-w-md max-h-[85vh] flex flex-col">
        <DialogHeader class="shrink-0">
          <DialogTitle>{{ $t('chat.transferToAgentTitle') }}</DialogTitle>
          <DialogDescription>{{ $t('chat.transferToAgentDesc') }}</DialogDescription>
        </DialogHeader>
        <div class="py-4 space-y-3 flex-1 min-h-0 flex flex-col">
          <Select v-if="assignableRoles.length > 1" v-model="assignRoleFilter">
            <SelectTrigger class="h-9"><SelectValue :placeholder="$t('chat.filterByRole')" /></SelectTrigger>
            <SelectContent>
              <SelectItem value="_all">{{ $t('chat.allRoles') }}</SelectItem>
              <SelectItem v-for="r in assignableRoles" :key="r" :value="r">{{ r }}</SelectItem>
            </SelectContent>
          </Select>
          <div class="relative">
            <Search class="absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
            <Input v-model="assignSearchQuery" :placeholder="$t('chat.searchUsers') + '...'" class="pl-9 h-9" />
          </div>
          <ScrollArea orientation="vertical" class="flex-1 min-h-0">
            <div class="space-y-1">
              <Button
                v-for="user in filteredAssignableUsers"
                :key="user.id"
                variant="ghost"
                class="w-full justify-start"
                :disabled="isTransferring"
                @click="transferToAgent(user.id)"
              >
                <User class="mr-2 h-4 w-4 shrink-0" />
                <span class="truncate min-w-0 flex-1 text-left">{{ user.full_name }}</span>
                <Badge variant="outline" class="ml-auto shrink-0 text-xs">{{ user.role?.name }}</Badge>
              </Button>
              <p v-if="filteredAssignableUsers.length === 0" class="text-sm text-muted-foreground text-center py-4">
                {{ $t('chat.noUsersFound') }}
              </p>
            </div>
          </ScrollArea>
        </div>
      </DialogContent>
    </Dialog>

    <!-- Transfer to team -->
    <Dialog v-model:open="isTransferTeamDialogOpen" @update:open="(open) => !open && (teamSearchQuery = '')">
      <DialogContent class="max-w-md max-h-[85vh] flex flex-col">
        <DialogHeader class="shrink-0">
          <DialogTitle>{{ $t('chat.transferToTeamTitle') }}</DialogTitle>
          <DialogDescription>{{ $t('chat.transferToTeamDesc') }}</DialogDescription>
        </DialogHeader>
        <div class="py-4 space-y-3 flex-1 min-h-0 flex flex-col">
          <div class="relative">
            <Search class="absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
            <Input v-model="teamSearchQuery" :placeholder="$t('chat.searchTeams') + '...'" class="pl-9 h-9" />
          </div>
          <ScrollArea orientation="vertical" class="flex-1 min-h-0">
            <div class="space-y-1">
              <Button
                v-for="team in filteredTeams"
                :key="team.id"
                variant="ghost"
                class="w-full justify-start"
                :disabled="isTransferring"
                @click="transferToTeam(team.id)"
              >
                <Users class="mr-2 h-4 w-4 shrink-0" />
                <span class="truncate min-w-0 flex-1 text-left">{{ team.name }}</span>
              </Button>
              <p v-if="filteredTeams.length === 0" class="text-sm text-muted-foreground text-center py-4">
                {{ $t('chat.noTeamsFound') }}
              </p>
            </div>
          </ScrollArea>
        </div>
      </DialogContent>
    </Dialog>

    <!-- Media Preview Dialog -->
    <Dialog v-model:open="isMediaDialogOpen">
      <DialogContent class="max-w-md">
        <DialogHeader>
          <DialogTitle>{{ $t('chat.sendMedia') }}</DialogTitle>
          <DialogDescription>
            {{ selectedFile?.name }}
          </DialogDescription>
        </DialogHeader>
        <div class="py-4 space-y-4">
          <!-- Image preview -->
          <div v-if="selectedFile?.type.startsWith('image/') && filePreviewUrl" class="flex justify-center">
            <img
              :src="filePreviewUrl"
              :alt="selectedFile.name"
              class="max-w-full max-h-[300px] rounded-lg object-contain"
            />
          </div>
          <!-- Video preview -->
          <div v-else-if="selectedFile?.type.startsWith('video/') && filePreviewUrl" class="flex justify-center">
            <video
              :src="filePreviewUrl"
              controls
              class="max-w-full max-h-[300px] rounded-lg"
            />
          </div>
          <!-- Audio preview -->
          <div v-else-if="selectedFile?.type.startsWith('audio/')" class="flex justify-center">
            <div class="flex items-center gap-3 px-4 py-3 bg-muted rounded-lg">
              <div class="h-10 w-10 rounded-full bg-primary/10 flex items-center justify-center">
                <Paperclip class="h-5 w-5 text-primary" />
              </div>
              <div>
                <p class="font-medium text-sm">{{ selectedFile.name }}</p>
                <p class="text-xs text-muted-foreground">{{ $t('chat.audioFile') }}</p>
              </div>
            </div>
          </div>
          <!-- Document preview -->
          <div v-else-if="selectedFile" class="flex justify-center">
            <div class="flex items-center gap-3 px-4 py-3 bg-muted rounded-lg">
              <div class="h-10 w-10 rounded-full bg-primary/10 flex items-center justify-center">
                <FileText class="h-5 w-5 text-primary" />
              </div>
              <div>
                <p class="font-medium text-sm truncate max-w-[200px]">{{ selectedFile.name }}</p>
                <p class="text-xs text-muted-foreground">
                  {{ (selectedFile.size / 1024).toFixed(1) }} KB
                </p>
              </div>
            </div>
          </div>

          <!-- Caption input (not for audio) -->
          <div v-if="selectedFile && !selectedFile.type.startsWith('audio/')">
            <Textarea
              v-model="mediaCaption"
              :placeholder="$t('chat.mediaCaption') + '...'"
              class="min-h-[60px] max-h-[100px] resize-none"
              :rows="2"
            />
          </div>

          <!-- Actions -->
          <div class="flex justify-end gap-2">
            <Button variant="outline" @click="closeMediaDialog" :disabled="isUploadingMedia">
              {{ $t('common.cancel') }}
            </Button>
            <Button @click="sendMediaMessage" :disabled="isUploadingMedia">
              <Send v-if="!isUploadingMedia" class="mr-2 h-4 w-4" />
              <span v-if="isUploadingMedia">{{ $t('chat.sending') }}...</span>
              <span v-else>{{ $t('chat.send') }}</span>
            </Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>

    <!-- Add Contact Dialog -->
    <CreateContactDialog v-model:open="isAddContactOpen" @created="onContactCreated" />
    <ConfirmDialog
      v-model:open="isReturnToBotOpen"
      :title="$t('chat.returnToBotTitle')"
      :description="$t('chat.returnToBotDesc')"
      :confirm-label="$t('chat.returnToBot')"
      :cancel-label="$t('common.cancel')"
      variant="destructive"
      :is-submitting="isResuming"
      @confirm="resumeChatbot().finally(() => (isReturnToBotOpen = false))"
    />

    <!-- In-app media viewer (lightbox) -->
    <MediaViewerDialog
      v-model:open="mediaViewerOpen"
      v-model:index="mediaViewerIndex"
      :items="viewableMedia"
    />
  </div>
</template>

<style scoped>
.sticky-date-enter-active,
.sticky-date-leave-active {
  transition: opacity 0.3s ease;
}

.sticky-date-enter-from,
.sticky-date-leave-to {
  opacity: 0;
}
</style>
