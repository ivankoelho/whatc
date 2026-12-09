<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { toast } from 'vue-sonner'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Pencil, Trash2, AlertTriangle } from 'lucide-vue-next'
import { crmErrorMessage } from '@/lib/crmErrors'
import { crmService, salesFeaturesService } from '@/services/api'
import type { CRMStage, CRMStagePatch } from '@/services/api'

// The stage's settings from its header: colour, "requires direcionamento", SLA in days, and delete. The rules live
// on the server (validation, audit, SLA clock, legacy_key); this only edits the fields. When the organization's switch
// for a rule is off, the field still saves but a warning says it has no effect.
const props = defineProps<{ stage: CRMStage; canDelete: boolean }>()
const emit = defineEmits<{ saved: [stage: CRMStage]; delete: [stage: CRMStage] }>()

const { t } = useI18n()
const open = ref(false)
const color = ref('')
const requiresDirecionamento = ref(false)
const slaDays = ref<number | ''>('')
const saving = ref(false)
const features = ref<{ direcionamento: boolean; sla: boolean } | null>(null)

watch(open, (isOpen) => {
  if (!isOpen) return
  color.value = props.stage.color
  requiresDirecionamento.value = props.stage.requires_direcionamento
  slaDays.value = props.stage.sla_days ?? ''
  salesFeaturesService.get().then(r => { features.value = r.data.data }).catch(() => { features.value = null })
})

async function save() {
  // Only what changed (M3): a field left alone is not sent, so it cannot undo another admin's edit.
  const sla = slaDays.value === '' ? null : Number(slaDays.value)
  const patch: CRMStagePatch = {}
  if (color.value !== props.stage.color) patch.color = color.value
  if (requiresDirecionamento.value !== props.stage.requires_direcionamento) patch.requires_direcionamento = requiresDirecionamento.value
  if (sla !== (props.stage.sla_days ?? null)) patch.sla_days = sla
  if (!Object.keys(patch).length) {
    open.value = false
    return
  }
  saving.value = true
  try {
    const { data } = await crmService.updateStage(props.stage.id, patch)
    open.value = false
    emit('saved', data.data)
  } catch (e) {
    toast.error(crmErrorMessage(e, t('crmDeals.stageSaveFailed'), t))
  } finally {
    saving.value = false
  }
}

function remove() {
  open.value = false
  emit('delete', props.stage)
}
</script>

<template>
  <Popover v-model:open="open">
    <PopoverTrigger as-child>
      <button
        type="button"
        data-testid="stage-edit"
        class="shrink-0 rounded p-1 text-muted-foreground opacity-0 transition-opacity hover:bg-card/80 hover:text-foreground focus-visible:opacity-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring group-hover:opacity-100 data-[state=open]:opacity-100 [@media(hover:none)]:opacity-100"
        :aria-label="$t('crmDeals.stageEdit', { name: stage.name })"
      >
        <Pencil class="h-3.5 w-3.5" aria-hidden="true" />
      </button>
    </PopoverTrigger>
    <PopoverContent align="start" class="w-72 space-y-3 text-sm" data-testid="stage-popover">
      <label class="flex items-center justify-between gap-2">
        <span>{{ $t('crmDeals.stageColor') }}</span>
        <input v-model="color" type="color" data-testid="stage-color" class="h-7 w-12 cursor-pointer rounded border border-border bg-transparent" />
      </label>

      <div>
        <label class="flex items-center justify-between gap-2">
          <span>{{ $t('crmDeals.stageRequiresDirecionamento') }}</span>
          <input v-model="requiresDirecionamento" type="checkbox" data-testid="stage-direcionamento" class="h-4 w-4 accent-primary" />
        </label>
        <p v-if="features && !features.direcionamento" data-testid="warn-direcionamento" class="mt-1 flex gap-1 text-xs text-amber-600 dark:text-amber-400">
          <AlertTriangle class="mt-0.5 h-3 w-3 shrink-0" aria-hidden="true" />{{ $t('crmDeals.direcionamentoOff') }}
        </p>
      </div>

      <div>
        <label class="flex items-center justify-between gap-2">
          <span>{{ $t('crmDeals.stageSlaDays') }}</span>
          <Input v-model="slaDays" type="number" min="1" max="365" data-testid="stage-sla" class="h-8 w-20" :placeholder="$t('crmDeals.stageNoSla')" />
        </label>
        <p v-if="features && !features.sla" data-testid="warn-sla" class="mt-1 flex gap-1 text-xs text-amber-600 dark:text-amber-400">
          <AlertTriangle class="mt-0.5 h-3 w-3 shrink-0" aria-hidden="true" />{{ $t('crmDeals.slaOff') }}
        </p>
      </div>

      <div class="flex items-center justify-between gap-2 pt-1">
        <Button v-if="canDelete" variant="ghost" size="sm" class="text-destructive" data-testid="stage-delete" @click="remove">
          <Trash2 class="mr-1 h-3.5 w-3.5" aria-hidden="true" />{{ $t('common.delete') }}
        </Button>
        <Button size="sm" class="ml-auto" data-testid="stage-save" :loading="saving" @click="save">{{ $t('common.save') }}</Button>
      </div>
    </PopoverContent>
  </Popover>
</template>
