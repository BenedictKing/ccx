<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { ChevronDown } from 'lucide-vue-next'
import SiteAccountDetails from '@/components/site-accounts/SiteAccountDetails.vue'
import SiteAccountSync from '@/components/site-accounts/SiteAccountSync.vue'
import { useAdminApi, AdminApiError } from '@/composables/useAdminApi'
import { useLanguage } from '@/composables/useLanguage'
import { siteAccountLabel, useSiteAccounts } from '@/composables/useSiteAccounts'
import { useStatus } from '@/composables/useStatus'
import { formatSiteGroupLabel } from '@/utils/group-multiplier'
import type { AgentPlatform } from '@/types'
import type {
  SiteAccount,
  SiteAccountInspection,
  SiteAccountUpsertRequest,
  SiteGroupPreview,
  SiteProvisionPreview,
  SiteProvisionRequest,
  SiteProvisionResult,
  SiteVerifyRequestResponse
} from '../../../../../frontend/src/services/api-types'
import SiteProvisionReview from './SiteProvisionReview.vue'

const emit = defineEmits<{ configureAgent: [AgentPlatform] }>()
const api = useAdminApi()
const { t } = useLanguage()
const { status } = useStatus()
const { accounts, accountsError, loadingAccounts, refreshAccounts, syncingAccount, syncResults, syncAccount } =
  useSiteAccounts()
const accountsPath = '/api/siteaccess/accounts'
const protocols = ['messages', 'chat', 'responses', 'gemini'] as const
type Protocol = (typeof protocols)[number]
const protocolAgents: Partial<Record<Protocol, AgentPlatform>> = {
  messages: 'claude',
  chat: 'opencode',
  responses: 'codex'
}
const agentNames: Record<AgentPlatform, string> = { claude: 'Claude Code', opencode: 'OpenCode', codex: 'Codex' }
const steps = ['site', 'groups', 'models', 'acceptance'] as const
const stepLabels = ['stepSite', 'stepProtocol', 'stepModels', 'stepAcceptance'] as const
const step = ref<(typeof steps)[number]>('site')
const uid = ref('')
const siteType = ref('newapi')
const credentialMode = ref<'management' | 'key'>('management')
const baseUrl = ref('')
const accessToken = ref('')
const userId = ref('')
const authTokenMode = ref('bearer')
const protocol = ref<Protocol>('responses')
const agent = ref<AgentPlatform | ''>('codex')
const modelsText = ref('')
const maxMultiplier = ref('1')
const allowModelFallback = ref(false)
const autoSyncGroups = ref(false)
const maxAttempts = ref('6')
const maxWaitSeconds = ref('90')
const excludedGroups = ref<string[]>([])
const existingTokenIds = ref<Record<string, number | undefined>>({})
let mappingId = 0
const mappings = ref<{ id: number; from: string; to: string }[]>([])
const inspection = ref<SiteAccountInspection | null>(null)
const pending = ref<{
  account: SiteAccountUpsertRequest
  provision: SiteProvisionRequest
  preview: SiteProvisionPreview
} | null>(null)
const result = ref<SiteProvisionResult | null>(null)
const busy = ref(false)
const message = ref('')
const operationError = ref('')
const savedLabel = ref('')
const expandedAccounts = ref<string[]>([])

const accountsBySite = computed(() => {
  const sites = new Map<string, { baseUrl: string; siteType: string; accounts: SiteAccount[] }>()
  for (const account of accounts.value) {
    const key = `${account.siteType}:${account.baseUrl}`
    if (!sites.has(key)) sites.set(key, { baseUrl: account.baseUrl, siteType: account.siteType, accounts: [] })
    sites.get(key)!.accounts.push(account)
  }
  return [...sites.values()]
})
const models = computed(() => [
  ...new Set(
    modelsText.value
      .split(/[,\n]/)
      .map(value => value.trim())
      .filter(Boolean)
  )
])
const groups = computed(() => inspection.value?.groups ?? [])
const remoteKeys = computed(() => inspection.value?.keys ?? [])
const modelOptions = computed(() => [...new Set(groups.value.flatMap(group => group.models || []))].sort())
const connectionUrl = computed(() => `${status.value.url}${protocol.value === 'messages' ? '' : '/v1'}`)
const suggestedAgent = computed(() => protocolAgents[protocol.value])
const accountLabel = (account: SiteAccount) => siteAccountLabel(account, t)
const savedAccount = computed(() => accounts.value.find(account => account.uid === uid.value))
const mutating = computed(() => busy.value || !!syncingAccount.value)
const eligible = (group: SiteGroupPreview) =>
  !group.error &&
  typeof group.ratio === 'number' &&
  Number.isFinite(group.ratio) &&
  group.ratio <= Number(maxMultiplier.value) &&
  models.value.length > 0 &&
  (group.modelsUnknown || models.value.some(model => group.models?.includes(model)))
const selectedGroups = computed(() =>
  credentialMode.value === 'key'
    ? ['imported']
    : groups.value
        .filter(group => eligible(group) && !excludedGroups.value.includes(group.name))
        .map(group => group.name)
)
const invalidMapping = computed(() => {
  const defined = mappings.value.filter(row => row.from.trim() || row.to)
  return (
    defined.some(row => !row.from.trim() || !models.value.includes(row.to)) ||
    new Set(defined.map(row => row.from.trim())).size !== defined.length
  )
})

onMounted(refreshAccounts)
watch(protocol, () =>
  restorePlan(inspection.value?.account ?? accounts.value.find(account => account.uid === uid.value))
)
watch(
  () => accounts.value,
  () => {
    if (accountsError.value) return
    expandedAccounts.value = expandedAccounts.value.filter(uid => accounts.value.some(account => account.uid === uid))
  }
)

function restorePlan(account?: SiteAccount) {
  const plan = account?.plans?.find(item => item.protocol === protocol.value)
  agent.value = !plan || plan.agent === suggestedAgent.value ? (suggestedAgent.value ?? '') : ''
  modelsText.value = (plan?.models || []).join(', ')
  maxMultiplier.value = String(plan?.maxMultiplier ?? 1)
  allowModelFallback.value = !!plan?.allowModelFallback
  autoSyncGroups.value = !!plan?.autoSyncGroups
  maxAttempts.value = String(plan?.maxAttempts || 6)
  maxWaitSeconds.value = String(plan?.maxWaitSeconds || 90)
  excludedGroups.value = [...(plan?.excludeGroups || [])]
  existingTokenIds.value = { ...plan?.existingTokenIds }
  mappings.value = Object.entries(plan?.modelMapping || {})
    .filter(([from, to]) => from !== to && !(['claude', 'sol'].includes(from) && to === plan?.models?.[0]))
    .map(([from, to]) => ({ id: ++mappingId, from, to }))
}

function toggleAccount(uid: string) {
  expandedAccounts.value = expandedAccounts.value.includes(uid)
    ? expandedAccounts.value.filter(item => item !== uid)
    : [...expandedAccounts.value, uid]
}

function selectAccount(account?: SiteAccount) {
  if (busy.value) return
  uid.value = account?.uid || ''
  siteType.value = account?.siteType || 'newapi'
  credentialMode.value = account?.credentialMode || 'management'
  baseUrl.value = account?.baseUrl || ''
  userId.value = account?.userId || ''
  authTokenMode.value = account?.authTokenMode || 'bearer'
  accessToken.value = ''
  inspection.value = null
  pending.value = null
  result.value = null
  message.value = ''
  operationError.value = ''
  savedLabel.value = ''
  step.value = 'site'
  restorePlan(account)
}

function cancel() {
  const previouslySaved = savedLabel.value
  selectAccount(previouslySaved ? savedAccount.value : undefined)
  if (previouslySaved) message.value = t('siteOnboarding.cancelAfterSave', { account: previouslySaved })
}

function accountRequest(): SiteAccountUpsertRequest {
  return {
    uid: uid.value || undefined,
    siteType: siteType.value,
    credentialMode: credentialMode.value,
    baseUrl: baseUrl.value.trim(),
    userId: credentialMode.value === 'management' && siteType.value === 'newapi' ? userId.value.trim() : undefined,
    accessToken: accessToken.value.trim(),
    authTokenMode:
      credentialMode.value === 'management' && siteType.value === 'newapi' ? authTokenMode.value : undefined
  }
}

async function inspect() {
  if (mutating.value) return
  busy.value = true
  operationError.value = ''
  message.value = ''
  try {
    const draft = await api.post<SiteAccountInspection>(`${accountsPath}/inspect`, accountRequest())
    inspection.value = draft
    restorePlan(draft.account)
    step.value = 'groups'
  } catch (error) {
    operationError.value = error instanceof Error ? error.message : String(error)
  } finally {
    busy.value = false
  }
}

function availableKeys(group: string) {
  return remoteKeys.value.filter(key => key.group === group && (key.status === 0 || key.status === 1))
}

function toggleGroup(group: string, event: Event) {
  const checked = (event.target as HTMLInputElement).checked
  excludedGroups.value = checked
    ? excludedGroups.value.filter(item => item !== group)
    : [...excludedGroups.value, group]
}

function editStep(target: 'site' | 'groups' | 'models') {
  pending.value = null
  operationError.value = ''
  step.value = target
}

async function previewProvision() {
  if (mutating.value || invalidMapping.value || !models.value.length || !selectedGroups.value.length) return
  const account = accountRequest()
  const provision: SiteProvisionRequest = {
    agent: agent.value || undefined,
    protocol: protocol.value,
    models: models.value,
    groups: selectedGroups.value,
    maxMultiplier: Number(maxMultiplier.value),
    existingTokenIds: Object.fromEntries(
      selectedGroups.value.flatMap(group => {
        const id = existingTokenIds.value[group]
        return id != null ? [[group, id]] : []
      })
    ),
    allowModelFallback: allowModelFallback.value && models.value.length > 1,
    autoSyncGroups: credentialMode.value === 'management' && autoSyncGroups.value,
    excludeGroups: excludedGroups.value,
    modelMapping: Object.fromEntries(
      mappings.value.filter(row => row.from.trim() && row.to).map(row => [row.from.trim(), row.to])
    ),
    maxAttempts: Number(maxAttempts.value),
    maxWaitSeconds: Number(maxWaitSeconds.value)
  }
  busy.value = true
  operationError.value = ''
  try {
    const preview = await api.post<SiteProvisionPreview>(`${accountsPath}/provision-preview`, { account, provision })
    pending.value = { account, provision, preview }
  } catch (error) {
    operationError.value = error instanceof Error ? error.message : String(error)
  } finally {
    busy.value = false
  }
}

async function confirmProvision() {
  const plan = pending.value
  if (!plan || mutating.value || !plan.preview.groups.some(group => group.channelAction !== 'skip')) return
  busy.value = true
  operationError.value = ''
  try {
    const { account } = await api.post<{ account: SiteAccount }>(accountsPath, plan.account)
    uid.value = account.uid
    savedLabel.value = accountLabel(account)
    accessToken.value = ''
    result.value = await api.post<SiteProvisionResult>(`${accountsPath}/${encodeURIComponent(account.uid)}/provision`, {
      ...plan.provision,
      expectedPreview: plan.preview
    })
    step.value = 'acceptance'
    pending.value = null
    if (!expandedAccounts.value.includes(account.uid)) expandedAccounts.value = [...expandedAccounts.value, account.uid]
  } catch (error) {
    if (savedLabel.value || (error instanceof AdminApiError && error.status === 409)) pending.value = null
    operationError.value =
      error instanceof AdminApiError && error.status === 409 && savedLabel.value
        ? t('siteOnboarding.previewChanged', { error: error.message })
        : error instanceof Error
          ? error.message
          : String(error)
  } finally {
    if (savedLabel.value) await refreshAccounts()
    busy.value = false
  }
}

async function verify(group: string) {
  const available = groups.value.find(item => item.name === group)
  const model =
    models.value.find(
      item => credentialMode.value === 'key' || available?.modelsUnknown || available?.models?.includes(item)
    ) ?? models.value[0]
  if (!model || mutating.value) return
  busy.value = true
  operationError.value = ''
  message.value = ''
  try {
    const response = await api.post<SiteVerifyRequestResponse>(
      `${accountsPath}/${encodeURIComponent(uid.value)}/verify-request`,
      {
        protocol: protocol.value,
        group,
        model
      }
    )
    if (response.success) message.value = t('siteOnboarding.realVerifySuccess', { group, model })
    else
      operationError.value = `${response.error || t('siteOnboarding.realVerifyFailed')} ${t('siteOnboarding.probeFailureNotFatal')}`
    await refreshAccounts()
  } catch (error) {
    operationError.value = error instanceof Error ? error.message : String(error)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="space-y-5 rounded-xl border border-border bg-card/40 p-4 sm:p-5">
    <div class="space-y-3">
      <h3 class="text-base font-semibold">{{ t('siteOnboarding.accounts') }}</h3>
      <p v-if="loadingAccounts && !accounts.length" role="status" class="text-sm text-muted-foreground">
        {{ t('siteOnboarding.loadingAccounts') }}
      </p>
      <div v-else-if="accountsError" class="flex flex-wrap items-center gap-2">
        <p role="alert" class="break-words text-sm text-destructive">{{ accountsError }}</p>
        <Button variant="outline" size="sm" :disabled="loadingAccounts" @click="refreshAccounts">{{
          t('siteOnboarding.reloadAccounts')
        }}</Button>
      </div>
      <p v-else-if="!accounts.length" class="text-sm text-muted-foreground">{{ t('siteOnboarding.noAccounts') }}</p>
      <div
        v-for="site in accountsBySite"
        :key="`${site.siteType}:${site.baseUrl}`"
        class="rounded-lg border border-border"
      >
        <div class="flex flex-wrap items-baseline gap-x-2 border-b border-border px-3 py-2">
          <h4 class="min-w-0 break-all text-sm font-semibold">{{ site.baseUrl }}</h4>
          <span class="text-xs text-muted-foreground">{{ site.siteType === 'newapi' ? 'New API' : 'Sub2API' }}</span>
        </div>
        <ul class="divide-y divide-border">
          <li v-for="account in site.accounts" :key="account.uid" class="px-3 py-2">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <button
                type="button"
                :aria-expanded="expandedAccounts.includes(account.uid)"
                class="flex min-w-0 flex-wrap items-baseline gap-x-2 rounded-sm text-left text-sm focus-visible:outline-2 focus-visible:outline-ring"
                @click="toggleAccount(account.uid)"
              >
                <ChevronDown
                  aria-hidden="true"
                  class="size-4 shrink-0 self-center text-muted-foreground"
                  :class="{ 'rotate-180': expandedAccounts.includes(account.uid) }"
                />
                <span class="break-all font-medium">{{ accountLabel(account) }}</span>
                <span class="text-xs text-muted-foreground"
                  >{{
                    t(
                      account.credentialMode === 'key'
                        ? 'siteOnboarding.inferenceKey'
                        : 'siteOnboarding.managementCredential'
                    )
                  }}
                  ·
                  {{
                    t('siteOnboarding.linkedChannelCount', { count: String(account.linkedChannels?.length ?? 0) })
                  }}</span
                >
                <span v-if="account.lastSyncError" class="text-xs text-destructive">{{
                  t('siteOnboarding.syncIssue')
                }}</span>
              </button>
              <Button
                v-if="step === 'site' && !savedLabel"
                variant="ghost"
                size="sm"
                :disabled="busy"
                @click="selectAccount(account)"
                >{{ t('siteOnboarding.continueAccount') }}</Button
              >
            </div>
            <SiteAccountDetails
              v-if="expandedAccounts.includes(account.uid)"
              class="mt-3"
              :account="account"
              :syncing="syncingAccount === account.uid"
              :disabled="busy || !!syncingAccount"
              :sync-result="syncResults[account.uid]"
              @sync="syncAccount"
            />
          </li>
        </ul>
      </div>
    </div>

    <div class="space-y-4 border-t border-border pt-4">
      <h3 class="text-base font-semibold">{{ t('siteOnboarding.title') }}</h3>
      <ol class="grid grid-cols-2 gap-x-3 gap-y-1 text-xs sm:grid-cols-4">
        <li
          v-for="(item, index) in steps"
          :key="item"
          :aria-current="step === item ? 'step' : undefined"
          :class="step === item ? 'font-semibold text-foreground' : 'text-muted-foreground'"
        >
          {{ t(`siteOnboarding.${stepLabels[index]}`) }}
        </li>
      </ol>
      <p v-if="savedLabel" role="status" class="text-sm">
        {{
          t(step === 'acceptance' ? 'siteOnboarding.accountSaved' : 'siteOnboarding.accountSavedBeforeFailure', {
            account: savedLabel
          })
        }}
      </p>
      <p v-if="operationError" role="alert" class="break-words text-sm text-destructive">{{ operationError }}</p>
      <p v-if="message" role="status" class="break-words text-sm">{{ message }}</p>

      <form v-if="step === 'site'" @submit.prevent="inspect">
        <fieldset :disabled="busy" class="grid gap-4 sm:grid-cols-2">
          <label v-if="accounts.length" class="grid gap-1 text-sm sm:col-span-2">
            {{ t('siteOnboarding.existingAccount') }}
            <select
              :value="uid"
              class="h-9 w-full min-w-0 rounded border border-input bg-background px-2"
              @change="
                event =>
                  selectAccount(accounts.find(account => account.uid === (event.target as HTMLSelectElement).value))
              "
            >
              <option value="">{{ t('siteOnboarding.newAccount') }}</option>
              <option v-for="account in accounts" :key="account.uid" :value="account.uid">
                {{ account.baseUrl }} · {{ accountLabel(account) }}
              </option>
            </select>
          </label>
          <label class="grid gap-1 text-sm">
            {{ t('siteOnboarding.siteType') }}
            <select
              v-model="siteType"
              :disabled="!!uid"
              class="h-9 w-full rounded border border-input bg-background px-2"
            >
              <option value="newapi">New API</option>
              <option value="sub2api">Sub2API</option>
            </select>
          </label>
          <label class="grid gap-1 text-sm">
            {{ t('siteOnboarding.credentialMode') }}
            <select
              v-model="credentialMode"
              :disabled="!!uid"
              class="h-9 w-full rounded border border-input bg-background px-2"
            >
              <option value="management">{{ t('siteOnboarding.managementCredential') }}</option>
              <option value="key">{{ t('siteOnboarding.inferenceKey') }}</option>
            </select>
          </label>
          <label class="grid gap-1 text-sm sm:col-span-2">
            {{ t('siteOnboarding.baseUrl') }}
            <Input v-model="baseUrl" :readonly="!!uid" placeholder="https://relay.example.com" required />
          </label>
          <label class="grid gap-1 text-sm sm:col-span-2">
            {{ t(credentialMode === 'key' ? 'siteOnboarding.inferenceKey' : 'siteOnboarding.accessToken') }}
            <Input
              v-model="accessToken"
              type="password"
              autocomplete="off"
              :required="!uid"
              :placeholder="uid ? t('siteOnboarding.keepCredential') : ''"
            />
            <span class="text-xs text-muted-foreground">{{
              t(
                credentialMode === 'key'
                  ? 'siteOnboarding.inferenceKeyLimit'
                  : 'siteOnboarding.managementCredentialHint'
              )
            }}</span>
          </label>
          <template v-if="credentialMode === 'management' && siteType === 'newapi'">
            <label class="grid gap-1 self-start text-sm"
              >{{ t('siteOnboarding.userId') }}<Input v-model="userId"
            /></label>
            <label class="grid gap-1 self-start text-sm">
              {{ t('siteOnboarding.authMode') }}
              <select v-model="authTokenMode" class="h-9 w-full rounded border border-input bg-background px-2">
                <option value="bearer">Bearer</option>
                <option value="raw_auth">Raw (fork)</option>
              </select>
            </label>
          </template>
          <div class="flex flex-wrap gap-2 sm:col-span-2">
            <Button type="submit" :disabled="mutating">{{
              t(busy ? 'siteOnboarding.inspecting' : 'siteOnboarding.verifyAndContinue')
            }}</Button>
            <Button type="button" variant="ghost" :disabled="busy" @click="cancel">{{
              t('siteOnboarding.cancelDraft')
            }}</Button>
          </div>
          <p class="text-xs text-muted-foreground sm:col-span-2">{{ t('siteOnboarding.inspectReadOnly') }}</p>
        </fieldset>
      </form>

      <div
        v-if="inspection && step !== 'site' && step !== 'acceptance'"
        class="space-y-1 text-xs text-muted-foreground"
      >
        <p class="break-all">
          {{ t('siteOnboarding.recognizedBaseUrl', { url: inspection.account.baseUrl }) }} ·
          {{ accountLabel(inspection.account) }}
        </p>
        <p v-if="!inspection.verified" role="status" class="text-amber-700 dark:text-amber-400">
          {{ t('siteOnboarding.verifyFailedContinue') }} {{ inspection.error }}
        </p>
        <p v-if="inspection.groupsError" role="alert" class="text-destructive">
          {{ t('siteOnboarding.groupQueryFailed') }}: {{ inspection.groupsError }}
        </p>
        <p v-if="inspection.keysError" role="alert" class="text-destructive">
          {{ t('siteOnboarding.keyQueryFailed') }}: {{ inspection.keysError }}
        </p>
      </div>

      <form v-if="step === 'groups'" class="space-y-4" @submit.prevent="editStep('models')">
        <div class="grid gap-3 sm:grid-cols-2">
          <label class="grid gap-1 text-sm">
            {{ t('siteOnboarding.protocol') }}
            <select v-model="protocol" class="h-9 w-full rounded border border-input bg-background px-2">
              <option v-for="item in protocols" :key="item" :value="item">{{ item }}</option>
            </select>
          </label>
          <label class="grid gap-1 text-sm">
            {{ t('siteOnboarding.agent') }}
            <select v-model="agent" class="h-9 w-full rounded border border-input bg-background px-2">
              <option value="">{{ t('siteOnboarding.noAgent') }}</option>
              <option v-if="suggestedAgent" :value="suggestedAgent">{{ agentNames[suggestedAgent] }}</option>
            </select>
          </label>
        </div>
        <label class="grid gap-1 text-sm">
          {{ t('siteOnboarding.targetModels') }}
          <Input v-model="modelsText" list="site-models" required />
          <datalist id="site-models"><option v-for="model in modelOptions" :key="model" :value="model" /></datalist>
          <span class="text-xs text-muted-foreground">{{ t('siteOnboarding.modelFirstHint') }}</span>
        </label>
        <div v-if="credentialMode === 'management'" class="space-y-3">
          <label class="grid gap-1 text-sm"
            >{{ t('siteOnboarding.maxMultiplier')
            }}<Input v-model="maxMultiplier" type="number" min="0" step="any" required class="max-w-40"
          /></label>
          <p v-if="!groups.length" class="text-sm text-muted-foreground">{{ t('siteOnboarding.noGroups') }}</p>
          <div
            v-for="group in groups"
            :key="group.name"
            class="flex flex-wrap items-center justify-between gap-2 rounded border border-border p-3 text-sm"
          >
            <label class="flex min-w-0 items-start gap-2 break-words">
              <input
                type="checkbox"
                class="mt-1"
                :checked="selectedGroups.includes(group.name)"
                :disabled="!eligible(group)"
                @change="toggleGroup(group.name, $event)"
              />
              <span
                >{{ formatSiteGroupLabel(group.displayName || group.name, group.ratio) }}
                <span v-if="group.error || group.modelsUnknown" class="block text-xs text-muted-foreground">{{
                  group.error || t('siteOnboarding.modelsUnknown')
                }}</span>
              </span>
            </label>
            <select
              v-model="existingTokenIds[group.name]"
              class="h-8 max-w-full rounded border border-input bg-background px-2"
              :aria-label="`${t('siteOnboarding.existingKey')}: ${group.name}`"
              :disabled="!selectedGroups.includes(group.name)"
            >
              <option :value="undefined">{{ t('siteOnboarding.createKey') }}</option>
              <option
                v-if="
                  existingTokenIds[group.name] &&
                  !availableKeys(group.name).some(key => key.id === existingTokenIds[group.name])
                "
                :value="existingTokenIds[group.name]"
              >
                #{{ existingTokenIds[group.name] }} · {{ t('siteOnboarding.selectedKeyUnavailable') }}
              </option>
              <option v-for="key in availableKeys(group.name)" :key="key.id" :value="key.id">
                {{ key.name }} (#{{ key.id }})
              </option>
            </select>
          </div>
          <label class="flex items-center gap-2 text-sm"
            ><input v-model="autoSyncGroups" type="checkbox" />{{ t('siteOnboarding.autoGroups') }}</label
          >
          <p class="text-xs text-muted-foreground">{{ t('siteOnboarding.autoGroupsHint') }}</p>
        </div>
        <div class="flex flex-wrap gap-2">
          <Button type="submit" :disabled="!models.length || !selectedGroups.length">{{
            t('siteOnboarding.next')
          }}</Button>
          <Button type="button" variant="outline" @click="editStep('site')">{{ t('siteOnboarding.back') }}</Button>
          <Button type="button" variant="ghost" @click="cancel">{{ t('siteOnboarding.cancelDraft') }}</Button>
        </div>
      </form>

      <SiteProvisionReview
        v-if="step === 'models' && pending"
        :busy="busy"
        :preview="pending.preview"
        :syncing="!!syncingAccount"
        @confirm="confirmProvision"
        @back="editStep('models')"
        @cancel="cancel"
      />
      <form v-else-if="step === 'models'" @submit.prevent="previewProvision">
        <fieldset :disabled="busy" class="space-y-4">
          <p class="break-words text-sm">{{ t('siteOnboarding.fallbackOrder', { models: models.join(' → ') }) }}</p>
          <label v-if="agent" class="flex items-center gap-2 text-sm"
            ><input v-model="allowModelFallback" type="checkbox" :disabled="models.length < 2" />{{
              t('siteOnboarding.allowFallback')
            }}</label
          >
          <div v-if="agent" class="grid grid-cols-2 gap-3">
            <label class="text-sm"
              >{{ t('siteOnboarding.maxAttempts')
              }}<Input v-model="maxAttempts" type="number" min="1" max="30" required
            /></label>
            <label class="text-sm"
              >{{ t('siteOnboarding.retryWindow')
              }}<Input v-model="maxWaitSeconds" type="number" min="1" max="300" required
            /></label>
          </div>
          <h5 class="text-sm font-medium">{{ t('siteOnboarding.modelMapping') }}</h5>
          <div v-for="row in mappings" :key="row.id" class="grid items-end gap-2 sm:grid-cols-[1fr_1fr_auto]">
            <label class="grid gap-1 text-xs">{{ t('siteOnboarding.mappingFrom') }}<Input v-model="row.from" /></label>
            <label class="grid gap-1 text-xs"
              >{{ t('siteOnboarding.mappingTo') }}
              <select v-model="row.to" class="h-9 w-full rounded border border-input bg-background px-2">
                <option value="">—</option>
                <option v-for="model in models" :key="model" :value="model">{{ model }}</option>
              </select>
            </label>
            <Button type="button" variant="ghost" @click="mappings = mappings.filter(item => item.id !== row.id)">{{
              t('siteOnboarding.removeMapping')
            }}</Button>
          </div>
          <p v-if="invalidMapping" role="alert" class="text-xs text-destructive">
            {{ t('siteOnboarding.invalidMapping') }}
          </p>
          <Button
            type="button"
            variant="outline"
            size="sm"
            @click="mappings.push({ id: ++mappingId, from: '', to: '' })"
            >{{ t('siteOnboarding.addMapping') }}</Button
          >
          <div class="flex flex-wrap gap-2">
            <Button type="submit" :disabled="mutating || invalidMapping">{{
              t(busy ? 'siteOnboarding.previewing' : 'siteOnboarding.previewProvision')
            }}</Button>
            <Button type="button" variant="outline" @click="editStep('groups')">{{ t('siteOnboarding.back') }}</Button>
            <Button type="button" variant="ghost" @click="cancel">{{ t('siteOnboarding.cancelDraft') }}</Button>
          </div>
        </fieldset>
      </form>

      <div v-if="result && step === 'acceptance'" class="space-y-3">
        <div
          v-for="group in result.groups"
          :key="group.group"
          class="flex flex-wrap items-center justify-between gap-2 rounded border border-border p-3 text-sm"
        >
          <div class="min-w-0 break-words">
            <p class="font-medium">
              {{ group.group }}<template v-if="group.channelName"> · {{ group.channelName }}</template>
            </p>
            <p class="text-xs text-muted-foreground">
              {{
                group.skipped ||
                [
                  group.keyName,
                  t(
                    group.reused
                      ? 'siteOnboarding.reusedKey'
                      : credentialMode === 'key'
                        ? 'siteOnboarding.previewKey.import'
                        : 'siteOnboarding.previewKey.create'
                  )
                ]
                  .filter(Boolean)
                  .join(' · ')
              }}
            </p>
            <p v-if="!group.skipped" class="text-xs text-muted-foreground">
              {{ t('siteOnboarding.evidenceLevel.configured') }}
            </p>
          </div>
          <Button v-if="!group.skipped" variant="outline" :disabled="mutating" @click="verify(group.group)">{{
            t('siteOnboarding.verifyReal')
          }}</Button>
        </div>
        <div v-if="result.groups.some(group => !group.skipped)" class="space-y-1">
          <p class="text-xs text-muted-foreground">{{ t('siteOnboarding.connectionAddress') }}</p>
          <code class="break-all text-sm">{{ connectionUrl }}</code>
        </div>
        <SiteAccountSync
          v-if="savedAccount && savedAccount.credentialMode !== 'key'"
          :account="savedAccount"
          :syncing="syncingAccount === savedAccount.uid"
          :disabled="mutating"
          :result="syncResults[savedAccount.uid]"
          @sync="syncAccount"
        />
        <div class="flex flex-wrap gap-2">
          <Button
            v-if="agent && result.groups.some(group => !group.skipped)"
            :disabled="busy"
            @click="emit('configureAgent', agent)"
            >{{ t('siteOnboarding.applyAgent') }}</Button
          >
          <Button variant="outline" :disabled="busy" @click="selectAccount()">{{ t('siteOnboarding.finish') }}</Button>
        </div>
      </div>
    </div>
  </section>
</template>
