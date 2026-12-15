<script setup lang="ts">
import { ref, watch, computed, onMounted } from 'vue'
import { Avatar, AvatarFallback, AvatarImage } from '@/components/ui/avatar'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ScrollArea } from '@/components/ui/scroll-area'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import {
  Popover,
  PopoverContent,
  PopoverTrigger
} from '@/components/ui/popover'
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList
} from '@/components/ui/command'
import { X, ArrowLeft, ChevronDown, Phone, Plus, Check, Tags, Loader2, Copy, Pencil, SquareUser, Megaphone } from 'lucide-vue-next'
import { TagBadge } from '@/components/ui/tag-badge'
import { IconButton } from '@/components/shared'
import { Input } from '@/components/ui/input'
import MetadataSection from '@/components/chat/MetadataSection.vue'
import ContactSalesOpportunitiesPanel from '@/components/chat/ContactSalesOpportunitiesPanel.vue'
import ContactOccurrencesPanel from '@/components/chat/ContactOccurrencesPanel.vue'
import ContactRegistrationSection from '@/components/chat/ContactRegistrationSection.vue'
import { usePlacementOptions } from '@/composables/usePlacementOptions'
import { isContactPanelField, resolveContactPanelField } from '@/lib/contact-registration'
import { getInitials, getAvatarGradient, formatLabel } from '@/lib/utils'
import { getTagColorClass } from '@/lib/constants'
import { useTagsStore } from '@/stores/tags'
import { useAuthStore } from '@/stores/auth'
import { useIsMobile } from '@/composables/useIsMobile'
import { useI18n } from 'vue-i18n'
import { contactsService, type Tag } from '@/services/api'
import { toast } from 'vue-sonner'
import { getErrorMessage } from '@/lib/api-utils'
import type { Contact } from '@/stores/contacts'

interface PanelFieldConfig {
  key: string
  label: string
  order: number
  display_type?: 'text' | 'badge' | 'tag'
  color?: 'default' | 'success' | 'warning' | 'error' | 'info'
}

interface PanelSection {
  id: string
  label: string
  columns: number
  collapsible: boolean
  default_collapsed: boolean
  order: number
  fields: PanelFieldConfig[]
}

interface PanelConfig {
  sections: PanelSection[]
}

interface SessionData {
  session_id?: string
  flow_id?: string
  flow_name?: string
  session_data: Record<string, any>
  panel_config: PanelConfig
}

const props = defineProps<{
  contact: Contact
  sessionData?: SessionData | null
  sourceTransferId?: string
  /** The chat shows one pane at a time: this panel takes it all, with a back button. */
  fullWidth?: boolean
}>()

const emit = defineEmits<{
  close: []
  tagsUpdated: [tags: string[]]
  nameUpdated: [name: string]
  registrationUpdated: [registration: Pick<Contact, 'contact_type' | 'cpf_cnpj' | 'unit_id' | 'department_id'>]
}>()

const { t } = useI18n()
const tagsStore = useTagsStore()
const authStore = useAuthStore()
const isPhoneViewport = useIsMobile()
const isMobile = computed(() => props.fullWidth || isPhoneViewport.value)
const collapsedSections = ref<Record<string, boolean>>({})
const tagSelectorOpen = ref(false)
const isUpdatingTags = ref(false)

// Resizable panel state
const MIN_WIDTH = 280
const MAX_WIDTH = 480
const panelWidth = ref(MAX_WIDTH) // Default to max width
const isResizing = ref(false)

// Check if user can edit tags
const canEditTags = computed(() => authStore.hasPermission('contacts', 'write'))

const canRenameContact = computed(() => authStore.hasPermission('contacts.name', 'write'))

// Spec item 4: Oportunidades/Ocorrências render as sections of this same
// column instead of their own separate toggleable side panels.
const canReadSalesOpportunities = computed(() => authStore.hasPermission('sales_opportunities', 'read'))
const canReadOccurrences = computed(() => authStore.hasPermission('occurrences', 'read'))

// One pencil in the header opens the edit of every field the user may change: the name
// (contacts.name:write) and the registration, type/document/unit/department (contacts:write).
const canEditRegistration = computed(() => authStore.hasPermission('contacts', 'write'))
const canEdit = computed(() => canRenameContact.value || canEditRegistration.value)
const isEditing = ref(false)
const nameDraft = ref('')
const isSaving = ref(false)
const registrationRef = ref<InstanceType<typeof ContactRegistrationSection> | null>(null)

const displayName = computed(() => props.contact.name || props.contact.phone_number)

function looksLikeMaskedPhone(value: string): boolean {
  return /^\*+\d{0,4}$/.test(value)
}

function startEdit() {
  const current = props.contact.name ?? ''
  // contact.name is MaskIfPhoneNumber(profile_name) on the backend — for a
  // contact with no real name, in an org with masking on, that IS the
  // masked string. Pre-filling it would show the agent something like
  // **********1234 with nothing sensible to do with it.
  nameDraft.value = looksLikeMaskedPhone(current) ? '' : current
  isEditing.value = true
}

// Switching contacts while the edit is open must not leave it open:
// otherwise the save below posts the stale draft to the NEW contact's id.
watch(() => props.contact.id, () => { isEditing.value = false })

async function copyText(value: string) {
  try {
    await navigator.clipboard.writeText(value)
    toast.success(t('common.copiedToClipboard'))
  } catch {
    toast.error(t('common.clipboardFailed'))
  }
}

// An empty draft means "do not rename" (a masked name starts empty), and so does an unchanged one.
const nameChanged = computed(() => {
  const draft = nameDraft.value.trim()
  return canRenameContact.value && draft !== '' && draft !== (props.contact.name ?? '')
})

async function saveName(): Promise<boolean> {
  const novo = nameDraft.value.trim()
  try {
    await contactsService.updateName(props.contact.id, novo)
    emit('nameUpdated', novo)
    toast.success(t('contacts.nameUpdated'))
    return true
  } catch (e) {
    toast.error(getErrorMessage(e, t('common.failedSave', { resource: t('resources.contact') })))
    return false
  }
}

// Save what changed, name first. The edit stays open if any part fails, so nothing typed is lost.
async function saveAll() {
  if (isSaving.value) return
  isSaving.value = true
  try {
    let ok = true
    if (nameChanged.value) ok = await saveName()
    if (ok && canEditRegistration.value && registrationRef.value?.hasChanges()) ok = await registrationRef.value.save()
    if (ok) isEditing.value = false
  } finally {
    isSaving.value = false
  }
}

// Fetch tags on mount
onMounted(async () => {
  if (tagsStore.tags.length === 0) {
    try { await tagsStore.fetchTags() } catch { /* tags won't be available */ }
  }
})

function startResize(e: MouseEvent) {
  isResizing.value = true
  const startX = e.clientX
  const startWidth = panelWidth.value

  function onMouseMove(e: MouseEvent) {
    // Dragging left increases width, dragging right decreases
    const delta = startX - e.clientX
    const newWidth = Math.min(MAX_WIDTH, Math.max(MIN_WIDTH, startWidth + delta))
    panelWidth.value = newWidth
  }

  function onMouseUp() {
    isResizing.value = false
    document.removeEventListener('mousemove', onMouseMove)
    document.removeEventListener('mouseup', onMouseUp)
  }

  document.addEventListener('mousemove', onMouseMove)
  document.addEventListener('mouseup', onMouseUp)
}

// Initialize collapsed state when session data changes
watch(() => props.sessionData, (newData) => {
  if (newData?.panel_config?.sections) {
    for (const section of newData.panel_config.sections) {
      if (collapsedSections.value[section.id] === undefined) {
        collapsedSections.value[section.id] = section.default_collapsed
      }
    }
  }
}, { immediate: true })

function toggleSection(sectionId: string) {
  collapsedSections.value[sectionId] = !collapsedSections.value[sectionId]
}

function isSectionCollapsed(sectionId: string): boolean {
  return collapsedSections.value[sectionId] ?? false
}

function getFieldValue(key: string): string {
  if (!props.sessionData?.session_data) return '-'
  const value = props.sessionData.session_data[key]
  if (value === undefined || value === null || value === '') return '-'
  return String(value)
}

function getColorClass(color?: string): string {
  switch (color) {
    case 'success':
      return 'bg-green-100 text-green-800 dark:bg-green-900/30 dark:text-green-400'
    case 'warning':
      return 'bg-yellow-100 text-yellow-800 dark:bg-yellow-900/30 dark:text-yellow-400'
    case 'error':
      return 'bg-red-100 text-red-800 dark:bg-red-900/30 dark:text-red-400'
    case 'info':
      return 'bg-blue-100 text-blue-800 dark:bg-blue-900/30 dark:text-blue-400'
    default:
      return 'bg-muted text-muted-foreground'
  }
}

// The organization's units and departments, read once for everything the panel shows by name.
const placement = usePlacementOptions()
const placementUnits = placement.units
const placementDepartments = placement.departments
onMounted(placement.load)

const contactLookups = computed(() => ({
  typeLabel: (type: string) => t('contacts.types.' + type),
  unitName: placement.unitName,
  departmentName: placement.departmentName,
  defined: t('contacts.defined'),
}))

// What a field of the flow's panel shows. A registration field (contact:*) comes from the contact
// as it is now, not from the session, and has nothing to show when the data is empty or does not
// apply; a session variable keeps showing '-' when it is empty.
function resolveField(field: PanelFieldConfig): { visible: boolean; value: string } {
  if (isContactPanelField(field.key)) return resolveContactPanelField(field.key, props.contact, contactLookups.value)
  return { visible: true, value: getFieldValue(field.key) }
}

// Sections in order with only their visible fields; a section left without fields is dropped.
const sortedSections = computed(() => {
  const sections = props.sessionData?.panel_config?.sections
  if (!sections) return []
  return [...sections]
    .sort((a, b) => a.order - b.order)
    .map((section) => ({
      ...section,
      fields: [...section.fields]
        .sort((a, b) => a.order - b.order)
        .map((field) => ({ ...field, shown: resolveField(field) }))
        .filter((field) => field.shown.visible),
    }))
    .filter((section) => section.fields.length > 0)
})

// Get tags from contact
const contactTags = computed(() => {
  if (!props.contact.tags || !Array.isArray(props.contact.tags)) return []
  return props.contact.tags as string[]
})

// Contact metadata
const hasMetadata = computed(() => {
  const md = props.contact.metadata
  return md && typeof md === 'object' && Object.keys(md).length > 0
})

const metadataPrimitives = computed(() => {
  if (!hasMetadata.value) return []
  return Object.entries(props.contact.metadata).filter(
    ([, v]) => v === null || typeof v !== 'object'
  )
})

const metadataSections = computed(() => {
  if (!hasMetadata.value) return []
  return Object.entries(props.contact.metadata).filter(
    ([, v]) => v !== null && typeof v === 'object'
  )
})

// Get tag details for display
function getTagDetails(tagName: string): Tag | undefined {
  return tagsStore.getTagByName(tagName)
}

// Check if a tag is selected
function isTagSelected(tagName: string): boolean {
  return contactTags.value.includes(tagName)
}

// Toggle tag on contact
async function toggleTag(tagName: string) {
  if (isUpdatingTags.value) return

  const currentTags = [...contactTags.value]
  let newTags: string[]

  if (currentTags.includes(tagName)) {
    newTags = currentTags.filter(t => t !== tagName)
  } else {
    newTags = [...currentTags, tagName]
  }

  await updateContactTags(newTags)
}

// Remove tag from contact
async function removeTag(tagName: string) {
  if (isUpdatingTags.value) return

  const newTags = contactTags.value.filter(t => t !== tagName)
  await updateContactTags(newTags)
}

// Update contact tags via API
async function updateContactTags(tags: string[]) {
  isUpdatingTags.value = true
  try {
    await contactsService.updateTags(props.contact.id, tags)
    emit('tagsUpdated', tags)
    toast.success('Tags updated')
  } catch (e: any) {
    toast.error(e.response?.data?.message || 'Failed to update tags')
  } finally {
    isUpdatingTags.value = false
  }
}

</script>

<template>
  <div
    class="flex flex-col bg-muted/60 h-full relative"
    :class="isMobile ? 'w-full' : 'shrink-[1000]'"
    :style="!isMobile && { width: `${panelWidth}px`, minWidth: `${MIN_WIDTH}px` }"
  >
    <!-- Resize Handle — desktop only, the mobile pane is always full-width -->
    <div
      v-if="!isMobile"
      class="absolute left-0 top-0 bottom-0 w-1 cursor-col-resize hover:bg-primary/20 active:bg-primary/30 z-10 border-l"
      :class="{ 'bg-primary/30': isResizing }"
      @mousedown="startResize"
    />

    <!-- Header: title, close on the right (mobile: back arrow on the left) -->
    <div class="h-14 shrink-0 px-4 border-b bg-card flex items-center gap-2">
      <Button v-if="isMobile" variant="ghost" size="icon" class="-ml-2 h-8 w-8" :aria-label="$t('common.back')" @click="emit('close')">
        <ArrowLeft class="h-4 w-4" />
      </Button>
      <h3 class="flex-1 font-semibold text-[15px]">{{ $t('chat.contactInfo') }}</h3>
      <Button v-if="!isMobile" variant="ghost" size="icon" class="-mr-2 h-8 w-8" :aria-label="$t('common.close')" @click="emit('close')">
        <X class="h-4 w-4" />
      </Button>
    </div>

    <!-- Each block is a white card on the grey panel, like Bitrix's sidebar -->
    <ScrollArea orientation="vertical" class="flex-1">
      <div class="p-3 space-y-3">
        <!-- Contact Header -->
        <div class="relative flex flex-col items-center gap-3 rounded-xl bg-card p-5 text-center shadow-sm">
          <Avatar class="h-20 w-20 shrink-0">
            <AvatarImage :src="contact.avatar_url" />
            <AvatarFallback :class="'text-2xl bg-gradient-to-br text-white ' + getAvatarGradient(contact.name || contact.phone_number)">
              {{ getInitials(contact.name || contact.phone_number) }}
            </AvatarFallback>
          </Avatar>
          <div class="min-w-0 w-full">
          <div v-if="!(isEditing && canRenameContact)" class="flex items-center justify-center gap-1">
            <h4 id="contact-info-name" class="font-medium break-words min-w-0">{{ displayName }}</h4>
            <IconButton
              id="contact-info-copy-name"
              :icon="Copy"
              :label="$t('contacts.copyName')"
              class="h-6 w-6"
              @click="copyText(displayName)"
            />
          </div>
          <div v-else class="flex items-center gap-1">
            <Input
              id="contact-info-name-input"
              v-model="nameDraft"
              class="h-8"
              :placeholder="$t('contacts.editName')"
              :disabled="isSaving"
              @keyup.enter="saveAll"
            />
          </div>
          <div class="flex items-center justify-center gap-1 text-sm text-muted-foreground mt-1">
            <Phone class="h-3 w-3" />
            <span id="contact-info-phone">{{ contact.phone_number }}</span>
            <IconButton
              id="contact-info-copy-phone"
              :icon="Copy"
              :label="$t('contacts.copyPhone')"
              class="h-6 w-6"
              @click="copyText(contact.phone_number)"
            />
          </div>
          <!-- Which Meta ad brought this customer (first touch), when one did -->
          <div
            v-if="contact.ad_origin"
            class="mt-1 flex items-center justify-center gap-1 text-xs text-muted-foreground"
            data-testid="ad-origin"
            :title="contact.ad_origin.body || undefined"
          >
            <Megaphone class="h-3 w-3 shrink-0" aria-hidden="true" />
            <span class="truncate">
              {{ $t('contacts.adOrigin') }}: {{ contact.ad_origin.headline || contact.ad_origin.source_id || $t('contacts.adOriginUnnamed') }}
            </span>
            <span v-if="contact.ad_origin.clicks > 1">({{ $t('contacts.adOriginClicks', { n: contact.ad_origin.clicks }) }})</span>
          </div>
          </div>
          <IconButton
            v-if="canEdit && !isEditing"
            id="contact-info-edit-name"
            :icon="Pencil"
            :label="$t('contacts.editContact')"
            class="absolute right-2 top-2 h-7 w-7"
            @click="startEdit"
          />
        </div>

        <!-- Registration card: type and document always; unit/department only
             for a colaborador. Save/cancel live here, at the end of the
             editable fields, and also commit the name edited above. -->
        <div class="rounded-xl bg-card px-4 pb-4 pt-2 shadow-sm">
          <h5 class="flex items-center gap-2 py-2 text-sm font-medium">
            <SquareUser class="h-4 w-4 text-muted-foreground" aria-hidden="true" />
            {{ $t('contacts.registration') }}
          </h5>
          <ContactRegistrationSection
            ref="registrationRef"
            class="!mt-1"
            :contact="contact"
            :editing="isEditing && canEditRegistration"
            :units="placementUnits"
            :departments="placementDepartments"
            @updated="(registration) => emit('registrationUpdated', registration)"
            @submit="saveAll"
          />
          <div v-if="isEditing" class="flex justify-end gap-2 mt-3">
            <Button type="button" variant="ghost" size="sm" :disabled="isSaving" @click="isEditing = false">{{ $t('common.cancel') }}</Button>
            <Button id="contact-info-save-name" type="button" size="sm" :disabled="isSaving" @click="saveAll">
              <Loader2 v-if="isSaving" class="h-3.5 w-3.5 mr-1 animate-spin" />
              {{ $t('common.save') }}
            </Button>
          </div>
        </div>

        <!-- Tags Section (always shown) -->
        <div class="rounded-xl bg-card px-4 pb-4 pt-2 shadow-sm">
          <div class="flex items-center justify-between py-2">
            <h5 class="text-sm font-medium flex items-center gap-2">
              <Tags class="h-4 w-4 text-muted-foreground" />
              {{ $t('contacts.tags') }}
            </h5>
            <Popover v-if="canEditTags" v-model:open="tagSelectorOpen">
              <PopoverTrigger as-child>
                <Button variant="ghost" size="sm" class="h-7 px-2">
                  <Plus class="h-3.5 w-3.5" />
                </Button>
              </PopoverTrigger>
              <PopoverContent class="w-[200px] p-0" align="end">
                <Command>
                  <CommandInput :placeholder="$t('contacts.searchTags')" />
                  <CommandList>
                    <CommandEmpty>
                      <div class="py-4 text-center text-sm text-muted-foreground">
                        {{ $t('contacts.noTagsFound') }}
                      </div>
                    </CommandEmpty>
                    <CommandGroup>
                      <CommandItem
                        v-for="tag in tagsStore.tags"
                        :key="tag.name"
                        :value="tag.name"
                        class="flex items-center gap-2"
                        @select="toggleTag(tag.name)"
                      >
                        <div class="flex items-center gap-2 flex-1">
                          <span :class="['w-2 h-2 rounded-full', getTagColorClass(tag.color).split(' ')[0]]"></span>
                          <span>{{ tag.name }}</span>
                        </div>
                        <Check v-if="isTagSelected(tag.name)" class="h-4 w-4 text-primary" />
                      </CommandItem>
                    </CommandGroup>
                  </CommandList>
                </Command>
              </PopoverContent>
            </Popover>
          </div>

          <div class="flex flex-wrap gap-2 mt-2">
            <template v-if="contactTags.length > 0">
              <TagBadge
                v-for="tagName in contactTags"
                :key="tagName"
                :color="getTagDetails(tagName)?.color"
              >
                {{ tagName }}
                <button
                  v-if="canEditTags"
                  type="button"
                  class="ml-1 rounded-full hover:bg-black/10 dark:hover:bg-white/10 p-0.5 transition-colors"
                  :disabled="isUpdatingTags"
                  @click.stop="removeTag(tagName)"
                >
                  <X class="h-3 w-3" />
                </button>
              </TagBadge>
            </template>
            <span v-else class="text-sm text-muted-foreground">{{ $t('contacts.noTags') }}</span>
            <Loader2 v-if="isUpdatingTags" class="h-4 w-4 animate-spin text-muted-foreground" />
          </div>
        </div>

        <!-- Contact Metadata -->
        <div v-if="hasMetadata" class="space-y-3 rounded-xl bg-card p-4 shadow-sm">
          <!-- General section: top-level primitives -->
          <MetadataSection
            v-if="metadataPrimitives.length > 0"
            :label="$t('chat.generalSection')"
            :data="Object.fromEntries(metadataPrimitives)"
          />
          <!-- Object / array sections -->
          <MetadataSection
            v-for="[key, val] in metadataSections"
            :key="key"
            :label="formatLabel(key)"
            :data="val"
          />
        </div>

        <!-- Flow panel: nothing at all (not even the flow name) without a session or without anything to show -->
        <div v-if="props.sessionData && sortedSections.length > 0" class="space-y-2 rounded-xl bg-card p-4 shadow-sm">
          <!-- Flow Name Badge -->
          <div v-if="props.sessionData?.flow_name" class="flex items-center gap-2">
            <Badge variant="outline" class="text-xs">
              {{ props.sessionData?.flow_name }}
            </Badge>
          </div>

          <!-- Dynamic Sections -->
          <div v-for="section in sortedSections" :key="section.id" class="space-y-2 border-t pt-4">
            <Collapsible
              v-if="section.collapsible"
              :open="!isSectionCollapsed(section.id)"
              @update:open="toggleSection(section.id)"
            >
              <CollapsibleTrigger class="flex items-center justify-between w-full py-2 text-sm font-medium hover:text-primary transition-colors">
                <span>{{ section.label }}</span>
                <ChevronDown
                  :class="[
                    'h-4 w-4 transition-transform',
                    isSectionCollapsed(section.id) ? '-rotate-90' : ''
                  ]"
                />
              </CollapsibleTrigger>
              <CollapsibleContent>
                <div
                  :class="[
                    'grid gap-2 pt-2',
                    section.columns === 2 ? 'grid-cols-2' : 'grid-cols-1'
                  ]"
                >
                  <div
                    v-for="field in section.fields"
                    :key="field.key"
                    class="bg-muted/50 rounded-md px-3 py-2"
                  >
                    <p class="text-[10px] uppercase tracking-wide text-muted-foreground font-medium">{{ field.label }}</p>
                    <!-- Badge display -->
                    <span
                      v-if="field.display_type === 'badge'"
                      :class="['inline-flex items-center rounded-full px-2.5 py-0.5 text-xs font-semibold mt-1', getColorClass(field.color)]"
                    >
                      {{ field.shown.value }}
                    </span>
                    <!-- Tag display -->
                    <span
                      v-else-if="field.display_type === 'tag'"
                      :class="['inline-flex items-center rounded-md px-2 py-1 text-xs font-medium mt-1', getColorClass(field.color)]"
                    >
                      {{ field.shown.value }}
                    </span>
                    <!-- Default text display -->
                    <p v-else class="text-sm font-semibold break-words mt-0.5">{{ field.shown.value }}</p>
                  </div>
                </div>
              </CollapsibleContent>
            </Collapsible>

            <!-- Non-collapsible section -->
            <div v-else>
              <h5 class="py-2 text-sm font-medium">{{ section.label }}</h5>
              <div
                :class="[
                  'grid gap-2',
                  section.columns === 2 ? 'grid-cols-2' : 'grid-cols-1'
                ]"
              >
                <div
                  v-for="field in section.fields"
                  :key="field.key"
                  class="bg-muted/50 rounded-md px-3 py-2"
                >
                  <p class="text-[10px] uppercase tracking-wide text-muted-foreground font-medium">{{ field.label }}</p>
                  <!-- Badge display -->
                  <span
                    v-if="field.display_type === 'badge'"
                    :class="['inline-flex items-center rounded-full px-2.5 py-0.5 text-xs font-semibold mt-1', getColorClass(field.color)]"
                  >
                    {{ field.shown.value }}
                  </span>
                  <!-- Tag display -->
                  <span
                    v-else-if="field.display_type === 'tag'"
                    :class="['inline-flex items-center rounded-md px-2 py-1 text-xs font-medium mt-1', getColorClass(field.color)]"
                  >
                    {{ field.shown.value }}
                  </span>
                  <!-- Default text display -->
                  <p v-else class="text-sm font-semibold break-words mt-0.5">{{ field.shown.value }}</p>
                </div>
              </div>
            </div>
          </div>
        </div>

        <ContactSalesOpportunitiesPanel
          v-if="canReadSalesOpportunities"
          :contact-id="contact.id"
        />

        <ContactOccurrencesPanel
          v-if="canReadOccurrences"
          :contact-id="contact.id"
          :contact-phone="contact.phone_number"
          :contact-name="contact.profile_name || contact.name"
          :source-transfer-id="sourceTransferId"
        />
      </div>
    </ScrollArea>
  </div>
</template>
