<template>
  <v-dialog :model-value="show" max-width="1200" persistent scrollable @update:model-value="!$event && handleCancel()">
    <v-card rounded="lg" class="add-channel-dialog channel-editor-dialog">
      <!-- 头部 -->
      <AddChannelHeader
        :is-editing="isEditing"
        :channel-type="props.channelType"
        :no-vision="form.noVision"
        :header-classes="headerClasses"
        :avatar-color="avatarColor"
        :header-icon-style="headerIconStyle"
        :subtitle-classes="subtitleClasses"
        :edit-title="t('addChannel.editTitle')"
        :create-title="t('addChannel.createTitle')"
        :edit-subtitle="t('addChannel.editSubtitle')"
        :create-subtitle="t('addChannel.quickSubtitle')"
        :vision-tooltip="form.noVision ? t('channelCard.noVision') : t('channelCard.hasVision')"
        @toggle-no-vision="form.noVision = !form.noVision"
      />

      <!-- 主体内容 -->
      <v-card-text class="pa-0 channel-editor-body">
        <!-- 左侧导航 + 右侧面板 -->
        <div class="content-row">
          <!-- 左侧垂直导航 -->
          <AddChannelSidebarNav
            :title="t('addChannel.outline')"
            :sections="sections"
            :active-section="activeSection"
            @navigate="scrollToSection"
          />

          <!-- 右侧内容面板 -->
          <v-form ref="formRef" class="content-area" @submit.prevent="handleSubmit">
            <!-- 基本信息 -->
            <section :ref="(el: any) => setSectionRef('basic', el)" data-section-id="basic" class="pa-6 scroll-mt-4">
              <BasicInfoSection
                :form="form"
                :base-urls-text="baseUrlsText"
                :expected-request-urls="expectedRequestUrls"
                :base-url-has-error="baseUrlHasError"
                :service-type-options="serviceTypeOptions"
                :errors="errors"
                :rules="rules"
                @update:form="updateForm"
                @update:base-urls-text="baseUrlsText = $event"
                @menu-update="onMenuUpdate"
              >
                <template #group>
                  <GroupMultiplierField
                    :group-multiplier="form.groupMultiplier"
                    :recharge-rate="form.rechargeRate"
                    :managed-multiplier="managedMultiplier"
                    :site-group="props.channel?.siteGroup"
                    :channel-uid="props.channel?.channelUid"
                    :account="primarySiteAccount"
                    :account-loading="siteAccountsLoading"
                    :account-load-error="siteAccountsError"
                    :syncing="syncingSite"
                    :sync-result="siteSyncResult"
                    :can-copy-group="canBindSite && !!props.bindingChannel?.apiKeys?.length"
                    @update:group-multiplier="form.groupMultiplier = $event"
                    @update:recharge-rate="form.rechargeRate = $event"
                    @copy-group="openSiteBinding('copy', props.bindingChannel!.apiKeys[0])"
                    @sync="syncSiteAccount"
                  />
                </template>
              </BasicInfoSection>
            </section>

            <!-- 身份认证 -->
            <section :ref="(el: any) => setSectionRef('auth', el)" data-section-id="auth" class="pa-6 scroll-mt-4">
              <ApiKeyManagementSection
                :api-keys="form.apiKeys"
                :disabled-keys="visibleDisabledKeys"
                :disabled-key-models="disabledKeyModels"
                :key-models-status="keyModelsStatus"
                :is-editing="isEditing"
                :restoring-key="restoringKey"
                :restoring-key-model="restoringKeyModel"
                :suspending-key="suspendingKey"
                :removing-key="removingKey"
                :service-type="form.serviceType"
                :channel-id="props.channel?.index"
                :proxy-url="form.proxyUrl"
                :api-key-configs="form.apiKeyConfigs"
                :site-binding-available="canBindSite"
                :site-bindable-keys="props.bindingChannel?.apiKeys"
                :site-accounts="siteAccounts"
                :site-accounts-loading="siteAccountsLoading"
                :site-accounts-error="siteAccountsError"
                :site-account-uid="props.channel?.siteAccountUid"
                :site-group="props.channel?.siteGroup"
                @update:api-keys="form.apiKeys = $event"
                @update:proxy-url="form.proxyUrl = $event"
                @bind-account="openSiteBinding('bind', $event)"
                @view-account="viewAccountUid = $event"
                @restore-key="restoreDisabledKey"
                @restore-key-model="restoreDisabledKeyModel"
                @suspend-key="suspendKey"
                @resume-key="resumeKey"
                @remove-key="removeDisabledKey"
              />
              <LegacyGroupModelRestrictions
                :records="visibleDisabledGroupModels"
                :changing-group-model="changingGroupModel"
                @restore="restoreDisabledGroupModel"
              />
              <SiteAccountBindingSection
                v-if="canBindSite && props.bindingChannel"
                :show="!!bindingKey"
                :channel="props.bindingChannel"
                :channel-type="props.channelType"
                :api-key="bindingKey"
                :mode="bindingMode"
                @update:show="!$event && (bindingKey = '')"
                @updated="
                  () => {
                    refreshSiteAccounts()
                    emit('updated')
                  }
                "
              />
              <v-dialog
                :model-value="!!viewAccount"
                max-width="720"
                scrollable
                @update:model-value="!$event && (viewAccountUid = '')"
              >
                <v-card v-if="viewAccount">
                  <v-card-title class="text-wrap">{{ viewAccount.baseUrl }}</v-card-title>
                  <v-card-subtitle class="text-wrap">
                    {{ formatSiteAccountIdentity(viewAccount, t) }} ·
                    {{
                      t(
                        viewAccount.credentialMode === 'key'
                          ? 'siteOnboarding.inferenceKey'
                          : 'siteOnboarding.managementCredential'
                      )
                    }}
                  </v-card-subtitle>
                  <v-card-text><SiteAccountOverview :account="viewAccount" /></v-card-text>
                  <v-card-actions>
                    <v-spacer />
                    <v-btn @click="viewAccountUid = ''">{{ t('app.actions.close') }}</v-btn>
                  </v-card-actions>
                </v-card>
              </v-dialog>
            </section>

            <!-- 模型重定向（模型映射 + Vision 回退 + 模型过滤） -->
            <section
              :ref="(el: any) => setSectionRef('redirect', el)"
              data-section-id="redirect"
              class="pa-6 scroll-mt-4"
            >
              <v-alert
                v-if="supportsChannelDiscovery"
                class="mb-6"
                variant="tonal"
                color="info"
                density="comfortable"
                rounded="lg"
              >
                <div class="d-flex align-center justify-space-between ga-3 flex-wrap">
                  <div class="d-flex align-center ga-2">
                    <v-icon color="info">mdi-auto-fix</v-icon>
                    <div>
                      <div class="text-subtitle-2 font-weight-medium">{{ t('channelDiscovery.title') }}</div>
                      <div class="text-caption text-medium-emphasis">{{ t('channelDiscovery.hint') }}</div>
                    </div>
                  </div>
                  <v-btn
                    color="info"
                    variant="tonal"
                    size="small"
                    :loading="discoveringChannelConfig"
                    @click="handleDiscoverChannelConfig"
                  >
                    <v-icon start size="small">mdi-radar</v-icon>
                    {{ t('channelDiscovery.button') }}
                  </v-btn>
                </div>

                <v-alert v-if="channelDiscoveryError" class="mt-3" type="error" variant="tonal" density="compact">
                  {{ channelDiscoveryError }}
                </v-alert>

                <v-alert
                  v-if="discoveringChannelConfig && !channelDiscoveryResult"
                  class="mt-3"
                  type="info"
                  variant="tonal"
                  density="compact"
                >
                  {{ t('channelDiscovery.running') }}
                </v-alert>

                <div v-if="channelDiscoveryResult" class="mt-3 d-flex flex-column ga-3">
                  <div class="d-flex align-center ga-2 flex-wrap">
                    <v-chip size="small" color="primary" variant="tonal">
                      {{
                        t('channelDiscovery.recommendedKind', {
                          kind: channelDiscoveryResult.recommendation.channelKind || '-'
                        })
                      }}
                    </v-chip>
                    <v-chip size="small" color="success" variant="tonal">
                      {{ t('channelDiscovery.modelsFound', { count: channelDiscoveryResult.models.items.length }) }}
                    </v-chip>
                    <v-chip
                      v-for="protocol in channelDiscoverySuccessfulProtocols"
                      :key="protocol.protocol"
                      size="small"
                      color="success"
                      variant="tonal"
                    >
                      {{ protocol.protocol }} {{ protocol.successModels?.length || 0 }}
                    </v-chip>
                  </div>

                  <div v-if="channelDiscoveryModelMappingEntries.length" class="d-flex flex-column ga-1">
                    <div class="text-caption font-weight-medium">{{ t('channelDiscovery.mapping') }}</div>
                    <div class="d-flex align-center ga-1 flex-wrap">
                      <v-chip
                        v-for="[source, target] in channelDiscoveryModelMappingEntries"
                        :key="source"
                        size="small"
                        color="primary"
                        variant="tonal"
                      >
                        {{ source }} → {{ target }}
                      </v-chip>
                    </div>
                  </div>

                  <div v-if="channelDiscoveryReasoningEntries.length" class="d-flex flex-column ga-1">
                    <div class="text-caption font-weight-medium">{{ t('channelDiscovery.reasoning') }}</div>
                    <div class="d-flex align-center ga-1 flex-wrap">
                      <v-chip
                        v-for="[source, effort] in channelDiscoveryReasoningEntries"
                        :key="source"
                        size="small"
                        color="secondary"
                        variant="outlined"
                      >
                        {{ source }}={{ effort }}
                      </v-chip>
                    </div>
                    <div class="text-caption text-medium-emphasis">{{ t('channelDiscovery.reasoningNote') }}</div>
                  </div>

                  <div v-if="channelDiscoveryCompatEntries.length" class="d-flex flex-column ga-1">
                    <div class="text-caption font-weight-medium">{{ t('channelDiscovery.compat') }}</div>
                    <div class="d-flex align-center ga-1 flex-wrap">
                      <v-chip
                        v-for="[key, value] in channelDiscoveryCompatEntries"
                        :key="key"
                        size="small"
                        :color="value ? 'warning' : 'grey'"
                        variant="tonal"
                      >
                        {{ key }}={{ value }}
                      </v-chip>
                    </div>
                  </div>

                  <div v-if="channelDiscoveryResult.models.warnings?.length" class="text-caption text-warning">
                    {{ channelDiscoveryResult.models.warnings.join(' / ') }}
                  </div>

                  <div v-if="channelDiscoveryCapabilityEntries.length" class="d-flex flex-column ga-1">
                    <div class="text-caption font-weight-medium">{{ t('channelDiscovery.capabilities') }}</div>
                    <div class="d-flex align-center ga-1 flex-wrap">
                      <v-tooltip
                        v-for="capability in channelDiscoveryCapabilityEntries"
                        :key="capability.key"
                        :text="capability.detail"
                        location="top"
                        :open-delay="150"
                      >
                        <template #activator="{ props: tooltipProps }">
                          <v-chip v-bind="tooltipProps" size="small" :color="capability.color" variant="tonal">
                            {{ capability.label }}={{ capability.text }}
                          </v-chip>
                        </template>
                      </v-tooltip>
                    </div>
                  </div>

                  <div class="d-flex justify-end">
                    <v-btn
                      color="primary"
                      variant="elevated"
                      size="small"
                      :disabled="!channelDiscoveryResult"
                      @click="applyChannelDiscoveryRecommendation"
                    >
                      <v-icon start size="small">mdi-check</v-icon>
                      {{ t('channelDiscovery.apply') }}
                    </v-btn>
                  </div>
                </div>
              </v-alert>

              <ModelMappingSection
                v-if="form.serviceType"
                :mapping-rows="modelMappingRows"
                :source-model-options="sourceModelOptions"
                :target-model-options="targetModelOptions"
                :fetching-models="fetchingModels"
                :source-mapping-error="sourceMappingError"
                :fetch-models-error="fetchModelsError"
                :model-mapping-hint="modelMappingHint"
                :target-model-placeholder="targetModelPlaceholder"
                :show-model-mapping-presets="showModelMappingPresets"
                :show-messages-open-a-i-channel-presets="showMessagesOpenAIChannelPresets"
                :show-claude-channel-presets="showClaudeChannelPresets"
                :show-codex-responses-channel-presets="showCodexResponsesChannelPresets"
                :supports-reasoning-mapping-options="supportsReasoningMappingOptions"
                :reasoning-effort-options="reasoningEffortOptions"
                @update:mapping-rows="modelMappingRows = $event as any"
                @sync-upstream="syncUpstreamModels"
                @apply-preset="applyPreset"
                @menu-update="onMenuUpdate"
                @target-edit-start="startMappingTargetEdit"
                @target-edit-end="finishMappingTargetEdit"
              >
                <template #vision-fallback>
                  <div v-if="hasNoVisionRows" class="mt-6">
                    <v-row dense>
                      <v-col cols="12" :md="supportsReasoningMappingOptions ? 8 : 12">
                        <v-combobox
                          v-model="form.visionFallbackModel"
                          :label="t('addChannel.visionFallbackLabel')"
                          :placeholder="t('addChannel.visionFallbackPlaceholder')"
                          :hint="t('addChannel.visionFallbackHint')"
                          :items="targetModelOptions"
                          prepend-inner-icon="mdi-eye"
                          persistent-hint
                          clearable
                          variant="outlined"
                          density="comfortable"
                          eager
                          @focus="
                            () => {
                              startMappingTargetEdit()
                              ensureTargetModelsLoaded()
                            }
                          "
                          @blur="finishMappingTargetEdit"
                          @update:menu="onMenuUpdate"
                        />
                      </v-col>
                      <v-col v-if="supportsReasoningMappingOptions" cols="12" md="4">
                        <v-select
                          v-model="form.visionFallbackReasoningEffort"
                          :label="t('addChannel.visionFallbackReasoningLabel')"
                          :items="reasoningEffortOptions"
                          variant="outlined"
                          density="comfortable"
                          clearable
                          persistent-hint
                          :hint="t('addChannel.visionFallbackReasoningHint')"
                          eager
                          @update:menu="onMenuUpdate"
                        />
                      </v-col>
                    </v-row>
                  </div>
                </template>
              </ModelMappingSection>

              <!-- 模型过滤 -->
              <div class="mt-6">
                <SupportedModelsFilter
                  :model-value="form.supportedModels"
                  :error="supportedModelsError"
                  :common-filters="commonSupportedModelFilters"
                  :selected-filters="Array.from(selectedSupportedModelSet)"
                  @update:model-value="handleSupportedModelsChange($event as any)"
                  @append-filter="appendSupportedModelFilter"
                  @menu-update="onMenuUpdate"
                />
              </div>

              <div v-if="props.channelType !== 'images' && props.channelType !== 'vectors'" class="mt-6">
                <ModelCapabilitySection
                  v-model:rows="form.modelCapabilityRows"
                  :target-model-options="targetModelOptions"
                  :mapped-target-models="mappedTargetModels"
                  :fetching-models="fetchingModels"
                  :fetch-models-error="fetchModelsError"
                  :error="modelCapabilitiesError"
                  @sync-upstream="syncUpstreamModels"
                  @menu-update="onMenuUpdate"
                />
              </div>

              <div v-if="props.channelType === 'vectors'" class="mt-6">
                <EmbeddingCompatibilitySection
                  v-model:rows="form.embeddingCapabilityRows"
                  :target-model-options="targetModelOptions"
                  :mapped-target-models="mappedTargetModels"
                  :fetching-models="fetchingModels"
                  :fetch-models-error="fetchModelsError"
                  :error="embeddingCapabilitiesError"
                  @sync-upstream="syncUpstreamModels"
                  @menu-update="onMenuUpdate"
                />
              </div>
            </section>

            <!-- 高级选项 -->
            <section
              :ref="(el: any) => setSectionRef('advanced', el)"
              data-section-id="advanced"
              class="pa-6 scroll-mt-4"
            >
              <AdvancedOptionsSection
                :form="form"
                :channel-type="props.channelType"
                :supports-chat-role-normalization="supportsChatRoleNormalization"
                :supports-open-a-i-advanced-options="supportsOpenAIAdvancedOptions"
                :reasoning-param-style-options="reasoningParamStyleOptions"
                :text-verbosity-options="textVerbosityOptions"
                :diagnosing="diagnosingCompat"
                :diagnose-result="diagnoseResult"
                @update:form="updateForm"
                @menu-update="onMenuUpdate"
                @diagnose="handleDiagnoseCompat"
              />
            </section>

            <!-- 自定义参数（自定义请求头 + 流式超时） -->
            <section :ref="(el: any) => setSectionRef('custom', el)" data-section-id="custom" class="pa-6 scroll-mt-4">
              <CustomHeadersSection :headers="customHeadersArray" @update:headers="updateCustomHeaders" />

              <div class="mt-6">
                <TransportConfigGroup :form="form" @update:field="(field, value) => updateForm({ [field]: value })" />
              </div>

              <div class="mt-6">
                <StreamTimeoutSection
                  :request-timeout-ms="form.requestTimeoutMs"
                  :response-header-timeout-ms="form.responseHeaderTimeoutMs"
                  :selected-strategy="selectedStreamTimeoutStrategy"
                  :first-content-enabled="form.streamFirstContentTimeoutEnabled"
                  :first-content-ms="form.streamFirstContentTimeoutMs"
                  :inactivity-enabled="form.streamInactivityTimeoutEnabled"
                  :inactivity-ms="form.streamInactivityTimeoutMs"
                  :tool-call-idle-enabled="form.streamToolCallIdleTimeoutEnabled"
                  :tool-call-idle-ms="form.streamToolCallIdleTimeoutMs"
                  @update:request-timeout-ms="form.requestTimeoutMs = $event"
                  @update:response-header-timeout-ms="form.responseHeaderTimeoutMs = $event"
                  @apply-strategy="applyStreamTimeoutStrategy"
                  @update:first-content-ms="form.streamFirstContentTimeoutMs = $event"
                  @update:inactivity-ms="form.streamInactivityTimeoutMs = $event"
                  @update:tool-call-idle-ms="form.streamToolCallIdleTimeoutMs = $event"
                />
              </div>

              <div class="mt-6">
                <RateLimitGroup :form="form" @update:field="(field, value) => updateForm({ [field]: value })" />
              </div>
            </section>
          </v-form>
        </div>
      </v-card-text>

      <!-- 底部按钮 -->
      <v-card-actions class="pa-6 pt-2">
        <v-spacer />
        <v-btn variant="outlined" @click="handleCancel">
          {{ t('app.actions.cancel') }}<span class="shortcut-hint ml-2 text-xs opacity-50">Esc</span>
        </v-btn>
        <v-btn
          color="primary"
          variant="elevated"
          :disabled="!isFormValid || submitting"
          :loading="submitting"
          @click="handleSubmit"
        >
          {{ t('app.actions.save')
          }}<span class="shortcut-hint ml-2 text-xs opacity-50">{{ isMac ? '⌘Enter' : 'Ctrl+Enter' }}</span>
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
// 子组件导入
import SiteAccountOverview from './SiteAccountOverview.vue'
import AddChannelHeader from './edit-channel/AddChannelHeader.vue'
import AddChannelSidebarNav from './edit-channel/AddChannelSidebarNav.vue'
import BasicInfoSection from './edit-channel/BasicInfoSection.vue'
import ApiKeyManagementSection from './edit-channel/ApiKeyManagementSection.vue'
import SiteAccountBindingSection from './edit-channel/SiteAccountBindingSection.vue'
import GroupMultiplierField from './edit-channel/GroupMultiplierField.vue'
import LegacyGroupModelRestrictions from './edit-channel/LegacyGroupModelRestrictions.vue'
import ModelMappingSection from './edit-channel/ModelMappingSection.vue'
import ModelCapabilitySection from './edit-channel/ModelCapabilitySection.vue'
import EmbeddingCompatibilitySection from './edit-channel/EmbeddingCompatibilitySection.vue'
import SupportedModelsFilter from './edit-channel/SupportedModelsFilter.vue'
import CustomHeadersSection from './edit-channel/CustomHeadersSection.vue'
import StreamTimeoutSection from './edit-channel/StreamTimeoutSection.vue'
import AdvancedOptionsSection from './edit-channel/AdvancedOptionsSection.vue'
import TransportConfigGroup from './edit-channel/TransportConfigGroup.vue'
import RateLimitGroup from './edit-channel/RateLimitGroup.vue'
import api from '../services/api'
import type { SiteAccount } from '../services/api-types'
import { formatSiteAccountIdentity, formatSiteSyncResult, siteSyncError } from '../utils/siteAccess'
import {
  useEditChannelModal,
  type EditChannelModalEmits,
  type EditChannelModalProps
} from '../composables/useEditChannelModal'

const props = withDefaults(defineProps<EditChannelModalProps>(), {
  channelType: 'messages'
})

const emit = defineEmits<EditChannelModalEmits>()
const bindingKey = ref('')

const {
  formRef,
  activeSection,
  sections,
  baseUrlHasError,
  onMenuUpdate,
  serviceTypeOptions,
  sourceModelOptions,
  modelMappingHint,
  targetModelPlaceholder,
  reasoningEffortOptions,
  reasoningParamStyleOptions,
  textVerbosityOptions,
  supportsOpenAIAdvancedOptions,
  supportsReasoningMappingOptions,
  supportsChatRoleNormalization,
  supportsChannelDiscovery,
  showModelMappingPresets,
  showMessagesOpenAIChannelPresets,
  showClaudeChannelPresets,
  showCodexResponsesChannelPresets,
  form,
  managedMultiplier,
  baseUrlsText,
  modelMappingRows,
  hasNoVisionRows,
  mappedTargetModels,
  sourceMappingError,
  targetModelOptions,
  fetchingModels,
  fetchModelsError,
  keyModelsStatus,
  errors,
  rules,
  isEditing,
  isMac,
  selectedStreamTimeoutStrategy,
  applyStreamTimeoutStrategy,
  commonSupportedModelFilters,
  selectedSupportedModelSet,
  supportedModelsError,
  modelCapabilitiesError,
  embeddingCapabilitiesError,
  startMappingTargetEdit,
  finishMappingTargetEdit,
  headerClasses,
  avatarColor,
  headerIconStyle,
  subtitleClasses,
  isFormValid,
  handleSupportedModelsChange,
  restoringKey,
  submitting,
  disabledKeys,
  visibleDisabledKeys,
  expectedRequestUrls,
  customHeadersArray,
  updateCustomHeaders,
  restoreDisabledKey,
  restoringKeyModel,
  disabledKeyModels,
  restoreDisabledKeyModel,
  suspendingKey,
  suspendKey,
  resumeKey,
  removingKey,
  removeDisabledKey,
  changingGroupModel,
  visibleDisabledGroupModels,
  restoreDisabledGroupModel,
  appendSupportedModelFilter,
  ensureTargetModelsLoaded,
  updateForm,
  syncUpstreamModels,
  discoveringChannelConfig,
  channelDiscoveryResult,
  channelDiscoveryError,
  channelDiscoveryModelMappingEntries,
  channelDiscoveryCompatEntries,
  channelDiscoveryReasoningEntries,
  channelDiscoverySuccessfulProtocols,
  channelDiscoveryCapabilityEntries,
  handleDiscoverChannelConfig,
  applyChannelDiscoveryRecommendation,
  applyPreset,
  handleSubmit,
  handleCancel,
  diagnosingCompat,
  diagnoseResult,
  handleDiagnoseCompat,
  scrollToSection,
  setSectionRef,
  t
} = useEditChannelModal(props, emit)

const bindingMode = ref<'bind' | 'copy'>('bind')
const canBindSite = computed(
  () => isEditing.value && !!props.bindingChannel && !['images', 'vectors'].includes(props.channelType)
)
const openSiteBinding = (mode: 'bind' | 'copy', apiKey: string) => {
  if (!canBindSite.value) return
  bindingMode.value = mode
  bindingKey.value = apiKey
}

const siteAccounts = ref<SiteAccount[]>([])
const siteAccountsLoading = ref(false)
const siteAccountsError = ref(false)
const primarySiteAccount = computed(() =>
  siteAccounts.value.find(account => account.uid === props.channel?.siteAccountUid)
)
const viewAccountUid = ref('')
const viewAccount = computed(() => siteAccounts.value.find(account => account.uid === viewAccountUid.value))
const syncingSite = ref(false)
const siteSyncResult = ref<{ text: string; type: 'success' | 'warning' | 'error' } | null>(null)
const associatedAccounts = computed(() => {
  const channel = props.bindingChannel
  return [
    ...new Set(
      [
        channel?.siteAccountUid,
        ...(channel?.apiKeyConfigs ?? []).map(key => key.sourceAccountUid),
        ...(channel?.disabledApiKeys ?? []).map(key => key.config?.sourceAccountUid)
      ].filter(Boolean)
    )
  ]
    .sort()
    .join(',')
})

let siteAccountLoad = 0
async function refreshSiteAccounts() {
  const load = ++siteAccountLoad
  siteAccountsError.value = false
  siteAccountsLoading.value = props.show && !!associatedAccounts.value
  if (!siteAccountsLoading.value) {
    siteAccounts.value = []
    return
  }
  try {
    const { accounts } = await api.listSiteAccounts()
    if (load === siteAccountLoad) siteAccounts.value = accounts
  } catch {
    if (load === siteAccountLoad) siteAccountsError.value = true
  } finally {
    if (load === siteAccountLoad) siteAccountsLoading.value = false
  }
}

watch(
  [() => props.show, () => props.channel, associatedAccounts],
  () => {
    if (!props.show) viewAccountUid.value = ''
    void refreshSiteAccounts()
  },
  { immediate: true }
)

watch([() => props.show, () => props.channel?.channelUid, () => props.channel?.siteAccountUid], () => {
  siteSyncResult.value = null
})

async function syncSiteAccount() {
  const account = primarySiteAccount.value
  const channel = props.channel
  if (!account || syncingSite.value) return
  const stillEditing = () => props.show && props.channel === channel && props.channel?.siteAccountUid === account.uid
  syncingSite.value = true
  siteSyncResult.value = null
  try {
    const { actions } = await api.reconcileSiteAccount(account.uid)
    if (stillEditing()) {
      const change = actions.find(
        action => action.action === 'multiplier_updated' && action.channelUid === channel?.channelUid
      )
      if (change?.groupMultiplier != null) form.groupMultiplier = change.groupMultiplier
      const incomplete = actions.some(action => action.action === 'error' || action.action === 'pricing_unavailable')
      siteSyncResult.value = { type: incomplete ? 'warning' : 'success', text: formatSiteSyncResult(actions, t) }
    }
  } catch (error) {
    if (stillEditing()) siteSyncResult.value = { type: 'error', text: siteSyncError(error, t) }
  } finally {
    emit('updated')
    if (stillEditing()) await refreshSiteAccounts()
    syncingSite.value = false
  }
}
</script>

<style scoped src="./edit-channel/edit-channel-modal.css"></style>
