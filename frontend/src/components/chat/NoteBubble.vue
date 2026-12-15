<script setup lang="ts">
import { ref, nextTick } from 'vue'
import { useI18n } from 'vue-i18n'
import { toast } from 'vue-sonner'
import { Lock, Pencil, Trash2 } from 'lucide-vue-next'
import { Button } from '@/components/ui/button'
import { Textarea } from '@/components/ui/textarea'
import { useNotesStore } from '@/stores/notes'
import { useAuthStore } from '@/stores/auth'
import { formatTime } from '@/lib/datetime'
import type { ConversationNote } from '@/services/api'

// An internal note shown in the conversation timeline: never sent to the customer, amber so it cannot be
// mistaken for a message. Only its author edits or deletes it.
const props = defineProps<{ note: ConversationNote; contactId: string }>()

const { t } = useI18n()
const notesStore = useNotesStore()
const authStore = useAuthStore()

const editing = ref(false)
const draft = ref('')
const saving = ref(false)
const editor = ref<InstanceType<typeof Textarea> | null>(null)

function startEdit() {
  draft.value = props.note.content
  editing.value = true
  nextTick(() => (editor.value?.$el as HTMLTextAreaElement | undefined)?.focus())
}

async function save() {
  const content = draft.value.trim()
  if (!content || saving.value) return
  saving.value = true
  try {
    await notesStore.updateNote(props.contactId, props.note.id, content)
    editing.value = false
    toast.success(t('chat.noteUpdated'))
  } catch {
    toast.error(t('chat.noteUpdateFailed'))
  } finally {
    saving.value = false
  }
}

async function remove() {
  if (!confirm(t('chat.confirmDeleteNote'))) return
  try {
    await notesStore.deleteNote(props.contactId, props.note.id)
    toast.success(t('chat.noteDeleted'))
  } catch {
    toast.error(t('chat.noteDeleteFailed'))
  }
}
</script>

<template>
  <div :id="`note-${note.id}`" data-testid="note-bubble" class="flex justify-end">
    <!-- Only the bubble itself (hover or tap), not the empty width of the row, shows the actions -->
    <div tabindex="-1" class="chat-bubble group outline-none relative border border-dashed border-amber-500/40 bg-amber-500/10 light:border-amber-300 light:bg-amber-50">
      <div class="mb-0.5 flex items-center gap-1 text-[11px] font-medium text-amber-400 light:text-amber-700">
        <Lock class="h-3 w-3" aria-hidden="true" />
        {{ $t('chat.internalNote') }} · {{ note.created_by_name }}
      </div>
      <template v-if="editing">
        <Textarea
          ref="editor"
          v-model="draft"
          class="min-h-[60px] text-sm"
          @keydown.meta.enter.prevent="save"
          @keydown.ctrl.enter.prevent="save"
          @keydown.esc.prevent="editing = false"
        />
        <div class="mt-1.5 flex justify-end gap-1">
          <Button size="sm" variant="ghost" class="h-7" @click="editing = false">{{ $t('chat.cancelEdit') }}</Button>
          <Button size="sm" class="h-7" :disabled="!draft.trim() || saving" @click="save">{{ $t('chat.saveNote') }}</Button>
        </div>
      </template>
      <p v-else class="whitespace-pre-wrap text-white/90 light:text-gray-900">{{ note.content }}</p>
      <span class="chat-bubble-time block clear-both">{{ formatTime(note.created_at) }}</span>

      <!-- Same floating toolbar as the messages' actions, for the author only -->
      <div
        v-if="!editing && note.created_by_id === authStore.user?.id"
        class="absolute -top-3 right-2 z-10 flex items-center gap-0.5 rounded-full border border-white/10 light:border-gray-200 bg-[#1c1c1f] light:bg-white px-0.5 shadow-md opacity-0 pointer-events-none group-hover:opacity-100 group-hover:pointer-events-auto group-focus-within:opacity-100 group-focus-within:pointer-events-auto transition-opacity"
      >
        <Button variant="ghost" size="icon" class="h-6 w-6 rounded-full" :aria-label="$t('chat.editNote')" @click="startEdit">
          <Pencil class="h-3 w-3" aria-hidden="true" />
        </Button>
        <Button variant="ghost" size="icon" class="h-6 w-6 rounded-full hover:text-destructive" :aria-label="$t('chat.deleteNote')" @click="remove">
          <Trash2 class="h-3 w-3" aria-hidden="true" />
        </Button>
      </div>
    </div>
  </div>
</template>
