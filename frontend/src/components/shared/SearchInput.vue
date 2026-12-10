<script setup lang="ts">
import { Input } from '@/components/ui/input'
import { Search, X } from 'lucide-vue-next'

const model = defineModel<string>({ default: '' })

withDefaults(defineProps<{
  placeholder?: string
  class?: string
  /** Accessible name of the field (falls back to the placeholder) and of the clear button. */
  label?: string
  clearLabel?: string
}>(), {
  placeholder: 'Search...',
  clearLabel: 'Clear',
})

function clear() {
  model.value = ''
}
</script>

<template>
  <div data-search-input class="relative" :class="$props.class">
    <Search aria-hidden="true" class="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground" />
    <Input
      v-model="model"
      :placeholder="placeholder"
      :aria-label="label || placeholder"
      class="pl-9 pr-8"
    />
    <button
      v-if="model"
      type="button"
      :aria-label="clearLabel"
      class="absolute right-2 top-1/2 -translate-y-1/2 h-5 w-5 rounded-full hover:bg-muted flex items-center justify-center"
      @click="clear"
    >
      <X class="h-3 w-3 text-muted-foreground" />
    </button>
  </div>
</template>
