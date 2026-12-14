<script setup lang="ts">
// Telephony: the server is set up once here; each extension is registered on its user's page.
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { ScrollArea } from '@/components/ui/scroll-area'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Badge } from '@/components/ui/badge'
import { PageHeader, DataTable, ErrorState, type Column } from '@/components/shared'
import { softphoneService, type SipExtension } from '@/services/api'
import { useAuthStore } from '@/stores/auth'
import { toast } from 'vue-sonner'
import { Loader2, PhoneCall } from 'lucide-vue-next'
import { getErrorMessage } from '@/lib/api-utils'

const { t } = useI18n()
const auth = useAuthStore()
const canWrite = computed(() => auth.hasPermission('sip_extensions', 'write'))

const extensions = ref<SipExtension[]>([])
const saved = ref({ wss_url: '', domain: '' })
const server = ref({ wss_url: '', domain: '' })
const isLoading = ref(true)
const loadFailed = ref(false)
const isSaving = ref(false)

const changed = computed(() => server.value.wss_url.trim() !== saved.value.wss_url || server.value.domain.trim() !== saved.value.domain)
const erasesPasswords = computed(() => changed.value && extensions.value.some(e => e.has_password))

const columns = computed<Column<SipExtension>[]>(() => [
  { key: 'user_name', label: t('sipExtensions.user') },
  { key: 'username', label: t('sipExtensions.extension'), width: 'whitespace-nowrap' },
  { key: 'status', label: t('sipExtensions.status'), align: 'right' },
])

async function load() {
  isLoading.value = true
  loadFailed.value = false
  try {
    const [srv, list] = await Promise.all([softphoneService.getServer(), softphoneService.listExtensions()])
    saved.value = { wss_url: srv.data.data.wss_url, domain: srv.data.data.domain }
    server.value = { ...saved.value }
    extensions.value = list.data.data.extensions
  } catch {
    loadFailed.value = true
  } finally {
    isLoading.value = false
  }
}

async function save() {
  isSaving.value = true
  try {
    const { passwords_erased } = (await softphoneService.saveServer({ wss_url: server.value.wss_url.trim(), domain: server.value.domain.trim() })).data.data
    toast.success(t('sipExtensions.serverSaved'), passwords_erased ? { description: t('sipExtensions.passwordsErased') } : undefined)
    await load()
  } catch (e) {
    toast.error(getErrorMessage(e, t('sipExtensions.serverFailed')))
  } finally {
    isSaving.value = false
  }
}

onMounted(load)
</script>

<template>
  <div class="flex h-full flex-col bg-[#0a0a0b] light:bg-gray-50">
    <PageHeader :title="t('sipExtensions.title')" :description="t('sipExtensions.subtitle')" :icon="PhoneCall" icon-gradient="bg-gradient-to-br from-emerald-500 to-teal-600 shadow-emerald-500/20" back-link="/settings" />

    <ErrorState
      v-if="loadFailed && !isLoading"
      :title="t('common.loadErrorTitle')"
      :description="t('common.loadErrorDescription')"
      :retry-label="t('common.retryLoad')"
      class="flex-1"
      @retry="load"
    />

    <ScrollArea v-else orientation="vertical" class="flex-1">
      <div class="mx-auto max-w-4xl space-y-6 p-6 max-md:p-3">
        <Card>
          <CardHeader>
            <CardTitle>{{ t('sipExtensions.serverTitle') }}</CardTitle>
            <CardDescription>{{ t('sipExtensions.serverDesc') }}</CardDescription>
          </CardHeader>
          <CardContent>
            <form class="space-y-4" @submit.prevent="save">
              <div class="grid gap-4 md:grid-cols-2">
                <div class="space-y-2">
                  <Label for="sip-wss">{{ t('sipExtensions.wssUrl') }}</Label>
                  <Input id="sip-wss" v-model="server.wss_url" placeholder="wss://pabx.exemplo.com.br:8082" maxlength="255" :disabled="!canWrite || isLoading" />
                </div>
                <div class="space-y-2">
                  <Label for="sip-domain">{{ t('sipExtensions.domain') }}</Label>
                  <Input id="sip-domain" v-model="server.domain" placeholder="pabx.exemplo.com.br" maxlength="255" :disabled="!canWrite || isLoading" />
                </div>
              </div>
              <p v-if="erasesPasswords" class="text-sm text-amber-600" role="alert">{{ t('sipExtensions.eraseWarning') }}</p>
              <div v-if="canWrite" class="flex justify-end">
                <Button type="submit" :disabled="isSaving || !changed || !server.wss_url.trim() || !server.domain.trim()" data-testid="sip-server-save">
                  <Loader2 v-if="isSaving" class="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />{{ t('common.save') }}
                </Button>
              </div>
            </form>
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardTitle>{{ t('sipExtensions.cardTitle') }}</CardTitle>
            <CardDescription>
              {{ t('sipExtensions.cardDesc') }}
              <RouterLink v-if="auth.hasPermission('users', 'read')" to="/settings/users" class="text-primary hover:underline">{{ t('sipExtensions.openUsers') }}</RouterLink>
            </CardDescription>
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
              <template #cell-user_name="{ item }">
                <RouterLink v-if="auth.hasPermission('users', 'read')" :to="`/settings/users/${item.user_id}`" class="font-medium hover:underline">{{ item.user_name || '—' }}</RouterLink>
                <span v-else class="font-medium">{{ item.user_name || '—' }}</span>
              </template>
              <template #cell-username="{ item }"><span class="tabular-nums">{{ item.username }}</span></template>
              <template #cell-status="{ item }">
                <Badge :variant="!item.has_password ? 'destructive' : item.enabled ? 'success' : 'secondary'">
                  {{ t(!item.has_password ? 'sipExtensions.noPassword' : item.enabled ? 'common.active' : 'common.inactive') }}
                </Badge>
              </template>
            </DataTable>
          </CardContent>
        </Card>
      </div>
    </ScrollArea>
  </div>
</template>
