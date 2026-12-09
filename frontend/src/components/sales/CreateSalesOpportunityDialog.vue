<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { toast } from 'vue-sonner'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { SALES_UNITS, parseDecimalInput, unitAbbr } from '@/lib/salesUnits'
import MoneyInput from '@/components/sales/MoneyInput.vue'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { salesOpportunitiesService } from '@/services/api'
import type { SalesOpportunity } from '@/services/api'
import { getErrorMessage } from '@/lib/api-utils'
import { Loader2 } from 'lucide-vue-next'

// stageId: the CRM board's quick deal opens it straight in that column's stage.
const props = defineProps<{ open: boolean; contactId: string; stageId?: string }>()
const emit = defineEmits<{ 'update:open': [value: boolean]; created: [opportunity: SalesOpportunity] }>()

const { t } = useI18n()

const interest = ref('')
const estimatedValue = ref('')
const estimatedQuantity = ref('')
const NONE = 'none' // the Select cannot hold an empty value
const unit = ref<string>(NONE)
const isSubmitting = ref(false)

watch(() => props.open, isOpen => {
  if (isOpen) {
    interest.value = ''
    estimatedValue.value = ''
    estimatedQuantity.value = ''
    unit.value = NONE
  }
})

function closeDialog() {
  emit('update:open', false)
}

async function submit() {
  const value = parseDecimalInput(estimatedValue.value)
  if (Number.isNaN(value)) {
    toast.error(t('sales.estimatedValueInvalid'))
    return
  }

  const quantity = parseDecimalInput(estimatedQuantity.value)
  if (Number.isNaN(quantity)) {
    toast.error(t('sales.quantityInvalid'))
    return
  }

  isSubmitting.value = true
  try {
    const { data } = await salesOpportunitiesService.create({
      contact_id: props.contactId,
      interest: interest.value.trim() || undefined,
      estimated_value: value,
      estimated_quantity: quantity,
      unit_of_measure: unit.value === NONE ? undefined : unit.value,
      stage_id: props.stageId,
    })
    // One open deal per contact: when the contact already has one, it comes back unchanged and we say so.
    if (data.data.existing) toast.info(t('sales.opportunityExists', { number: data.data.opportunity_number }))
    else toast.success(t('sales.opportunityCreated'))
    emit('created', data.data)
    emit('update:open', false)
  } catch (e) {
    // 409: the contact's open deal is someone else's and out of the caller's scope (M6); the API says nothing more.
    const status = (e as { response?: { status?: number } })?.response?.status
    toast.error(status === 409 ? t('sales.opportunityExistsOtherOwner') : getErrorMessage(e, t('sales.opportunityCreateFailed')))
  } finally {
    isSubmitting.value = false
  }
}
</script>

<template>
  <Dialog :open="open" @update:open="emit('update:open', $event)">
    <DialogContent class="sm:max-w-md">
      <DialogHeader>
        <DialogTitle>{{ $t('sales.createDialogTitle') }}</DialogTitle>
        <DialogDescription>{{ $t('sales.createDialogDesc') }}</DialogDescription>
      </DialogHeader>
      <div class="space-y-4 py-4">
        <div class="space-y-2">
          <Label>{{ $t('sales.interest') }}</Label>
          <Textarea v-model="interest" :placeholder="$t('sales.interestPlaceholder')" :rows="3" />
        </div>
        <div class="space-y-2">
          <Label>{{ $t('sales.columnEstimatedValue') }}</Label>
          <MoneyInput v-model="estimatedValue" :placeholder="$t('sales.estimatedValuePlaceholder')" />
        </div>
        <div class="grid grid-cols-2 gap-3">
          <div class="space-y-2">
            <Label>{{ $t('sales.estimatedQuantity') }}</Label>
            <Input v-model="estimatedQuantity" type="text" inputmode="decimal" placeholder="0" />
          </div>
          <div class="space-y-2">
            <Label>{{ $t('sales.unit') }}</Label>
            <Select v-model="unit">
              <SelectTrigger><SelectValue /></SelectTrigger>
              <SelectContent>
                <SelectItem :value="NONE">{{ $t('sales.unitNone') }}</SelectItem>
                <SelectItem v-for="u in SALES_UNITS" :key="u" :value="u"><span class="font-medium">{{ unitAbbr(u) }}</span><template #description>{{ $t('sales.units.' + u) }}</template></SelectItem>
              </SelectContent>
            </Select>
          </div>
        </div>
      </div>
      <div class="flex justify-end gap-2">
        <Button variant="outline" @click="closeDialog">{{ $t('common.cancel') }}</Button>
        <Button :disabled="isSubmitting" @click="submit">
          <Loader2 v-if="isSubmitting" class="h-4 w-4 mr-2 animate-spin" />
          {{ $t('sales.createOpportunity') }}
        </Button>
      </div>
    </DialogContent>
  </Dialog>
</template>
