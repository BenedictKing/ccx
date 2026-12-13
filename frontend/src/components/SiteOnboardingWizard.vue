<template>
  <div class="site-onboarding-wizard">
    <v-alert v-if="verifyError" type="warning" variant="tonal" density="compact" class="mb-3 site-operation-result">
      {{ verifyError }}
    </v-alert>
    <div class="d-sm-none text-subtitle-2 mb-2">{{ step }} / {{ stepTitles.length }} {{ stepTitles[step - 1] }}</div>
    <v-stepper v-model="step" :items="stepTitles" alt-labels hide-actions class="mb-4">
      <template #[`item.1`]>
        <v-card variant="flat">
          <v-card-text>
            <v-select
              v-model="existingAccountUid"
              :items="accountOptions"
              :label="t('siteOnboarding.existingAccount')"
              clearable
              variant="outlined"
              density="compact"
              @update:model-value="selectAccount"
            />
            <v-row dense>
              <v-col cols="12" sm="6"
                ><v-select
                  v-model="form.siteType"
                  :items="['newapi', 'sub2api']"
                  :label="t('siteOnboarding.siteType')"
                  variant="outlined"
                  density="compact"
              /></v-col>
              <v-col cols="12" sm="6"
                ><v-select
                  v-model="form.credentialMode"
                  :items="credentialModes"
                  :label="t('siteOnboarding.credentialMode')"
                  variant="outlined"
                  density="compact"
              /></v-col>
            </v-row>
            <v-text-field
              v-model="form.baseUrl"
              :label="t('siteOnboarding.baseUrl')"
              placeholder="https://your-newapi-instance.com"
              variant="outlined"
              density="compact"
              class="mb-1"
            />
            <div v-if="recognizedBaseUrl" class="text-caption text-medium-emphasis mb-3">
              <v-icon size="14" color="success">mdi-arrow-right</v-icon>
              {{ t('siteOnboarding.recognizedBaseUrl', { url: recognizedBaseUrl }) }}
            </div>
            <v-text-field
              v-model="form.accessToken"
              :label="t(form.credentialMode === 'key' ? 'siteOnboarding.inferenceKey' : 'siteOnboarding.accessToken')"
              :hint="t(existingAccountUid ? 'siteOnboarding.keepCredential' : credentialHint)"
              persistent-hint
              variant="outlined"
              density="compact"
              type="password"
              class="mb-2"
            />
            <p v-if="existingAccountUid" class="text-body-2 text-medium-emphasis mt-2">{{ t(credentialHint) }}</p>
            <v-row v-if="form.credentialMode === 'management' && form.siteType === 'newapi'" dense>
              <v-col cols="12" sm="6">
                <v-text-field
                  v-model="form.userId"
                  :label="t('siteOnboarding.userId')"
                  :hint="t('siteOnboarding.userIdHint')"
                  variant="outlined"
                  density="compact"
                />
              </v-col>
              <v-col cols="12" sm="6">
                <v-select
                  v-model="form.authTokenMode"
                  :items="authModes"
                  :label="t('siteOnboarding.authMode')"
                  variant="outlined"
                  density="compact"
                />
              </v-col>
            </v-row>
            <p class="text-body-2 text-medium-emphasis mt-3">{{ t('siteOnboarding.draftHint') }}</p>
            <div class="d-flex flex-wrap ga-2 mt-4">
              <v-btn variant="text" :disabled="verifying" @click="cancel">{{ t('siteOnboarding.cancelDraft') }}</v-btn>
              <v-btn
                color="primary"
                :loading="verifying"
                :disabled="!form.baseUrl || (!form.accessToken && !existingAccountUid)"
                @click="verifyAndContinue"
              >
                {{ t('siteOnboarding.verifyAndContinue') }}
              </v-btn>
            </div>
          </v-card-text>
        </v-card>
      </template>

      <template #[`item.2`]>
        <v-card variant="flat">
          <v-card-text>
            <v-select
              v-model="agent"
              :items="agents"
              :label="t('siteOnboarding.agent')"
              variant="outlined"
              density="compact"
              @update:model-value="selectAgent"
            />
            <v-select
              v-model="protocol"
              :items="protocols"
              :label="t('siteOnboarding.protocol')"
              variant="outlined"
              density="compact"
              class="mb-3"
              :disabled="agent === 'claude' || agent === 'codex'"
            />
            <v-combobox
              v-model="selectedModels"
              :items="availableModels"
              :label="t('siteOnboarding.targetModels')"
              :hint="t('siteOnboarding.modelFirstHint')"
              persistent-hint
              multiple
              chips
              closable-chips
              variant="outlined"
              density="compact"
              class="mb-4"
            />
            <v-text-field
              v-if="form.credentialMode !== 'key'"
              v-model.number="maxMultiplier"
              :label="t('siteOnboarding.maxMultiplier')"
              type="number"
              variant="outlined"
              density="compact"
              class="mb-3"
            />
            <v-table v-if="form.credentialMode !== 'key' && groupsPreview.length" density="compact">
              <thead>
                <tr>
                  <th></th>
                  <th>{{ t('siteOnboarding.group') }}</th>
                  <th>{{ t('siteOnboarding.ratio') }}</th>
                  <th>{{ t('siteOnboarding.modelCount') }}</th>
                  <th>{{ t('siteOnboarding.existingKey') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="group in groupsPreview" :key="group.name">
                  <td>
                    <v-checkbox-btn v-model="selectedGroups" :value="group.name" :disabled="!groupEligible(group)" />
                  </td>
                  <td>{{ group.displayName || group.name }}</td>
                  <td>{{ formatGroupMultiplier(group.ratio) ?? '' }}</td>
                  <td>
                    <span v-if="group.error" class="text-warning">{{ t('siteOnboarding.groupQueryFailed') }}</span>
                    <span v-else-if="group.modelsUnknown">{{ t('siteOnboarding.modelsUnknown') }}</span>
                    <span v-else>{{ group.models?.length ?? 0 }}</span>
                  </td>
                  <td>
                    <v-select
                      :model-value="existingTokenIds[group.name] || 0"
                      :items="keyOptions(group.name)"
                      variant="outlined"
                      density="compact"
                      hide-details
                      style="min-width: 160px"
                      @update:model-value="existingTokenIds[group.name] = $event"
                    />
                  </td>
                </tr>
              </tbody>
            </v-table>
            <p v-if="form.credentialMode !== 'key' && !groupsPreview.length" class="mt-3 text-body-2">
              {{ t('siteOnboarding.noGroups') }}
            </p>
            <div class="d-flex flex-wrap ga-2 mt-4">
              <v-btn variant="text" @click="cancel">{{ t('siteOnboarding.cancelDraft') }}</v-btn>
              <v-btn variant="text" @click="step = 1">{{ t('siteOnboarding.back') }}</v-btn>
              <v-btn
                color="primary"
                :disabled="selectedGroups.length === 0 || selectedModels.length === 0"
                @click="step = 3"
              >
                {{ t('siteOnboarding.next') }}
              </v-btn>
            </div>
          </v-card-text>
        </v-card>
      </template>

      <template #[`item.3`]>
        <v-card variant="flat">
          <v-card-text v-if="!preview">
            <v-alert variant="tonal" type="info" class="mb-3">{{
              t('siteOnboarding.mappingHint', { agent, model: selectedModels[0] || '' })
            }}</v-alert>
            <v-switch
              v-model="allowModelFallback"
              :disabled="selectedModels.length < 2"
              :label="t('siteOnboarding.allowFallback')"
              :hint="t('siteOnboarding.fallbackOrder', { models: selectedModels.join(' → ') })"
              persistent-hint
            />
            <v-switch
              v-if="form.credentialMode === 'management'"
              v-model="autoSyncGroups"
              :label="t('siteOnboarding.autoGroups')"
              :hint="t('siteOnboarding.autoGroupsHint')"
              persistent-hint
            />
            <v-row dense class="my-3"
              ><v-col cols="6"
                ><v-text-field
                  v-model.number="maxAttempts"
                  type="number"
                  min="1"
                  max="30"
                  :label="t('siteOnboarding.maxAttempts')"
                  variant="outlined"
                  density="compact" /></v-col
              ><v-col cols="6"
                ><v-text-field
                  v-model.number="maxWaitSeconds"
                  type="number"
                  min="1"
                  max="300"
                  :label="t('siteOnboarding.retryWindow')"
                  variant="outlined"
                  density="compact" /></v-col
            ></v-row>
            <div class="text-subtitle-2 mb-2">{{ t('siteOnboarding.modelMapping') }}</div>
            <div v-for="(row, idx) in mappingRows" :key="idx" class="d-flex ga-2 mb-2">
              <v-text-field
                v-model="row.from"
                :placeholder="t('siteOnboarding.mappingFrom')"
                variant="outlined"
                density="compact"
              />
              <v-text-field
                v-model="row.to"
                :placeholder="t('siteOnboarding.mappingTo')"
                variant="outlined"
                density="compact"
              />
              <v-btn icon="mdi-close" variant="text" size="small" @click="mappingRows.splice(idx, 1)" />
            </div>
            <v-btn size="small" variant="text" prepend-icon="mdi-plus" @click="mappingRows.push({ from: '', to: '' })">
              {{ t('siteOnboarding.addMapping') }}
            </v-btn>
            <div class="d-flex flex-wrap ga-2 mt-4">
              <v-btn variant="text" :disabled="previewing" @click="cancel">{{ t('siteOnboarding.cancelDraft') }}</v-btn>
              <v-btn variant="text" :disabled="previewing" @click="step = 2">{{ t('siteOnboarding.back') }}</v-btn>
              <v-btn color="primary" :loading="previewing" :disabled="!validProvision" @click="loadPreview">
                {{ t('siteOnboarding.reviewChanges') }}
              </v-btn>
            </div>
          </v-card-text>
          <v-card-text v-else>
            <SiteProvisionReview :preview="preview" :account="account" />
            <div class="d-flex flex-wrap ga-2 mt-4">
              <v-btn variant="text" :disabled="provisioning" @click="cancel">{{
                t('siteOnboarding.cancelDraft')
              }}</v-btn>
              <v-btn variant="text" :disabled="provisioning" @click="preview = null">{{
                t('siteOnboarding.editDraft')
              }}</v-btn>
              <v-btn
                color="primary"
                :loading="provisioning"
                :disabled="preview.groups.every(group => group.channelAction === 'skip')"
                @click="provision"
              >
                {{ t('siteOnboarding.startProvision') }}
              </v-btn>
            </div>
          </v-card-text>
        </v-card>
      </template>

      <template #[`item.4`]>
        <v-card variant="flat">
          <v-card-text>
            <v-alert
              v-if="provisionResult?.groups.some(group => !group.skipped)"
              type="info"
              variant="tonal"
              class="mb-3"
            >
              {{ t('siteOnboarding.connectionReady') }}
              <div class="mt-2">
                <code>{{ connectionUrl }}</code>
              </div>
              <div>{{ t('siteOnboarding.targetModels') }}: {{ selectedModels.join(', ') }}</div>
            </v-alert>
            <v-table v-if="provisionResult" density="compact">
              <thead>
                <tr>
                  <th>{{ t('siteOnboarding.group') }}</th>
                  <th>{{ t('siteOnboarding.result') }}</th>
                  <th>{{ t('siteOnboarding.evidence') }}</th>
                  <th>{{ t('siteOnboarding.actions') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="group in provisionResult.groups" :key="group.group">
                  <td>{{ group.group }}</td>
                  <td class="py-2">
                    <template v-if="!group.skipped">
                      <div>{{ group.channelName }}</div>
                      <div class="text-caption text-medium-emphasis">
                        {{ t(group.reused ? 'siteOnboarding.reusedKey' : 'siteOnboarding.provisioned') }} ·
                        {{ group.keyName }}
                      </div>
                    </template>
                    <span v-else class="text-warning">{{ group.skipped }}</span>
                  </td>
                  <td>
                    <v-chip v-if="!group.skipped" size="small" variant="outlined">{{
                      evidenceLabel(group.group)
                    }}</v-chip>
                  </td>
                  <td>
                    <template v-if="!group.skipped">
                      <v-btn
                        size="small"
                        variant="text"
                        :loading="verifyingGroup === group.group"
                        @click="verifyReal(group.group)"
                      >
                        {{ t('siteOnboarding.verifyReal') }}
                      </v-btn>
                    </template>
                  </td>
                </tr>
              </tbody>
            </v-table>
            <v-alert
              v-if="realVerifyMessage"
              :type="realVerifySuccess ? 'success' : 'warning'"
              variant="tonal"
              density="compact"
              class="mt-3"
            >
              <div class="site-operation-result">{{ realVerifyMessage }}</div>
              <div v-if="!realVerifySuccess && resultIsProbe" class="text-caption mt-1">
                {{ t('siteOnboarding.probeFailureNotFatal') }}
              </div>
            </v-alert>
            <div class="d-flex flex-wrap ga-2 mt-4">
              <v-btn v-if="form.credentialMode !== 'key'" variant="text" :loading="reconciling" @click="reconcile">{{
                t('siteOnboarding.reconcile')
              }}</v-btn>
              <v-btn color="primary" @click="$emit('provisioned')">{{ t('siteOnboarding.finish') }}</v-btn>
            </div>
          </v-card-text>
        </v-card>
      </template>
    </v-stepper>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch, onMounted } from 'vue'
import { useI18n } from '../i18n'
import api, { ApiError } from '../services/api'
import type {
  SiteAccount,
  SiteAccountUpsertRequest,
  SiteGroupPreview,
  SiteProvisionPreview,
  SiteProvisionRequest,
  SiteProvisionResult,
  SiteRemoteKey
} from '../services/api-types'
import { parseQuickInput } from '../utils/quickInputParser'
import { formatGroupMultiplier } from '../utils/groupMultiplier'
import {
  formatSiteAccountIdentity,
  formatSiteSyncResult,
  siteErrorMessage,
  siteSyncError,
  sortSiteGroups
} from '../utils/siteAccess'
import SiteProvisionReview from './SiteProvisionReview.vue'

const props = defineProps<{ accounts?: SiteAccount[]; initialAccountUid?: string }>()
const emit = defineEmits<{ provisioned: []; changed: []; cancel: [] }>()
const { t } = useI18n()

const step = ref(1)
const stepTitles = computed(() => [
  t('siteOnboarding.stepSite'),
  t('siteOnboarding.stepProtocol'),
  t('siteOnboarding.stepModels'),
  t('siteOnboarding.stepAcceptance')
])

const authModes = [
  { title: 'Bearer', value: 'bearer' },
  { title: 'Raw (fork)', value: 'raw_auth' }
]
const protocols = ['messages', 'chat', 'responses', 'gemini']

const agents = [
  { title: 'Claude Code', value: 'claude' },
  { title: 'Codex', value: 'codex' },
  { title: 'OpenCode', value: 'opencode' },
  { title: 'API', value: 'custom' }
]
const agent = ref('codex')
const credentialModes = computed(() => [
  { title: t('siteOnboarding.managementCredential'), value: 'management' },
  { title: t('siteOnboarding.inferenceKey'), value: 'key' }
])
const loadedAccounts = ref<SiteAccount[]>([])
const existingAccounts = computed(() => props.accounts ?? loadedAccounts.value)
const accountOptions = computed(() =>
  existingAccounts.value.map(item => ({
    title: `${item.baseUrl} · ${formatSiteAccountIdentity(item, t)}`,
    value: item.uid
  }))
)
const existingAccountUid = ref<string | null>(null)
const remoteKeys = ref<SiteRemoteKey[]>([])
const existingTokenIds = ref<Record<string, number>>({})
onMounted(async () => {
  try {
    if (!props.accounts) loadedAccounts.value = (await api.listSiteAccounts()).accounts
    if (props.initialAccountUid) {
      existingAccountUid.value = props.initialAccountUid
      selectAccount(props.initialAccountUid)
    }
  } catch (error) {
    verifyError.value = siteErrorMessage(error)
  }
})

const emptyForm = () => ({
  siteType: 'newapi',
  credentialMode: 'management' as 'management' | 'key',
  baseUrl: '',
  accessToken: '',
  userId: '',
  authTokenMode: 'bearer'
})
const form = ref(emptyForm())
const credentialHint = computed(() =>
  form.value.credentialMode === 'key' ? 'siteOnboarding.inferenceKeyHint' : 'siteOnboarding.accessTokenHint'
)
const account = ref<SiteAccount | null>(null)
const draftAccount = ref<SiteAccountUpsertRequest | null>(null)
const credentialsSaved = ref(false)
const verifying = ref(false)
const verifyError = ref('')

const recognizedBaseUrl = computed(() => parseQuickInput(form.value.baseUrl.trim()).detectedBaseUrl)
const submitBaseUrl = computed(() => recognizedBaseUrl.value || form.value.baseUrl.trim())

const groupsPreview = ref<SiteGroupPreview[]>([])
const protocol = ref('responses')
const excludedGroups = ref<string[]>([])
const eligibleGroups = computed(() => groupsPreview.value.filter(groupEligible).map(group => group.name))
const selectedGroups = computed({
  get: () =>
    form.value.credentialMode === 'key'
      ? ['imported']
      : eligibleGroups.value.filter(name => !excludedGroups.value.includes(name)),
  set: (groups: string[]) => {
    excludedGroups.value = [
      ...excludedGroups.value.filter(name => !eligibleGroups.value.includes(name)),
      ...eligibleGroups.value.filter(name => !groups.includes(name))
    ]
  }
})
const maxMultiplier = ref(1.0)

const selectedModels = ref<string[]>([])
const allowModelFallback = ref(false)
const autoSyncGroups = ref(false)
const maxAttempts = ref(6)
const maxWaitSeconds = ref(90)
const mappingRows = ref<{ from: string; to: string }[]>([])

const provisioning = ref(false)
const previewing = ref(false)
const preview = ref<SiteProvisionPreview | null>(null)
const validProvision = computed(() => selectedModels.value.length > 0 && selectedGroups.value.length > 0)
const provisionResult = ref<SiteProvisionResult | null>(null)
const verifyingGroup = ref('')
const realVerifyMessage = ref('')
const realVerifySuccess = ref(false)
const resultIsProbe = ref(false)
const reconciling = ref(false)
const connectionUrl = computed(
  () =>
    `${window.location.origin}${protocol.value === 'gemini' ? '/v1beta' : protocol.value === 'messages' ? '' : '/v1'}`
)

function selectAccount(uid: string | null) {
  const selected = existingAccounts.value.find(item => item.uid === uid)
  if (!selected) {
    form.value = emptyForm()
    restorePlan()
    return
  }
  form.value = {
    siteType: selected.siteType,
    credentialMode: selected.credentialMode || 'management',
    baseUrl: selected.baseUrl,
    accessToken: '',
    userId: selected.userId || '',
    authTokenMode: selected.authTokenMode || 'bearer'
  }
  restorePlan(selected)
}
function restorePlan(selected?: SiteAccount) {
  const plan = selected?.plans?.find(item => item.protocol === protocol.value)
  selectedModels.value = [...(plan?.models || [])]
  maxMultiplier.value = plan?.maxMultiplier ?? 1
  allowModelFallback.value = plan?.allowModelFallback ?? false
  autoSyncGroups.value = plan?.autoSyncGroups ?? false
  maxAttempts.value = plan?.maxAttempts || 6
  maxWaitSeconds.value = plan?.maxWaitSeconds || 90
  existingTokenIds.value = { ...(plan?.existingTokenIds || {}) }
  excludedGroups.value = [...(plan?.excludeGroups ?? [])]
  mappingRows.value = Object.entries(plan?.modelMapping || {})
    .filter(([from, to]) => from !== to && !(['claude', 'sol'].includes(from) && to === plan?.models?.[0]))
    .map(([from, to]) => ({ from, to }))
}
function selectAgent() {
  if (agent.value === 'claude') protocol.value = 'messages'
  if (agent.value === 'codex') protocol.value = 'responses'
  if (agent.value === 'opencode') protocol.value = 'chat'
}
function groupEligible(group: SiteGroupPreview) {
  return (
    !group.error &&
    group.ratio != null &&
    Number.isFinite(group.ratio) &&
    group.ratio <= maxMultiplier.value &&
    selectedModels.value.length > 0 &&
    (group.modelsUnknown || selectedModels.value.some(model => group.models?.includes(model)))
  )
}
function keyOptions(group: string) {
  return [
    { title: t('siteOnboarding.chooseKeyAutomatically'), value: 0 },
    ...remoteKeys.value
      .filter(key => key.group === group && (key.status === 0 || key.status === 1))
      .map(key => ({ title: key.name, value: key.id }))
  ]
}
watch(protocol, () => restorePlan(account.value ?? undefined), { flush: 'sync' })

const availableModels = computed(() => {
  const models = new Set<string>()
  for (const group of groupsPreview.value) {
    for (const model of group.models ?? []) models.add(model)
  }
  return [...models].sort()
})

async function verifyAndContinue() {
  if (verifying.value) return
  verifying.value = true
  verifyError.value = ''
  try {
    const request: SiteAccountUpsertRequest = {
      ...form.value,
      uid: existingAccountUid.value || undefined,
      baseUrl: submitBaseUrl.value,
      userId: form.value.userId || undefined
    }
    const inspected = await api.inspectSiteAccount(request)
    const previous = draftAccount.value
    draftAccount.value = { ...request, baseUrl: inspected.account.baseUrl, userId: inspected.account.userId }
    account.value = inspected.account
    if (JSON.stringify(previous) !== JSON.stringify(draftAccount.value)) {
      credentialsSaved.value = false
      restorePlan(inspected.account)
    }
    groupsPreview.value = sortSiteGroups(inspected.groups)
    remoteKeys.value = inspected.keys ?? []
    verifyError.value = [
      !inspected.verified && (inspected.error || t('siteOnboarding.inspectionNotVerified')),
      inspected.groupsError,
      inspected.keysError
    ]
      .filter(Boolean)
      .join('\n')
    step.value = 2
  } catch (err) {
    verifyError.value = siteErrorMessage(err)
  } finally {
    verifying.value = false
  }
}

function provisionRequest(): SiteProvisionRequest {
  const modelMapping = Object.fromEntries(
    mappingRows.value.filter(row => row.from.trim() && row.to.trim()).map(row => [row.from.trim(), row.to.trim()])
  )
  return {
    protocol: protocol.value,
    agent: agent.value,
    allowModelFallback: allowModelFallback.value,
    autoSyncGroups: form.value.credentialMode === 'management' && autoSyncGroups.value,
    excludeGroups: excludedGroups.value,
    maxAttempts: maxAttempts.value,
    maxWaitSeconds: maxWaitSeconds.value,
    existingTokenIds: existingTokenIds.value,
    groups: selectedGroups.value,
    maxMultiplier: maxMultiplier.value,
    models: selectedModels.value,
    modelMapping: Object.keys(modelMapping).length ? modelMapping : undefined
  }
}

async function loadPreview() {
  if (!draftAccount.value || previewing.value || !validProvision.value) return
  previewing.value = true
  verifyError.value = ''
  try {
    // 预览和确认发送同一份草稿，避免读取期间编辑把其他内容带去提交。
    reviewedRequest = JSON.stringify(provisionRequest())
    const response = await api.previewSiteProvision(draftAccount.value, JSON.parse(reviewedRequest))
    if (reviewedRequest === JSON.stringify(provisionRequest())) preview.value = response
  } catch (error) {
    verifyError.value = siteErrorMessage(error)
  } finally {
    previewing.value = false
  }
}

let reviewedRequest = ''
async function provision() {
  if (!draftAccount.value || !preview.value || provisioning.value) return
  provisioning.value = true
  verifyError.value = ''
  realVerifyMessage.value = ''
  try {
    if (!credentialsSaved.value) {
      const { account: saved } = await api.upsertSiteAccount(draftAccount.value)
      credentialsSaved.value = true
      account.value = saved
      draftAccount.value = { ...draftAccount.value, uid: saved.uid, accessToken: '' }
      existingAccountUid.value = saved.uid
      form.value.accessToken = ''
      emit('changed')
    }
    provisionResult.value = await api.provisionSiteAccount(
      draftAccount.value.uid!,
      JSON.parse(reviewedRequest),
      preview.value
    )
    step.value = 4
    emit('changed')
  } catch (err) {
    const outdated = err instanceof ApiError && err.status === 409
    if (outdated) preview.value = null
    verifyError.value = [
      credentialsSaved.value && t('siteOnboarding.credentialsSaved'),
      outdated ? t('siteOnboarding.previewChanged') : siteErrorMessage(err)
    ]
      .filter(Boolean)
      .join('\n')
    if (credentialsSaved.value) emit('changed')
  } finally {
    provisioning.value = false
  }
}

function cancel() {
  if (provisioning.value) return
  form.value.accessToken = ''
  draftAccount.value = null
  emit('cancel')
}

function evidenceLabel(group: string): string {
  const latest = existingAccounts.value.find(item => item.uid === account.value?.uid) ?? account.value
  const evidence = latest?.evidence?.find(e => e.group === group && e.protocol === protocol.value)
  const labels = {
    configured: 'siteOnboarding.configured',
    info_verified: 'siteOnboarding.infoVerified',
    real_request: 'siteOnboarding.realVerified'
  }
  return t(labels[evidence?.level as keyof typeof labels] || labels.configured)
}

async function verifyReal(group: string) {
  if (!account.value || verifyingGroup.value || reconciling.value) return
  const groupModels = groupsPreview.value.find(item => item.name === group)?.models ?? []
  const model = selectedModels.value.find(
    item =>
      form.value.credentialMode === 'key' ||
      groupsPreview.value.find(g => g.name === group)?.modelsUnknown ||
      groupModels.includes(item)
  )
  if (!model) return
  verifyingGroup.value = group
  resultIsProbe.value = true
  try {
    const result = await api.verifySiteRealRequest(account.value.uid, { protocol: protocol.value, group, model })
    realVerifySuccess.value = result.success
    realVerifyMessage.value = result.success
      ? t('siteOnboarding.realVerifySuccess', { group, model })
      : result.error || t('siteOnboarding.realVerifyFailed')
    if (props.accounts) emit('changed')
    else loadedAccounts.value = (await api.listSiteAccounts()).accounts
  } catch (err) {
    realVerifySuccess.value = false
    realVerifyMessage.value = err instanceof Error ? err.message : String(err)
  } finally {
    verifyingGroup.value = ''
  }
}

async function reconcile() {
  if (!account.value || reconciling.value || verifyingGroup.value) return
  reconciling.value = true
  resultIsProbe.value = false
  try {
    const { actions } = await api.reconcileSiteAccount(account.value.uid)
    realVerifySuccess.value = !actions.some(
      action => action.action === 'error' || action.action === 'pricing_unavailable'
    )
    realVerifyMessage.value = formatSiteSyncResult(actions, t)
  } catch (error) {
    realVerifySuccess.value = false
    realVerifyMessage.value = siteSyncError(error, t)
  } finally {
    reconciling.value = false
    emit('changed')
  }
}
</script>

<style scoped>
.site-operation-result {
  white-space: pre-line;
  overflow-wrap: anywhere;
}

@media (max-width: 599px) {
  .site-onboarding-wizard :deep(.v-stepper-item) {
    flex: 0 0 40px;
    min-width: 0;
    padding: 8px 0;
  }

  .site-onboarding-wizard :deep(.v-stepper-header .v-divider) {
    flex: 1 1 0;
    min-width: 0;
    margin: 0;
  }

  .site-onboarding-wizard :deep(.v-stepper-item__title) {
    display: none;
  }
}
</style>
