<script setup lang="ts">
import { ref, computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { crmErrorMessage } from '@/lib/crmErrors'
import { crmService } from '@/services/api'
import type { CRMStage } from '@/services/api'

// Deleting a stage: its deals (open and closed) move to another stage of the pipeline, without restarting their SLA.
// The destination is required when the board shows open deals in it or the stage stands for a legacy stage; the
// server has the last word (closed deals, last stage...) and its 409 is shown here, with the dialog left open.
const props = defineProps<{ open: boolean; stage: CRMStage | null; stages: CRMStage[]; openDeals: number }>()
const emit = defineEmits<{ 'update:open': [value: boolean]; deleted: [] }>()

const { t } = useI18n()
const destination = ref('')
const error = ref('')
const deleting = ref(false)

watch(() => props.open, (isOpen) => {
  if (!isOpen) return
  destination.value = ''
  error.value = ''
})

// A stage standing for a legacy stage hands it to the destination, which can't already stand for another.
const destinations = computed(() =>
  props.stages.filter(s => s.id !== props.stage?.id && !(props.stage?.legacy_key && s.legacy_key)))
const needsDestination = computed(() => props.openDeals > 0 || !!props.stage?.legacy_key)

async function confirm() {
  if (!props.stage) return
  deleting.value = true
  error.value = ''
  try {
    await crmService.deleteStage(props.stage.id, destination.value || undefined)
    emit('update:open', false)
    emit('deleted')
  } catch (e) {
    error.value = crmErrorMessage(e, t('crmDeals.stageDeleteFailed'), t)
  } finally {
    deleting.value = false
  }
}
</script>

<template>
  <Dialog :open="open" @update:open="emit('update:open', $event)">
    <DialogContent class="sm:max-w-md" data-testid="delete-stage-dialog">
      <DialogHeader>
        <DialogTitle>{{ $t('crmDeals.stageDeleteTitle', { name: stage?.name }) }}</DialogTitle>
        <DialogDescription>{{ $t('crmDeals.stageDeleteDescription') }}</DialogDescription>
      </DialogHeader>

      <label class="block space-y-1.5 text-sm">
        <span>{{ $t('crmDeals.stageMoveDealsTo') }}<template v-if="needsDestination"> *</template></span>
        <Select v-model="destination">
          <SelectTrigger data-testid="delete-destination" :aria-label="$t('crmDeals.stageMoveDealsTo')">
            <SelectValue :placeholder="$t('crmDeals.stageChooseDestination')" />
          </SelectTrigger>
          <SelectContent>
            <SelectItem v-for="s in destinations" :key="s.id" :value="s.id">{{ s.name }}</SelectItem>
          </SelectContent>
        </Select>
      </label>
      <p v-if="openDeals > 0" class="text-xs text-muted-foreground">{{ $t('crmDeals.stageHasDeals', { count: openDeals }) }}</p>
      <p v-if="error" role="alert" data-testid="delete-error" class="text-sm text-destructive">{{ error }}</p>

      <DialogFooter>
        <Button variant="outline" @click="emit('update:open', false)">{{ $t('common.cancel') }}</Button>
        <Button
          variant="destructive"
          data-testid="delete-confirm"
          :disabled="needsDestination && !destination"
          :loading="deleting"
          @click="confirm"
        >{{ $t('common.delete') }}</Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>
</template>
