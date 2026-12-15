<script setup lang="ts">
import { ref, computed } from 'vue'
import { Lock, Loader2 } from 'lucide-vue-next'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { ScrollArea } from '@/components/ui/scroll-area'
import { Button } from '@/components/ui/button'
import { useNotesStore } from '@/stores/notes'
import { formatDateTime } from '@/lib/datetime'
import type { ConversationNote } from '@/services/api'

// Quick read of a contact's internal notes from the chat header: full text, newest first, without scrolling
// the conversation. "Show in conversation" hands the note to the chat, which loads and scrolls to it.
const props = defineProps<{ contactId: string }>()
const emit = defineEmits<{ jump: [note: ConversationNote] }>()

const notesStore = useNotesStore()
const open = ref(false)
const newestFirst = computed(() => [...notesStore.notes].reverse())

function jump(note: ConversationNote) {
  open.value = false
  emit('jump', note)
}
</script>

<template>
  <Popover v-model:open="open">
    <PopoverTrigger as-child>
      <slot />
    </PopoverTrigger>
    <PopoverContent align="end" class="w-80 max-w-[calc(100vw-1rem)] p-0" data-testid="notes-list">
      <div class="flex items-center gap-1.5 border-b px-3 py-2.5 text-sm font-medium">
        <Lock class="h-3.5 w-3.5 text-amber-500" aria-hidden="true" />
        {{ $t('chat.notesCount', { count: notesStore.notes.length }) }}
      </div>
      <p v-if="!notesStore.notes.length" class="px-3 py-6 text-center text-sm text-muted-foreground">
        {{ $t('chat.noNotes') }}
      </p>
      <ScrollArea v-else orientation="vertical" class="max-h-[60vh] [&>[data-reka-scroll-area-viewport]]:max-h-[60vh]">
        <div
          v-for="note in newestFirst"
          :key="note.id"
          data-testid="notes-list-item"
          class="border-b px-3 py-2.5 text-sm last:border-b-0"
        >
          <div class="text-[11px] text-muted-foreground">{{ note.created_by_name }} · {{ formatDateTime(note.created_at) }}</div>
          <p class="mt-0.5 whitespace-pre-wrap [overflow-wrap:anywhere]">{{ note.content }}</p>
          <button type="button" class="mt-1 text-xs text-primary hover:underline" @click="jump(note)">
            {{ $t('chat.showInConversation') }}
          </button>
        </div>
        <div v-if="notesStore.hasMore" class="p-2">
          <Button
            variant="ghost"
            size="sm"
            class="w-full"
            :disabled="notesStore.isLoadingOlder"
            @click="notesStore.fetchOlderNotes(props.contactId)"
          >
            <Loader2 v-if="notesStore.isLoadingOlder" class="mr-1 h-3.5 w-3.5 animate-spin" />
            {{ $t('chat.loadMoreNotes') }}
          </Button>
        </div>
      </ScrollArea>
    </PopoverContent>
  </Popover>
</template>
