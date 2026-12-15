<template>
  <div class="site-onboarding-wizard">
    <v-alert v-if="verifyError" type="warning" variant="tonal" density="compact" class="mb-3 site-operation-result">
      {{ verifyError }}
    </v-alert>
    <div class="d-sm-none text-subtitle-2 mb-2">{{ step }} / {{ stepTitles.length }} {{ stepTitles[step - 1] }}</div>
    <v-stepper v-model="step" :items="stepItems" alt-labels hide-actions flat class="wizard-stepper">
      <template #[`item.1`]>
        <div class="wizard-step">
          <div class="wizard-form">
            <v-select
              v-if="accountOptions.length"
              v-model="existingAccountUid"
              :items="accountOptions"
              :label="t('siteOnboarding.existingAccount')"
              clearable
              variant="outlined"
              density="compact"
              hide-details
              @update:model-value="selectAccount"
            />
            <div class="wizard-form__row">
              <v-select
                v-model="form.siteType"
                :items="['newapi', 'sub2api']"
                :label="t('siteOnboarding.siteType')"
                variant="outlined"
                density="compact"
                hide-details
              />
              <v-select
                v-model="form.credentialMode"
                :items="credentialModes"
                :label="t('siteOnboarding.credentialMode')"
                variant="outlined"
                density="compact"
                hide-details
              />
            </div>
            <v-text-field
              v-model="form.baseUrl"
              :label="t('siteOnboarding.baseUrl')"
              :hint="recognizedBaseUrl ? t('siteOnboarding.recognizedBaseUrl', { url: recognizedBaseUrl }) : ''"
              persistent-hint
              hide-details="auto"
              placeholder="https://your-newapi-instance.com"
              variant="outlined"
              density="compact"
            />
            <v-text-field
              v-model="form.accessToken"
              :label="t(form.credentialMode === 'key' ? 'siteOnboarding.inferenceKey' : 'siteOnboarding.accessToken')"
              :hint="t(existingAccountUid ? 'siteOnboarding.keepCredential' : credentialHint)"
              persistent-hint
              hide-details="auto"
              variant="outlined"
              density="compact"
              type="password"
            />
            <p v-if="existingAccountUid" class="text-body-2 text-medium-emphasis">{{ t(credentialHint) }}</p>
            <div v-if="form.credentialMode === 'management' && form.siteType === 'newapi'" class="wizard-form__row">
              <v-text-field
                v-model="form.userId"
                :label="t('siteOnboarding.userId')"
                :hint="t('siteOnboarding.userIdHint')"
                persistent-hint
                hide-details="auto"
                variant="outlined"
                density="compact"
              />
              <v-select
                v-model="form.authTokenMode"
                :items="authModes"
                :label="t('siteOnboarding.authMode')"
                variant="outlined"
                density="compact"
                hide-details
              />
            </div>
          </div>
          <div class="wizard-actions">
            <span class="text-body-2 text-medium-emphasis me-auto">{{ t('siteOnboarding.draftHint') }}</span>
            <v-btn variant="text" :disabled="verifying" @click="cancel">{{ t('siteOnboarding.cancelDraft') }}</v-btn>
            <v-btn
              color="primary"
              variant="flat"
              :loading="verifying"
              :disabled="!form.baseUrl || (!form.accessToken && !existingAccountUid)"
              @click="verifyAndContinue"
            >
              {{ t('siteOnboarding.verifyAndContinue') }}
            </v-btn>
          </div>
        </div>
      </template>

      <template #[`item.2`]>
        <div class="wizard-step">
          <div class="wizard-form">
            <div class="wizard-form__row">
              <v-select
                v-model="agent"
                :items="agents"
                :label="t('siteOnboarding.agent')"
                variant="outlined"
                density="compact"
                hide-details
                @update:model-value="selectAgent"
              />
              <v-select
                v-model="protocol"
                :items="protocols"
                :label="t('siteOnboarding.protocol')"
                variant="outlined"
                density="compact"
                hide-details
                :disabled="agent === 'claude' || agent === 'codex'"
              />
            </div>
            <div class="wizard-form__row wizard-form__row--models">
              <v-combobox
                :model-value="selectedModels"
                :items="availableModels"
                :label="t('siteOnboarding.targetModels')"
                :hint="t('siteOnboarding.modelFirstHint')"
                persistent-hint
                multiple
                chips
                closable-chips
                variant="outlined"
                density="compact"
                @update:model-value="updateSelectedModels"
              />
              <v-text-field
                v-if="form.credentialMode !== 'key'"
                v-model.number="maxMultiplier"
                :label="t('siteOnboarding.maxMultiplier')"
                type="number"
                min="0"
                step="0.1"
                variant="outlined"
                density="compact"
                hide-details
              />
            </div>
          </div>
          <v-table v-if="form.credentialMode !== 'key' && groupsPreview.length" density="compact" class="wizard-table">
            <thead>
              <tr>
                <th class="wizard-table__check"></th>
                <th>{{ t('siteOnboarding.group') }}</th>
                <th>{{ t('siteOnboarding.ratio') }}</th>
                <th>{{ t('siteOnboarding.modelCount') }}</th>
                <th>{{ t('siteOnboarding.existingKey') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr
                v-for="group in groupsPreview"
                :key="group.name"
                :class="{ 'wizard-table__row--muted': !groupEligible(group) }"
              >
                <td class="wizard-table__check">
                  <v-checkbox-btn
                    v-model="selectedGroups"
                    :value="group.name"
                    :aria-label="group.displayName || group.name"
                    :disabled="!groupEligible(group)"
                    density="compact"
                  />
                </td>
                <td class="py-2">
                  <div>{{ group.displayName || group.name }}</div>
                  <div v-if="groupIneligibleReason(group)" class="text-caption text-medium-emphasis">
                    {{ groupIneligibleReason(group) }}
                  </div>
                </td>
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
                    :disabled="!selectedGroups.includes(group.name)"
                    variant="outlined"
                    density="compact"
                    hide-details
                    style="min-width: 160px"
                    @update:model-value="existingTokenIds[group.name] = $event"
                  />
                  <div v-if="boundChannelName(group.name)" class="text-caption text-medium-emphasis mt-1">
                    {{ t('siteOnboarding.bindExistingChannel', { name: boundChannelName(group.name) }) }}
                  </div>
                </td>
              </tr>
            </tbody>
          </v-table>
          <p v-if="form.credentialMode !== 'key' && !groupsPreview.length" class="text-body-2 text-medium-emphasis">
            {{ t('siteOnboarding.noGroups') }}
          </p>
          <p v-else-if="groupSelectionHint" class="text-body-2 text-medium-emphasis">
            {{ groupSelectionHint }}
          </p>
          <div class="wizard-actions">
            <v-btn variant="text" class="me-auto" @click="cancel">{{ t('siteOnboarding.cancelDraft') }}</v-btn>
            <v-btn variant="text" @click="step = 1">{{ t('siteOnboarding.back') }}</v-btn>
            <v-btn color="primary" variant="flat" :disabled="!canReviewSettings" @click="step = 3">
              {{ t('siteOnboarding.next') }}
            </v-btn>
          </div>
        </div>
      </template>

      <template #[`item.3`]>
        <div v-if="!preview" class="wizard-step">
          <v-combobox
            :model-value="selectedModels"
            :items="reviewModelOptions"
            :label="t('siteOnboarding.targetModels')"
            :hint="
              t(defaultTargetModels.length ? 'siteOnboarding.defaultTargetModels' : 'siteOnboarding.reviewModelHint')
            "
            persistent-hint
            multiple
            chips
            closable-chips
            variant="outlined"
            density="compact"
            class="mb-4"
            @update:model-value="updateSelectedModels"
          />
          <v-alert
            v-if="!targetModels.length || !selectedGroups.length"
            variant="tonal"
            type="warning"
            density="compact"
          >
            {{ t(targetModels.length ? 'siteOnboarding.noMatchingGroups' : 'siteOnboarding.chooseTargetModel') }}
          </v-alert>
          <div class="wizard-form">
            <v-switch
              v-if="agent !== 'custom' && targetModels.length > 1"
              v-model="allowModelFallback"
              :label="t('siteOnboarding.allowFallback')"
              :hint="t('siteOnboarding.reviewFallbackOrder', { models: targetModels.join(' → ') })"
              persistent-hint
              color="primary"
              density="compact"
            />
            <v-switch
              v-model="placeAtBottom"
              :label="t('addChannel.newChannelPlacementLabel')"
              :hint="t(placeAtBottom ? 'siteOnboarding.placementBottomHint' : 'siteOnboarding.placementTopHint')"
              persistent-hint
              color="primary"
              density="compact"
            />
            <v-switch
              v-if="form.credentialMode === 'management'"
              v-model="autoSyncGroups"
              :label="t('siteOnboarding.autoGroups')"
              :hint="t('siteOnboarding.autoGroupsHint')"
              persistent-hint
              color="primary"
              density="compact"
            />
            <div v-if="hasRetryRules" class="wizard-form__row">
              <v-text-field
                v-model.number="maxAttempts"
                type="number"
                min="1"
                max="30"
                :label="t('siteOnboarding.maxAttempts')"
                variant="outlined"
                density="compact"
                hide-details
              />
              <v-text-field
                v-model.number="maxWaitSeconds"
                type="number"
                min="1"
                max="300"
                :label="t('siteOnboarding.retryWindow')"
                variant="outlined"
                density="compact"
                hide-details
              />
            </div>
            <p v-if="invalidRetryBudget" class="text-body-2 text-error" role="alert">
              {{ t('siteOnboarding.invalidRetryBudget') }}
            </p>
            <div>
              <div class="text-subtitle-2 mb-2">{{ t('siteOnboarding.modelMapping') }}</div>
              <p class="text-body-2 text-medium-emphasis mb-2">{{ t('siteOnboarding.mappingHint') }}</p>
              <div v-for="(row, idx) in mappingRows" :key="idx" class="d-flex align-center ga-2 mb-2">
                <v-text-field
                  v-model="row.from"
                  :placeholder="t('siteOnboarding.mappingFrom')"
                  variant="outlined"
                  density="compact"
                  hide-details
                />
                <v-select
                  v-model="row.to"
                  :items="targetModels"
                  :label="t('siteOnboarding.mappingTo')"
                  variant="outlined"
                  density="compact"
                  hide-details
                />
                <v-btn
                  icon="mdi-close"
                  variant="text"
                  size="small"
                  :aria-label="t('siteOnboarding.removeMapping')"
                  @click="mappingRows.splice(idx, 1)"
                />
              </div>
              <v-btn
                size="small"
                variant="text"
                prepend-icon="mdi-plus"
                @click="mappingRows.push({ from: '', to: '' })"
              >
                {{ t('siteOnboarding.addMapping') }}
              </v-btn>
              <div v-if="hasInvalidMapping" class="text-body-2 text-error" role="alert">
                {{ t('siteOnboarding.invalidMapping') }}
              </div>
            </div>
          </div>
          <div class="wizard-actions">
            <v-btn variant="text" class="me-auto" :disabled="previewing" @click="cancel">{{
              t('siteOnboarding.cancelDraft')
            }}</v-btn>
            <v-btn variant="text" :disabled="previewing" @click="step = 2">{{ t('siteOnboarding.back') }}</v-btn>
            <v-btn
              color="primary"
              variant="flat"
              :loading="previewing"
              :disabled="!validProvision"
              @click="loadPreview"
            >
              {{ t('siteOnboarding.reviewChanges') }}
            </v-btn>
          </div>
        </div>
        <div v-else class="wizard-step">
          <SiteProvisionReview :preview="preview" :account="account" />
          <div class="wizard-actions">
            <v-btn variant="text" class="me-auto" :disabled="provisioning" @click="cancel">{{
              t('siteOnboarding.cancelDraft')
            }}</v-btn>
            <v-btn variant="text" :disabled="provisioning" @click="preview = null">{{
              t('siteOnboarding.editDraft')
            }}</v-btn>
            <v-btn
              color="primary"
              variant="flat"
              :loading="provisioning"
              :disabled="preview.groups.every(group => group.channelAction === 'skip')"
              @click="provision"
            >
              {{ t('siteOnboarding.startProvision') }}
            </v-btn>
          </div>
        </div>
      </template>

      <template #[`item.4`]>
        <div class="wizard-step">
          <v-alert v-if="connectedGroups.length" type="info" variant="tonal">
            {{ t('siteOnboarding.connectionReady') }}
            <div class="mt-2">
              <code>{{ connectionUrl }}</code>
            </div>
            <div>{{ t('siteOnboarding.targetModels') }}: {{ connectedModels.join(', ') }}</div>
          </v-alert>
          <v-alert v-else-if="provisionResult" type="warning" variant="tonal">
            {{ t('siteOnboarding.noGroupsConnected') }}
          </v-alert>
          <ul v-if="provisionResult" class="wizard-results">
            <li v-for="group in provisionResult.groups" :key="group.group">
              <div class="font-weight-medium">
                {{ form.credentialMode === 'key' ? t('siteOnboarding.inferenceKey') : group.group }}
              </div>
              <p v-if="group.skipped" class="text-body-2 text-medium-emphasis mt-1">{{ group.skipped }}</p>
              <template v-else>
                <div class="text-body-2 mt-1">{{ group.channelName }}</div>
                <div v-if="form.credentialMode === 'management'" class="text-body-2 text-medium-emphasis">
                  {{ t(group.reused ? 'siteOnboarding.reusedKey' : 'siteOnboarding.provisioned') }} ·
                  {{ group.keyName }}
                </div>
                <div class="d-flex flex-wrap align-center ga-2 mt-2">
                  <v-chip size="small" variant="outlined">{{ evidenceLabel(group.group) }}</v-chip>
                  <v-btn
                    v-if="verificationModel(group.group)"
                    size="small"
                    variant="text"
                    class="verify-model"
                    :loading="verifyingGroup === group.group"
                    :disabled="reconciling || (!!verifyingGroup && verifyingGroup !== group.group)"
                    @click="verifyReal(group.group)"
                    >{{ t('siteOnboarding.verifyThisModel', { model: verificationModel(group.group) || '' }) }}</v-btn
                  >
                </div>
              </template>
            </li>
          </ul>
          <v-alert
            v-if="realVerifyMessage"
            :type="realVerifySuccess ? 'success' : 'warning'"
            variant="tonal"
            density="compact"
          >
            <div class="site-operation-result">{{ realVerifyMessage }}</div>
            <div v-if="!realVerifySuccess && resultIsProbe" class="text-caption mt-1">
              {{ t('siteOnboarding.probeFailureNotFatal') }}
            </div>
          </v-alert>
          <div class="wizard-actions">
            <v-btn
              v-if="provisionResult?.groups.some(group => group.skipped)"
              variant="text"
              :disabled="!!verifyingGroup || reconciling"
              @click="editFailedGroups"
            >
              {{ t('siteOnboarding.editDraft') }}
            </v-btn>
            <v-btn
              v-if="form.credentialMode !== 'key' && connectedGroups.length"
              variant="text"
              class="me-auto"
              :loading="reconciling"
              @click="reconcile"
              >{{ t('siteOnboarding.reconcile') }}</v-btn
            >
            <v-btn color="primary" variant="flat" @click="$emit('provisioned')">{{ t('siteOnboarding.finish') }}</v-btn>
          </div>
        </div>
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
  SiteLocalKeyUse,
  SiteRemoteKey
} from '../services/api-types'
import { parseQuickInput } from '../utils/quickInputParser'
import { sortModelNamesDesc } from '../utils/modelPriority'
import { formatGroupMultiplier } from '../utils/groupMultiplier'
import {
  formatSiteAccountIdentity,
  formatSiteSyncResult,
  siteErrorMessage,
  siteSyncError,
  sortSiteGroups
} from '../utils/siteAccess'
import SiteProvisionReview from './SiteProvisionReview.vue'
import { usePreferencesStore } from '../stores/preferences'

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
// 已走过的步骤标记为完成；VStepper 不会把 color 下发给步骤项，需逐项传入。
const stepItems = computed(() =>
  stepTitles.value.map((title, index) => ({
    title,
    value: index + 1,
    props: { complete: step.value > index + 1, color: 'primary' }
  }))
)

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
// 新建渠道位置沿用添加渠道的偏好，两处切换互相同步。
const preferencesStore = usePreferencesStore()
const placeAtBottom = computed({
  get: () => preferencesStore.siteOnboardingPlacement === 'bottom',
  set: (value: boolean) => preferencesStore.setSiteOnboardingPlacement(value ? 'bottom' : 'top')
})
// 当前协议下本地渠道已在用的远端 Key，按分组取一把，优先取在渠道中启用的。
const inUseKeys = computed(() => {
  const byGroup: Record<string, { id: number; use: SiteLocalKeyUse }> = {}
  for (const key of remoteKeys.value) {
    if (key.status !== 0 && key.status !== 1) continue
    const uses = (key.localUses ?? []).filter(use => use.protocol === protocol.value)
    const use = uses.find(item => item.enabled) ?? uses[0]
    const current = byGroup[key.group]
    if (use && (!current || (use.enabled && !current.use.enabled))) byGroup[key.group] = { id: key.id, use }
  }
  return byGroup
})
// 未显式选择 Key 的分组默认选中本地已在用的 Key；用户选过“自动”（0）的不覆盖。
function applyInUseKeyDefaults() {
  for (const [group, { id }] of Object.entries(inUseKeys.value)) {
    if (existingTokenIds.value[group] === undefined) existingTokenIds.value[group] = id
  }
}
function boundChannelName(group: string) {
  const inUse = inUseKeys.value[group]
  return inUse && existingTokenIds.value[group] === inUse.id ? inUse.use.channelName : ''
}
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
// 未选模型时用户手动勾选的分组；选定模型后改由“可选分组 − 排除组”推导。
const manualGroups = ref<string[]>([])
const eligibleGroups = computed(() => groupsPreview.value.filter(groupEligible).map(group => group.name))
const selectedGroups = computed({
  get: () => {
    if (form.value.credentialMode === 'key') return ['imported']
    if (!selectedModels.value.length) return eligibleGroups.value.filter(name => manualGroups.value.includes(name))
    return eligibleGroups.value.filter(name => !excludedGroups.value.includes(name))
  },
  set: (groups: string[]) => {
    if (!selectedModels.value.length) {
      manualGroups.value = groups
      return
    }
    if (manualGroups.value.length) {
      manualGroups.value = [...manualGroups.value.filter(name => !eligibleGroups.value.includes(name)), ...groups]
    }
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
const activeMappings = computed(() => mappingRows.value.filter(row => row.from.trim() || row.to))
const hasInvalidMapping = computed(() => {
  const sources = activeMappings.value.map(row => row.from.trim())
  return (
    new Set(sources).size !== sources.length ||
    activeMappings.value.some(row => !row.from.trim() || !targetModels.value.includes(row.to))
  )
})
const useFallback = computed(
  () => agent.value !== 'custom' && allowModelFallback.value && targetModels.value.length > 1
)
const hasRetryRules = computed(
  () =>
    agent.value !== 'custom' &&
    (useFallback.value || activeMappings.value.some(row => row.to && row.from.trim() !== row.to))
)
const invalidRetryBudget = computed(
  () =>
    hasRetryRules.value &&
    (!Number.isInteger(maxAttempts.value) ||
      maxAttempts.value < 1 ||
      maxAttempts.value > 30 ||
      !Number.isInteger(maxWaitSeconds.value) ||
      maxWaitSeconds.value < 1 ||
      maxWaitSeconds.value > 300)
)
const groupSelectionHint = computed(() => {
  if (defaultTargetModels.value.length && !selectedModels.value.length) {
    return t('siteOnboarding.defaultTargetModels')
  }
  if (form.value.credentialMode === 'key') {
    return selectedModels.value.length ? '' : t('siteOnboarding.chooseTargetModel')
  }
  const count = selectedGroups.value.length
  if (!count) return t('siteOnboarding.chooseGroupHint')
  return selectedModels.value.length
    ? t('siteOnboarding.groupsSelected', { count })
    : t('siteOnboarding.chooseTargetModel')
})

const provisioning = ref(false)
const previewing = ref(false)
const preview = ref<SiteProvisionPreview | null>(null)
const validProvision = computed(
  () =>
    targetModels.value.length > 0 &&
    selectedGroups.value.length > 0 &&
    !hasInvalidMapping.value &&
    !invalidRetryBudget.value
)
const provisionResult = ref<SiteProvisionResult | null>(null)
const connectedGroups = computed(() => provisionResult.value?.groups.filter(group => !group.skipped) ?? [])
const connectedModels = computed(() => {
  const groups = connectedGroups.value.map(group => preview.value?.groups.find(item => item.group === group.group))
  return groups.every(group => group?.models)
    ? [...new Set(groups.flatMap(group => group?.models ?? []))]
    : targetModels.value
})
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
  manualGroups.value = []
  mappingRows.value = Object.entries(plan?.modelMapping || {})
    .filter(([from, to]) => from !== to)
    .map(([from, to]) => ({ from, to }))
}
function selectAgent() {
  if (agent.value === 'claude') protocol.value = 'messages'
  if (agent.value === 'codex') protocol.value = 'responses'
  if (agent.value === 'opencode') protocol.value = 'chat'
}
function groupHasModels(group: SiteGroupPreview, models: string[]) {
  return !models.length || group.modelsUnknown || models.some(model => group.models?.includes(model))
}
// 分组不可勾选时给出原因；可勾选时返回空串。判断顺序与 groupEligible 一致。
function groupIneligibleReason(group: SiteGroupPreview) {
  if (group.error) return t('siteOnboarding.groupQueryFailed')
  if (group.ratio == null || !Number.isFinite(group.ratio)) return t('siteOnboarding.groupRatioUnknown')
  if (group.ratio > maxMultiplier.value) return t('siteOnboarding.groupRatioTooHigh')
  if (!groupHasModels(group, selectedModels.value)) return t('siteOnboarding.groupLacksModels')
  return ''
}
// 倍率合规即可勾选；选定模型后还须包含至少一个目标模型。
function groupEligible(group: SiteGroupPreview) {
  return (
    !group.error &&
    group.ratio != null &&
    Number.isFinite(group.ratio) &&
    group.ratio <= maxMultiplier.value &&
    groupHasModels(group, selectedModels.value)
  )
}
// 首次选定模型时：已手动勾选分组则只保留这些分组，否则自动勾选全部匹配分组；
// 清空模型时把当前勾选转回手动勾选，避免来回切换丢失选择。
function updateSelectedModels(models: string[]) {
  const previous = selectedModels.value
  if (!previous.length && models.length && manualGroups.value.length) {
    excludedGroups.value = groupsPreview.value.map(g => g.name).filter(name => !manualGroups.value.includes(name))
  } else if (previous.length && !models.length) {
    manualGroups.value = selectedGroups.value
  }
  selectedModels.value = models
}
function keyOptions(group: string) {
  return [
    { title: t('siteOnboarding.chooseKeyAutomatically'), value: 0 },
    ...remoteKeys.value
      .filter(key => key.group === group && (key.status === 0 || key.status === 1))
      .map(key => ({
        title: key.localUses?.some(use => use.protocol === protocol.value)
          ? `${key.name} · ${t('siteOnboarding.keyInUse')}`
          : key.name,
        value: key.id
      }))
  ]
}
watch(
  protocol,
  () => {
    restorePlan(account.value ?? undefined)
    applyInUseKeyDefaults()
  },
  { flush: 'sync' }
)

// 先勾选分组时，模型列表只列出已勾选分组的模型。
function modelsForGroups(picked?: string[]) {
  const models = new Set<string>()
  for (const group of groupsPreview.value) {
    if (picked && !picked.includes(group.name)) continue
    for (const model of group.models ?? []) models.add(model)
  }
  return sortModelNamesDesc([...models])
}
const availableModels = computed(() =>
  modelsForGroups(!selectedModels.value.length && manualGroups.value.length ? selectedGroups.value : undefined)
)
const reviewModelOptions = computed(() =>
  modelsForGroups(
    manualGroups.value.length ? manualGroups.value : selectedGroups.value.length ? selectedGroups.value : undefined
  )
)
const defaultTargetModels = computed(() => {
  const groups = groupsPreview.value.filter(group => selectedGroups.value.includes(group.name))
  return groups.every(group => !group.error && !group.modelsUnknown && group.models?.length)
    ? modelsForGroups(selectedGroups.value)
    : []
})
const targetModels = computed(() => (selectedModels.value.length ? selectedModels.value : defaultTargetModels.value))
const canReviewSettings = computed(() => selectedGroups.value.length > 0 && targetModels.value.length > 0)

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
    if (request.credentialMode === 'management' && inspected.groupsError && !inspected.groups.length) {
      verifyError.value = inspected.groupsError
      return
    }
    const previous = draftAccount.value
    const accountBefore = account.value
    draftAccount.value = { ...request, baseUrl: inspected.account.baseUrl, userId: inspected.account.userId }
    account.value = inspected.account
    if (JSON.stringify(previous) !== JSON.stringify(draftAccount.value)) {
      credentialsSaved.value = false
      if (!accountBefore || accountBefore.uid !== inspected.account.uid) restorePlan(inspected.account)
    }
    groupsPreview.value = sortSiteGroups(inspected.groups)
    remoteKeys.value = inspected.keys ?? []
    applyInUseKeyDefaults()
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
    allowModelFallback: useFallback.value,
    autoSyncGroups: form.value.credentialMode === 'management' && autoSyncGroups.value,
    excludeGroups:
      form.value.credentialMode === 'management' && !selectedModels.value.length
        ? groupsPreview.value.filter(group => !manualGroups.value.includes(group.name)).map(group => group.name)
        : excludedGroups.value,
    maxAttempts: maxAttempts.value,
    maxWaitSeconds: maxWaitSeconds.value,
    existingTokenIds: existingTokenIds.value,
    bindChannelUids: bindChannelUids(),
    placement: placeAtBottom.value ? 'bottom' : 'top',
    groups: selectedGroups.value,
    maxMultiplier: maxMultiplier.value,
    models: targetModels.value,
    modelMapping: Object.keys(modelMapping).length ? modelMapping : undefined
  }
}

// 所选 Key 正是本地渠道在用的那把时，绑定该渠道而不是新建。
function bindChannelUids() {
  const entries = selectedGroups.value.flatMap(group => {
    const inUse = inUseKeys.value[group]
    return inUse && existingTokenIds.value[group] === inUse.id ? [[group, inUse.use.channelUid] as const] : []
  })
  return entries.length ? Object.fromEntries(entries) : undefined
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

function editFailedGroups() {
  if (verifyingGroup.value || reconciling.value) return
  preview.value = null
  verifyError.value = ''
  realVerifyMessage.value = ''
  step.value = 3
}

function verificationModel(group: string) {
  const confirmed = preview.value?.groups.find(item => item.group === group)?.models
  if (confirmed) return confirmed[0]
  const inspected = groupsPreview.value.find(item => item.name === group)
  return targetModels.value.find(
    item => form.value.credentialMode === 'key' || inspected?.modelsUnknown || inspected?.models?.includes(item)
  )
}

async function verifyReal(group: string) {
  const model = verificationModel(group)
  if (!model || !account.value || verifyingGroup.value || reconciling.value) return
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

/* 外层卡片已提供边界：步骤条只保留一条分隔线，不再叠加阴影。 */
.wizard-stepper {
  background: transparent;
}
.wizard-stepper :deep(.v-stepper-header) {
  box-shadow: none;
  border-bottom: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.wizard-stepper :deep(.v-stepper-window) {
  margin: 0;
}
/* 未到达的步骤默认继承浅色主题色，数字几乎不可见，这里显式给出中性色。 */
.wizard-stepper
  :deep(.v-stepper-item:not(.v-stepper-item--selected):not(.v-stepper-item--complete) .v-stepper-item__avatar) {
  background: rgba(var(--v-theme-on-surface), 0.08);
  color: rgba(var(--v-theme-on-surface), 0.6);
}

/* 宽屏下限制行长并居中，避免内容贴左、右侧大片留白。 */
.site-onboarding-wizard {
  max-width: 960px;
  margin-inline: auto;
}
.wizard-step {
  display: flex;
  flex-direction: column;
  gap: 20px;
  padding: 24px 0 4px;
}
/* 模型名区分大小写，不能沿用主题的 chip 大写变换。 */
.wizard-step :deep(.v-chip) {
  text-transform: none;
}
/* 多行提示默认行高等于字号，会裁掉下划线等下伸笔画。 */
.wizard-step :deep(.v-messages__message) {
  line-height: 1.5;
}
.wizard-form {
  display: grid;
  gap: 20px;
}
.wizard-form p {
  margin: 0;
}
.wizard-form__row {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
  gap: 16px;
  align-items: start;
}
.wizard-form__row--models {
  grid-template-columns: minmax(0, 1fr) 180px;
}

.wizard-table {
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 8px;
}
.wizard-table__check {
  width: 48px;
}
.wizard-table__row--muted td:not(:last-child) {
  color: rgba(var(--v-theme-on-surface), 0.5);
}

.wizard-results {
  list-style: none;
  padding: 0;
  overflow-wrap: anywhere;
}
.wizard-results > li {
  padding: 12px 0;
}
.wizard-results > li + li {
  border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.verify-model {
  text-transform: none;
}

.wizard-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
  padding-top: 16px;
  border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}

@media (max-width: 599px) {
  .wizard-form__row--models {
    grid-template-columns: minmax(0, 1fr);
  }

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
