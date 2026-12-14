<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { ScrollArea } from '@/components/ui/scroll-area'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Badge } from '@/components/ui/badge'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { PageHeader, DataTable, CrudFormDialog, DeleteConfirmDialog, IconButton, ErrorState, type Column } from '@/components/shared'
import { softphoneService, usersService, type SipExtension } from '@/services/api'
import { useAuthStore } from '@/stores/auth'
import { useCrudState } from '@/composables/useCrudState'
import { toast } from 'vue-sonner'
import { Pencil, PhoneCall, Plus, Trash2 } from 'lucide-vue-next'
import { getErrorMessage } from '@/lib/api-utils'

const { t } = useI18n()
const auth = useAuthStore()
const canWrite = computed(() => auth.hasPermission('sip_extensions', 'write'))
const canDelete = computed(() => auth.hasPermission('sip_extensions', 'delete'))

interface ExtensionForm {
  user_id: string
  wss_url: string
  domain: string
  username: string
  password: string
  display_name: string
  enabled: boolean
}

const {
  items: extensions, isLoading, isSubmitting, isDialogOpen, editingItem, deleteDialogOpen, itemToDelete,
  formData, openCreateDialog, openEditDialog, openDeleteDialog, closeDialog, closeDeleteDialog,
} = useCrudState<SipExtension, ExtensionForm>({
  user_id: '', wss_url: '', domain: '', username: '', password: '', display_name: '', enabled: true,
})
const users = ref<{ id: string; full_name: string }[]>([])
const loadFailed = ref(false)

const columns = computed<Column<SipExtension>[]>(() => [
  { key: 'user_name', label: t('sipExtensions.user') },
  { key: 'username', label: t('sipExtensions.extension'), width: 'whitespace-nowrap' },
  { key: 'domain', label: t('sipExtensions.domain') },
  { key: 'enabled', label: t('sipExtensions.enabled'), align: 'center' },
  { key: 'actions', label: t('common.actions'), align: 'right' },
])

// Changing any of these sends the stored password somewhere else, so it must be typed again.
const passwordRequired = computed(() => {
  const e = editingItem.value
  const f = formData.value
  return !e || e.user_id !== f.user_id || e.wss_url !== f.wss_url.trim() || e.domain !== f.domain.trim() || e.username !== f.username.trim()
})

async function load() {
  isLoading.value = true
  loadFailed.value = false
  try {
    extensions.value = (await softphoneService.listExtensions()).data.data.extensions
  } catch {
    loadFailed.value = true
  } finally {
    isLoading.value = false
  }
}

async function loadUsers() {
  try {
    const res = await usersService.list({ limit: 500 })
    const data = (res.data as any).data ?? res.data
    users.value = data.users ?? []
  } catch (e) {
    toast.error(getErrorMessage(e, t('sipExtensions.usersFailed')))
  }
}

onMounted(() => {
  void load()
  if (canWrite.value) void loadUsers()
})

function create() {
  openCreateDialog()
  // Every extension lives on the same server: start from the last one registered.
  const known = extensions.value[0]
  if (known) Object.assign(formData.value, { wss_url: known.wss_url, domain: known.domain })
}

function edit(e: SipExtension) {
  openEditDialog(e, x => ({
    user_id: x.user_id, wss_url: x.wss_url, domain: x.domain, username: x.username,
    password: '', display_name: x.display_name, enabled: x.enabled,
  }))
}

async function save() {
  const f = formData.value
  if (!f.user_id || !f.wss_url.trim() || !f.domain.trim() || !f.username.trim() || (passwordRequired.value && !f.password)) {
    toast.error(t('sipExtensions.fillRequired'))
    return
  }
  isSubmitting.value = true
  try {
    if (editingItem.value) await softphoneService.updateExtension(editingItem.value.id, f)
    else await softphoneService.createExtension(f)
    toast.success(t('sipExtensions.saved'))
    formData.value.password = ''
    closeDialog()
    await load()
  } catch (e) {
    toast.error(getErrorMessage(e, t('sipExtensions.saveFailed')))
  } finally {
    isSubmitting.value = false
  }
}

async function remove() {
  if (!itemToDelete.value) return
  isSubmitting.value = true
  try {
    await softphoneService.deleteExtension(itemToDelete.value.id)
    closeDeleteDialog()
    await load()
  } catch (e) {
    toast.error(getErrorMessage(e, t('sipExtensions.deleteFailed')))
  } finally {
    isSubmitting.value = false
  }
}
</script>

<template>
  <div class="flex h-full flex-col bg-[#0a0a0b] light:bg-gray-50">
    <PageHeader :title="t('sipExtensions.title')" :description="t('sipExtensions.subtitle')" :icon="PhoneCall" icon-gradient="bg-gradient-to-br from-emerald-500 to-teal-600 shadow-emerald-500/20" back-link="/settings">
      <template v-if="canWrite" #actions>
        <Button variant="outline" size="sm" data-testid="extension-add" @click="create"><Plus class="mr-2 h-4 w-4" />{{ t('sipExtensions.add') }}</Button>
      </template>
    </PageHeader>

    <ErrorState
      v-if="loadFailed && !isLoading"
      :title="t('common.loadErrorTitle')"
      :description="t('common.loadErrorDescription')"
      :retry-label="t('common.retryLoad')"
      class="flex-1"
      @retry="load"
    />

    <ScrollArea v-else orientation="vertical" class="flex-1">
      <div class="mx-auto max-w-6xl p-6">
        <Card>
          <CardHeader>
            <CardTitle>{{ t('sipExtensions.cardTitle') }}</CardTitle>
            <CardDescription>{{ t('sipExtensions.cardDesc') }}</CardDescription>
          </CardHeader>
          <CardContent>
            <DataTable
              :items="extensions"
              :columns="columns"
              :is-loading="isLoading"
              :empty-icon="PhoneCall"
              :empty-title="t('sipExtensions.empty')"
              :empty-description="t('sipExtensions.emptyDesc')"
              item-name="extensions"
            >
              <template #cell-user_name="{ item }"><span class="font-medium">{{ item.user_name || '—' }}</span></template>
              <template #cell-username="{ item }"><span class="tabular-nums">{{ item.username }}</span></template>
              <template #cell-domain="{ item }"><span class="text-muted-foreground">{{ item.domain }}</span></template>
              <template #cell-enabled="{ item }">
                <Badge :variant="item.enabled ? 'success' : 'secondary'">{{ item.enabled ? t('common.yes') : t('common.no') }}</Badge>
              </template>
              <template #cell-actions="{ item }">
                <div class="flex items-center justify-end gap-1">
                  <IconButton v-if="canWrite" :icon="Pencil" :label="t('sipExtensions.edit')" class="h-8 w-8" @click="edit(item)" />
                  <IconButton v-if="canDelete" :label="t('sipExtensions.deleteTitle')" class="h-8 w-8" @click="openDeleteDialog(item)">
                    <Trash2 class="h-4 w-4 text-destructive" />
                  </IconButton>
                </div>
              </template>
            </DataTable>
          </CardContent>
        </Card>
      </div>
    </ScrollArea>

    <CrudFormDialog
      v-model:open="isDialogOpen"
      :is-editing="!!editingItem"
      :is-submitting="isSubmitting"
      :edit-title="t('sipExtensions.edit')"
      :create-title="t('sipExtensions.add')"
      :edit-description="t('sipExtensions.formDesc')"
      :create-description="t('sipExtensions.formDesc')"
      :edit-submit-label="t('common.save')"
      :create-submit-label="t('common.save')"
      :cancel-label="t('common.cancel')"
      max-width="max-w-md"
      @submit="save"
    >
      <div class="space-y-4">
        <div class="space-y-2">
          <Label for="ext-user">{{ t('sipExtensions.user') }}</Label>
          <Select v-model="formData.user_id">
            <SelectTrigger id="ext-user"><SelectValue :placeholder="t('sipExtensions.userPlaceholder')" /></SelectTrigger>
            <SelectContent>
              <SelectItem v-for="u in users" :key="u.id" :value="u.id">{{ u.full_name }}</SelectItem>
            </SelectContent>
          </Select>
        </div>
        <div class="grid grid-cols-2 gap-3">
          <div class="space-y-2">
            <Label for="ext-username">{{ t('sipExtensions.extension') }}</Label>
            <Input id="ext-username" v-model="formData.username" autocomplete="off" maxlength="100" />
          </div>
          <div class="space-y-2">
            <Label for="ext-password">{{ t('sipExtensions.password') }}</Label>
            <Input id="ext-password" v-model="formData.password" type="password" autocomplete="new-password" maxlength="200" :placeholder="passwordRequired ? '' : t('sipExtensions.passwordKeep')" />
          </div>
        </div>
        <div class="space-y-2">
          <Label for="ext-wss">{{ t('sipExtensions.wssUrl') }}</Label>
          <Input id="ext-wss" v-model="formData.wss_url" placeholder="wss://pabx.exemplo.com.br:8082" maxlength="255" />
        </div>
        <div class="space-y-2">
          <Label for="ext-domain">{{ t('sipExtensions.domain') }}</Label>
          <Input id="ext-domain" v-model="formData.domain" placeholder="pabx.exemplo.com.br" maxlength="255" />
        </div>
        <div class="space-y-2">
          <Label for="ext-display">{{ t('sipExtensions.displayName') }}</Label>
          <Input id="ext-display" v-model="formData.display_name" maxlength="100" />
        </div>
        <div class="flex items-center justify-between gap-4 pt-2">
          <Label for="ext-enabled">{{ t('sipExtensions.enabled') }}</Label>
          <Switch id="ext-enabled" :checked="formData.enabled" @update:checked="formData.enabled = $event" />
        </div>
      </div>
    </CrudFormDialog>

    <DeleteConfirmDialog v-model:open="deleteDialogOpen" :title="t('sipExtensions.deleteTitle')" :item-name="itemToDelete?.username" :is-submitting="isSubmitting" @confirm="remove">
      <p class="text-sm text-muted-foreground">{{ t('sipExtensions.deleteWarning') }}</p>
    </DeleteConfirmDialog>
  </div>
</template>
