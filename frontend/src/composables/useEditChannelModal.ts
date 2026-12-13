import { channelEditPatch, stableStringify } from '../../../shared/channel-edit-patch'
import { ref, reactive, computed, watch, onMounted, onUnmounted, nextTick } from 'vue'
import { useRouter } from 'vue-router'
import { useTheme } from 'vuetify'
import { useDialogStore } from '../stores/dialog'
import type {
  APIKeyConfig,
  Channel,
  ChannelDiscoveryRequest,
  ChannelDiscoveryResponse,
  ChannelDiscoveryTargetClient
} from '../services/api'
import { ApiService } from '../services/api'
import { supportsAdvancedChannelOptions, supportsReasoningMapping } from '../utils/channelAdvancedOptions'
import {
  buildChannelPayload,
  createEmbeddingCapabilityRow,
  createModelCapabilityRow,
  embeddingCapabilitiesToRows,
  embeddingCapabilityRowsToRecord,
  modelCapabilitiesToRows,
  modelCapabilityRowsToRecord,
  normalizeSelectableString,
  resolveBuiltinUpstreamModelCapability,
  type EmbeddingCapabilityRow,
  type ModelCapabilityRow
} from '../utils/channelPayload'
import {
  resolveChannelWatcherAction,
  syncBaseUrlsFormState,
  filterValidSupportedModelPatterns,
  parseSupportedModelInput
} from '../utils/add-channel-modal-state'
import { streamTimeoutPresets } from '../utils/streamTimeoutPresets'
import { useI18n } from '../i18n'
import { useChannelEditorFormDerived } from './useChannelEditorFormDerived'
import { useChannelEditorHeaderState } from './useChannelEditorHeaderState'
import { useDialogMenuWorkaround } from './useDialogMenuWorkaround'
import { useDisabledApiKeys } from './useDisabledApiKeys'
import { useEditChannelPresets } from './useEditChannelPresets'
import { useEditChannelSectionNav } from './useEditChannelSectionNav'
import { useTargetModelFetch } from './useTargetModelFetch'
import { useStreamTimeoutStrategy } from './useStreamTimeoutStrategy'
import { useSupportedModelFilters } from './useSupportedModelFilters'
import { useEditChannelOptions } from '../utils/editChannelOptions'
import { isValidUrl, normalizeModelCapabilities } from '../utils/editChannelHelpers'

export interface EditChannelModalProps {
  show: boolean
  channel?: Channel | null
  bindingChannel?: Channel
  /** 父级的保存在途状态：提交期间按钮保持 loading 并忽略重复触发。 */
  saving?: boolean
  channelType?: 'messages' | 'chat' | 'responses' | 'gemini' | 'images' | 'vectors'
}

export type EditChannelModalEmits = {
  'update:show': [value: boolean]
  save: [
    channel: Omit<Channel, 'index' | 'latency' | 'status'>,
    options?: { sourceChannel: Channel; editPatch?: Partial<Channel> }
  ]
  error: [message: string]
  success: [message: string]
  updated: []
}

type EditChannelModalEmit = <K extends keyof EditChannelModalEmits>(event: K, ...args: EditChannelModalEmits[K]) => void
type ResolvedEditChannelModalProps = Readonly<
  EditChannelModalProps & { channelType: NonNullable<EditChannelModalProps['channelType']> }
>

type ChannelDiscoverySessionStatus = 'running' | 'success' | 'error'

interface ChannelDiscoverySession {
  ownerKey: string
  requestKey: string
  status: ChannelDiscoverySessionStatus
  result: ChannelDiscoveryResponse | null
  error: string
  promise?: Promise<ChannelDiscoveryResponse>
}

const channelDiscoverySessions = new Map<string, ChannelDiscoverySession>()

export function useEditChannelModal(props: ResolvedEditChannelModalProps, emit: EditChannelModalEmit) {
  const { t } = useI18n()
  const apiService = new ApiService()
  const router = useRouter()
  const dialogStore = useDialogStore()

  // 主题
  const theme = useTheme()

  // 表单引用
  const formRef = ref()

  const defaultServiceTypeValueFallback = (): 'openai' | 'gemini' | 'claude' | 'responses' | 'copilot' => {
    if (props.channelType === 'chat') return 'openai'
    if (props.channelType === 'vectors') return 'openai'
    if (props.channelType === 'gemini') return 'gemini'
    if (props.channelType === 'responses') return 'responses'
    return 'claude'
  }

  const defaultNormalizeMetadataUserId = () => false

  // 详细表单预期请求 URL 预览（防止输入时抖动）
  const formBaseUrlPreview = ref('')
  let formBaseUrlPreviewTimer: number | null = null

  const { activeSection, sections, scrollToSection, setSectionRef, attachScrollListener, detachScrollListener } =
    useEditChannelSectionNav(t)

  const { isAnySelectMenuOpen, suppressDialogEscapeUntil, onMenuUpdate } = useDialogMenuWorkaround()

  const supportsOpenAIAdvancedOptions = computed(
    () => props.channelType !== 'vectors' && supportsAdvancedChannelOptions(form.serviceType)
  )
  const supportsReasoningMappingOptions = computed(
    () => props.channelType !== 'vectors' && supportsReasoningMapping(form.serviceType)
  )
  const supportsChatRoleNormalization = computed(() => {
    return props.channelType === 'chat' || (props.channelType === 'responses' && form.serviceType === 'openai')
  })
  const supportsChannelDiscovery = computed(() => {
    return props.channelType !== 'images' && props.channelType !== 'vectors'
  })

  // 模型优先级排序规则（索引越小优先级越高）
  // 表单数据：balanced 预设值作为渠道级默认回退值
  const defaultStreamTimeouts = { ...streamTimeoutPresets.balanced }

  const form = reactive({
    name: '',
    serviceType: '' as 'openai' | 'gemini' | 'claude' | 'responses' | 'copilot' | '',
    authHeader: 'auto' as 'auto' | 'bearer' | 'x-api-key' | '',
    baseUrl: '',
    baseUrls: [] as string[],
    website: '',
    insecureSkipVerify: false,
    lowQuality: false,
    injectDummyThoughtSignature: false,
    stripThoughtSignature: false,
    passbackReasoningContent: false,
    passbackThinkingBlocks: false,
    stripEmptyTextBlocks: false,
    normalizeSystemRoleToTopLevel: false,
    description: '',
    apiKeys: [] as string[],
    apiKeyConfigs: undefined as Channel['apiKeyConfigs'],
    groupMultiplier: null as number | null,
    rechargeRate: null as number | null,
    modelMapping: {} as Record<string, string>,
    modelCapabilitiesText: '',
    modelCapabilityRows: [] as ModelCapabilityRow[],
    embeddingCapabilityRows: [] as EmbeddingCapabilityRow[],
    defaultContextWindowTokens: null as string | number | null,
    defaultMaxOutputTokens: null as string | number | null,
    allowUnknownContext: false,
    reasoningMapping: {} as Record<string, 'none' | 'low' | 'medium' | 'high' | 'xhigh' | 'max'>,
    reasoningParamStyle: 'reasoning' as 'reasoning' | 'reasoning_effort' | 'thinking',
    textVerbosity: '' as 'low' | 'medium' | 'high' | '',
    fastMode: false,
    customHeaders: {} as Record<string, string>,
    proxyUrl: '',
    requestTimeoutMs: null as string | number | null,
    responseHeaderTimeoutMs: null as string | number | null,
    streamFirstContentTimeoutEnabled: false,
    streamFirstContentTimeoutMs: defaultStreamTimeouts.firstContentMs as number,
    streamInactivityTimeoutEnabled: false,
    streamInactivityTimeoutMs: defaultStreamTimeouts.inactivityMs as number,
    streamToolCallIdleTimeoutEnabled: false,
    streamToolCallIdleTimeoutMs: defaultStreamTimeouts.toolCallIdleMs as number,
    rateLimitRpm: null as string | number | null,
    rateLimitWindowMinutes: null as string | number | null,
    rateLimitMaxConcurrent: null as string | number | null,
    rateLimitAutoFromHeaders: true,
    routePrefix: '',
    supportedModels: [] as string[],
    autoBlacklistBalance: true,
    circuitBreakerDisabled: false,
    normalizeMetadataUserId: defaultNormalizeMetadataUserId(),
    stripBillingHeader: false,
    codexNativeToolPassthrough: false,
    codexToolCompat: false,
    responsesReasoningFold: false,
    normalizeNonstandardChatRoles: false,
    stripCodexClientTools: false,
    stripImageGenerationTool: false,
    convertImageUrlToB64Json: false,
    noVision: false,
    noVisionModels: [] as string[],
    visionFallbackModel: '',
    visionFallbackReasoningEffort: '' as 'none' | 'low' | 'medium' | 'high' | 'xhigh' | 'max' | '',
    historicalImageTurnLimit: 0
  })

  const managedMultiplier = computed(() => {
    const channel = props.channel
    if (!channel?.siteAccountUid || !channel.siteGroup) return false
    const canSync = (cfg: APIKeyConfig) =>
      !cfg.siteDetached &&
      !!cfg.sourceRemoteTokenId &&
      (!cfg.sourceAccountUid || cfg.sourceAccountUid === channel.siteAccountUid)
    return (
      !!channel.apiKeyConfigs?.some(cfg => channel.apiKeys.includes(cfg.key) && canSync(cfg)) ||
      !!channel.disabledApiKeys?.some(key => key.config && canSync(key.config))
    )
  })

  watch(
    () =>
      [props.channel, props.channel?.apiKeyConfigs, props.channel?.groupMultiplier, managedMultiplier.value] as const,
    ([channel, saved, multiplier, managed], [previousChannel, previous, previousMultiplier]) => {
      if (!props.show || !channel?.channelUid || channel !== previousChannel) return
      if (managed || form.groupMultiplier === (previousMultiplier ?? null)) {
        form.groupMultiplier = multiplier ?? null
      }
      if (saved === previous) return

      // 只合入绑定接口管理的字段，保留 Key 参数、Key 列表和其余表单草稿。
      const oldConfigs = new Map(previous?.map(config => [config.key, config]))
      const newConfigs = new Map(saved?.map(config => [config.key, config]))
      for (const key of new Set([...oldConfigs.keys(), ...newConfigs.keys()])) {
        const before = oldConfigs.get(key)
        const after = newConfigs.get(key)
        if (!before?.sourceAccountUid && !after?.sourceAccountUid) continue
        const fields = [
          'sourceAccountUid',
          'sourceRemoteTokenId',
          'quotaGroup',
          'remoteStatus',
          'siteDetached'
        ] as const
        if (fields.every(field => before?.[field] === after?.[field])) continue
        const draft = form.apiKeyConfigs?.find(config => config.key === key)
        if (draft) {
          Object.assign(draft, {
            sourceAccountUid: after?.sourceAccountUid,
            sourceRemoteTokenId: after?.sourceRemoteTokenId,
            quotaGroup: after?.quotaGroup,
            remoteStatus: after?.remoteStatus,
            siteDetached: after?.siteDetached
          })
        } else if (after) {
          ;(form.apiKeyConfigs ??= []).push({ ...after })
        }
      }
    }
  )
  const channelTypeRef = computed(() => props.channelType)
  const {
    serviceTypeOptions,
    allSourceModelOptions: sourceModelOptions,
    modelMappingHint,
    targetModelPlaceholder,
    reasoningEffortOptions,
    reasoningParamStyleOptions,
    textVerbosityOptions
  } = useEditChannelOptions(channelTypeRef, form, t)
  // 源模型候选由 ModelMappingSection 按实时映射行过滤，避免新增/删除后使用旧表单状态。

  // 多 BaseURL 文本输入（独立变量，保留用户输入的换行）
  const baseUrlsText = ref('')

  // 监听 baseUrlsText 变化，同步到 form（去重等效 URL）
  watch(baseUrlsText, val => {
    const { baseUrl, baseUrls } = syncBaseUrlsFormState(val, form.serviceType)
    form.baseUrl = baseUrl
    form.baseUrls = baseUrls
  })

  watch(
    () => form.serviceType,
    () => {
      const { baseUrl, baseUrls } = syncBaseUrlsFormState(baseUrlsText.value, form.serviceType)
      form.baseUrl = baseUrl
      form.baseUrls = baseUrls
    }
  )

  // 模型映射行数据结构（改用数组存储，支持直接编辑）
  interface ModelMappingRow {
    id: number
    source: string
    target: string
    reasoning: '' | 'none' | 'low' | 'medium' | 'high' | 'xhigh' | 'max'
    noVision: boolean
  }

  let rowIdCounter = 0
  const modelMappingRows = ref<ModelMappingRow[]>([])
  let capabilityRowIdCounter = 0
  const nextCapabilityRowId = () => ++capabilityRowIdCounter
  let embeddingCapabilityRowIdCounter = 0
  const nextEmbeddingCapabilityRowId = () => ++embeddingCapabilityRowIdCounter

  const incompleteMappedTargetSuffix = /[._:/-]$/
  const isCompleteMappedTargetModel = (model: string) => !!model && !incompleteMappedTargetSuffix.test(model)
  const hasNoVisionRows = computed(() => modelMappingRows.value.some(row => row.noVision && row.target.trim()))
  const mappedTargetModels = computed(() => {
    const seen = new Set<string>()
    const models = [
      ...modelMappingRows.value.map(row => normalizeSelectableString(row.target).trim()),
      normalizeSelectableString(form.visionFallbackModel).trim()
    ]

    return models.filter(model => {
      const key = model.toLowerCase()
      if (!isCompleteMappedTargetModel(model) || seen.has(key)) return false
      seen.add(key)
      return true
    })
  })
  const isMappingTargetEditing = ref(false)
  const hasPendingModelCapabilitySync = ref(false)

  function resetTransientUiState() {
    sourceMappingError.value = ''
    resetRestoredKeys()
    errors.name = ''
    errors.serviceType = ''
    errors.baseUrl = ''
    errors.website = ''
    formBaseUrlPreview.value = ''
  }

  // 源模型名验证错误
  const sourceMappingError = ref('')

  // 表单验证错误
  const errors = reactive({
    name: '',
    serviceType: '',
    baseUrl: '',
    website: ''
  })

  // 验证规则
  const rules = {
    required: (value: string) => !!value || t('addChannel.fieldRequired'),
    url: (value: string) => {
      try {
        new URL(value)
        return true
      } catch {
        return t('addChannel.invalidUrl')
      }
    },
    urlOptional: (value: string) => {
      if (!value) return true
      try {
        new URL(value)
        return true
      } catch {
        return t('addChannel.invalidUrl')
      }
    },
    baseUrls: (value: string) => {
      if (!value) return t('addChannel.fieldRequired')
      const urls = value
        .split('\n')
        .map(s => s.trim())
        .filter(Boolean)
      if (urls.length === 0) return t('addChannel.atLeastOneUrl')
      for (const url of urls) {
        try {
          new URL(url)
        } catch {
          return t('addChannel.invalidUrlValue', { url })
        }
      }
      return true
    },
    requestTimeoutMs: (value: string | number | null) => {
      if (value === null || value === undefined || value === '') return true
      const timeout = Number(value)
      return (
        (Number.isInteger(timeout) && timeout >= 1000 && timeout <= 300000) || t('addChannel.requestTimeoutMsInvalid')
      )
    },
    responseHeaderTimeoutMs: (value: string | number | null) => {
      if (value === null || value === undefined || value === '') return true
      const timeout = Number(value)
      return (
        (Number.isInteger(timeout) && timeout >= 1000 && timeout <= 300000) ||
        t('addChannel.responseHeaderTimeoutMsInvalid')
      )
    }
  }

  // 计算属性
  const dialogMode = ref<'create' | 'edit'>('create')
  const isEditing = computed(() => dialogMode.value === 'edit')
  const isMac = computed(() => typeof navigator !== 'undefined' && /Mac|iPod|iPhone|iPad/.test(navigator.platform))
  const hasDisabledKeysAvailable = computed(() => visibleDisabledKeys.value.length > 0)
  const hasConfigurableKeys = computed(
    () => form.apiKeys.length > 0 || (isEditing.value && hasDisabledKeysAvailable.value)
  )

  const { selectedStreamTimeoutStrategy, applyStreamTimeoutStrategy } = useStreamTimeoutStrategy(form)

  const {
    commonSupportedModelFilters,
    selectedSupportedModelSet,
    supportedModelsError,
    handleSupportedModelsChange,
    appendSupportedModelFilter
  } = useSupportedModelFilters(form, t)

  const modelCapabilitiesError = computed(() => {
    return modelCapabilityRowsToRecord(form.modelCapabilityRows) === null
      ? t('addChannel.modelCapabilitiesRowsInvalid')
      : ''
  })

  const discoveringChannelConfig = ref(false)
  const channelDiscoveryResult = ref<ChannelDiscoveryResponse | null>(null)
  const channelDiscoveryError = ref('')
  const channelDiscoveryModelMappingEntries = computed(() => {
    const mapping = channelDiscoveryResult.value?.recommendation?.modelMapping ?? {}
    return Object.entries(mapping)
  })
  const channelDiscoveryCompatEntries = computed(() => {
    const compat = channelDiscoveryResult.value?.recommendation?.compat ?? {}
    return Object.entries(compat).filter(([, value]) => value !== undefined)
  })
  const channelDiscoveryReasoningEntries = computed(() => {
    const reasoning = channelDiscoveryResult.value?.recommendation?.reasoningMapping ?? {}
    return Object.entries(reasoning)
  })
  const channelDiscoverySuccessfulProtocols = computed(() => {
    return channelDiscoveryResult.value?.protocols.filter(protocol => protocol.success) ?? []
  })
  const channelDiscoveryCapabilityEntries = computed(() => {
    const capabilities = channelDiscoveryResult.value?.capabilities
    if (!capabilities) return []

    const entries: Array<{ key: string; label: string; text: string; color: string; detail: string }> = []
    if (capabilities.toolCalls?.tested) {
      entries.push({
        key: 'toolCalls',
        label: t('channelDiscovery.capabilityToolCalls'),
        text: capabilities.toolCalls.supported
          ? t('channelDiscovery.capabilitySupported')
          : t('channelDiscovery.capabilityUnsupported'),
        color: capabilities.toolCalls.supported ? 'success' : 'warning',
        detail: capabilities.toolCalls.evidence || capabilities.toolCalls.error || ''
      })
    }
    if (capabilities.vision?.tested) {
      entries.push({
        key: 'vision',
        label: t('channelDiscovery.capabilityVision'),
        text: capabilities.vision.supported
          ? t('channelDiscovery.capabilitySupported')
          : t('channelDiscovery.capabilityUnsupported'),
        color: capabilities.vision.supported ? 'success' : 'warning',
        detail: capabilities.vision.evidence || capabilities.vision.error || ''
      })
    }
    if (capabilities.thinkingPassback?.tested) {
      entries.push({
        key: 'thinkingPassback',
        label: t('channelDiscovery.capabilityThinkingPassback'),
        text: capabilities.thinkingPassback.required
          ? t('channelDiscovery.capabilityRequired')
          : t('channelDiscovery.capabilityNotRequired'),
        color: capabilities.thinkingPassback.required ? 'secondary' : 'success',
        detail: capabilities.thinkingPassback.evidence || capabilities.thinkingPassback.error || ''
      })
    }
    return entries
  })

  const discoveryTargetClients = (): ChannelDiscoveryTargetClient[] => {
    if (props.channelType === 'responses') return ['codex']
    if (props.channelType === 'messages') return ['claude-code']
    return []
  }

  const firstDraftApiKey = () => {
    return form.apiKeys.map(key => key.trim()).find(Boolean) || ''
  }

  const draftBaseUrls = () => {
    return baseUrlsText.value
      .split('\n')
      .map(line => line.trim())
      .filter(Boolean)
  }

  const draftModelMapping = () => {
    const mapping: Record<string, string> = {}
    modelMappingRows.value.forEach(row => {
      if (row.source && row.target) {
        mapping[row.source] = row.target
      }
    })
    return mapping
  }

  const draftReasoningMapping = () => {
    const reasoning: Record<string, string> = {}
    modelMappingRows.value.forEach(row => {
      if (row.source && row.target && row.reasoning) {
        reasoning[row.source] = row.reasoning
      }
    })
    return reasoning
  }

  const buildChannelDiscoveryRequest = (): ChannelDiscoveryRequest | null => {
    if (!supportsChannelDiscovery.value) return null
    const baseUrls = draftBaseUrls()
    const apiKey = firstDraftApiKey()
    if (baseUrls.length === 0 || !apiKey || !form.serviceType) return null

    return {
      channelKind: props.channelType as 'messages' | 'chat' | 'responses' | 'gemini',
      serviceType: form.serviceType,
      baseUrls,
      apiKey,
      authHeader: form.authHeader,
      customHeaders: { ...form.customHeaders },
      proxyUrl: form.proxyUrl,
      insecureSkipVerify: form.insecureSkipVerify,
      modelMapping: draftModelMapping(),
      reasoningMapping: draftReasoningMapping(),
      targetClients: discoveryTargetClients()
    }
  }

  const channelDiscoveryOwnerKey = () => `${props.channelType}:${props.channel?.index ?? 'new'}`
  const channelDiscoveryRequestKey = (request: ChannelDiscoveryRequest) => stableStringify(request)

  const isCurrentDiscoverySession = (session: ChannelDiscoverySession) => {
    const request = buildChannelDiscoveryRequest()
    return (
      !!request &&
      session.ownerKey === channelDiscoveryOwnerKey() &&
      session.requestKey === channelDiscoveryRequestKey(request)
    )
  }

  const syncChannelDiscoverySessionToState = (session: ChannelDiscoverySession) => {
    if (!isCurrentDiscoverySession(session)) return
    discoveringChannelConfig.value = session.status === 'running'
    channelDiscoveryResult.value = session.result
    channelDiscoveryError.value = session.error
  }

  const clearChannelDiscoveryState = () => {
    discoveringChannelConfig.value = false
    channelDiscoveryResult.value = null
    channelDiscoveryError.value = ''
  }

  const restoreChannelDiscoverySession = () => {
    const request = buildChannelDiscoveryRequest()
    const session = request ? channelDiscoverySessions.get(channelDiscoveryOwnerKey()) : undefined
    if (!request || !session || session.requestKey !== channelDiscoveryRequestKey(request)) {
      clearChannelDiscoveryState()
      return
    }
    syncChannelDiscoverySessionToState(session)
    if (session.status === 'running' && session.promise) {
      void session.promise
        .then(() => syncChannelDiscoverySessionToState(session))
        .catch(() => syncChannelDiscoverySessionToState(session))
    }
  }

  const handleDiscoverChannelConfig = async () => {
    if (!supportsChannelDiscovery.value) return
    const baseUrls = draftBaseUrls()
    if (baseUrls.length === 0) {
      channelDiscoveryError.value = t('channelDiscovery.missingBaseUrl')
      return
    }
    const apiKey = firstDraftApiKey()
    if (!apiKey) {
      channelDiscoveryError.value = t('channelDiscovery.missingApiKey')
      return
    }
    if (!form.serviceType) {
      channelDiscoveryError.value = t('channelDiscovery.missingServiceType')
      return
    }

    syncModelMappingToForm()
    const request = buildChannelDiscoveryRequest()
    if (!request) return

    const ownerKey = channelDiscoveryOwnerKey()
    const requestKey = channelDiscoveryRequestKey(request)
    const existing = channelDiscoverySessions.get(ownerKey)
    if (existing?.status === 'running' && existing.requestKey === requestKey) {
      syncChannelDiscoverySessionToState(existing)
      return
    }

    const session: ChannelDiscoverySession = {
      ownerKey,
      requestKey,
      status: 'running',
      result: null,
      error: ''
    }
    session.promise = apiService
      .discoverChannelConfig(request)
      .then(result => {
        session.status = 'success'
        session.result = result
        session.error = ''
        return result
      })
      .catch(e => {
        session.status = 'error'
        session.result = null
        session.error = e instanceof Error ? e.message : t('channelDiscovery.failed')
        throw e
      })
      .finally(() => {
        syncChannelDiscoverySessionToState(session)
      })

    channelDiscoverySessions.set(ownerKey, session)
    syncChannelDiscoverySessionToState(session)
    try {
      await session.promise
    } catch {
      // 错误已写入 session，保持弹窗内联展示。
    }
  }

  const applyChannelDiscoveryRecommendation = () => {
    const recommendation = channelDiscoveryResult.value?.recommendation
    if (!recommendation) return

    if (recommendation.serviceType) {
      updateForm({ serviceType: recommendation.serviceType })
    }
    if (recommendation.baseUrls?.length) {
      baseUrlsText.value = recommendation.baseUrls.join('\n')
    }
    if (recommendation.urlRecommendation?.recommended) {
      const current = recommendation.urlRecommendation.current
      const recommended = recommendation.urlRecommendation.recommended
      const nextLines = draftBaseUrls().map(line => (line === current ? recommended : line))
      baseUrlsText.value = Array.from(new Set(nextLines.length ? nextLines : [recommended])).join('\n')
    }

    const mapping = recommendation.modelMapping ?? {}
    const noVisionSet = new Set(recommendation.noVisionModels ?? [])
    modelMappingRows.value = Object.entries(mapping).map(([source, target]) => ({
      id: ++rowIdCounter,
      source,
      target,
      reasoning: (recommendation.reasoningMapping?.[source] || '') as ModelMappingRow['reasoning'],
      noVision: noVisionSet.has(target)
    }))
    form.modelMapping = { ...mapping }
    form.reasoningMapping = { ...(recommendation.reasoningMapping || {}) } as typeof form.reasoningMapping
    form.noVisionModels = [...noVisionSet]
    form.visionFallbackModel = recommendation.visionFallbackModel || ''
    form.visionFallbackReasoningEffort = ''
    // discovery 不再生成 supportedModels 模式；apply 时始终清空，
    // 避免历史错误配置残留（例如把 responses 渠道的源模型过滤留在 messages 渠道里）。
    form.supportedModels = recommendation.supportedModels ? [...recommendation.supportedModels] : []
    syncModelCapabilitiesFromMapping()
    for (const [key, value] of Object.entries(recommendation.compat || {})) {
      if (typeof value === 'boolean' && key in form) {
        ;(form as Record<string, unknown>)[key] = value
      }
    }
    emit('success', t('channelDiscovery.applied'))
  }
  const embeddingCapabilitiesError = computed(() => {
    return props.channelType === 'vectors' && embeddingCapabilityRowsToRecord(form.embeddingCapabilityRows) === null
      ? t('addChannel.embeddingCapabilitiesRowsInvalid')
      : ''
  })

  const syncModelCapabilitiesFromMapping = () => {
    if (props.channelType === 'vectors') return
    const existingModels = new Set(
      form.modelCapabilityRows.map(row => normalizeSelectableString(row.model).trim().toLowerCase()).filter(Boolean)
    )
    const rowsToAdd = mappedTargetModels.value
      .filter(isCompleteMappedTargetModel)
      .filter(model => !existingModels.has(model.toLowerCase()))
      .map(model => {
        const builtin = resolveBuiltinUpstreamModelCapability(model)
        return createModelCapabilityRow(
          nextCapabilityRowId(),
          model,
          builtin?.capability,
          builtin ? 'builtin' : 'custom',
          builtin?.pattern || ''
        )
      })
    if (!rowsToAdd.length) return
    form.modelCapabilityRows = [...form.modelCapabilityRows, ...rowsToAdd]
  }

  const syncEmbeddingCapabilitiesFromMapping = () => {
    if (props.channelType !== 'vectors') return
    const existingModels = new Set(
      form.embeddingCapabilityRows.map(row => normalizeSelectableString(row.model).trim().toLowerCase()).filter(Boolean)
    )
    const rowsToAdd = mappedTargetModels.value
      .filter(isCompleteMappedTargetModel)
      .filter(model => !existingModels.has(model.toLowerCase()))
      .map(model => createEmbeddingCapabilityRow(nextEmbeddingCapabilityRowId(), model))
    if (!rowsToAdd.length) return
    form.embeddingCapabilityRows = [...form.embeddingCapabilityRows, ...rowsToAdd]
  }

  const syncModelCapabilitiesFromMappingWhenIdle = () => {
    if (isMappingTargetEditing.value) {
      hasPendingModelCapabilitySync.value = true
      return
    }
    hasPendingModelCapabilitySync.value = false
    if (props.channelType === 'vectors') {
      syncEmbeddingCapabilitiesFromMapping()
    } else {
      syncModelCapabilitiesFromMapping()
    }
  }

  const startMappingTargetEdit = () => {
    isMappingTargetEditing.value = true
  }

  const finishMappingTargetEdit = () => {
    if (!isMappingTargetEditing.value) return
    isMappingTargetEditing.value = false
    if (!hasPendingModelCapabilitySync.value) return
    hasPendingModelCapabilitySync.value = false
    nextTick(() => {
      if (props.channelType === 'vectors') {
        syncEmbeddingCapabilitiesFromMapping()
      } else {
        syncModelCapabilitiesFromMapping()
      }
    })
  }

  const { headerClasses, avatarColor, headerIconStyle, subtitleClasses } = useChannelEditorHeaderState(theme)

  const isFormValid = computed(() => {
    const hasValidBaseUrl = form.serviceType === 'copilot' || (!!form.baseUrl.trim() && isValidUrl(form.baseUrl))
    const hasValidApiKeys = form.serviceType === 'copilot' || hasConfigurableKeys.value
    return (
      !!form.name.trim() &&
      !!form.serviceType &&
      hasValidBaseUrl &&
      hasValidApiKeys &&
      !modelCapabilitiesError.value &&
      !embeddingCapabilitiesError.value
    )
  })

  // 打开编辑时的可用 Key 快照：随保存提交给后端做三方合并，编辑期间被自动拉黑的 Key 不会因旧快照重新可用。
  const baselineApiKeys = ref<string[]>([])

  const buildSubmitPayload = () => {
    const editing = isEditing.value ? props.channel : undefined
    const payload = buildChannelPayload(form, {
      channelType: props.channelType,
      original: editing
        ? {
            defaultCapability: editing.defaultCapability,
            allowUnknownContext: editing.allowUnknownContext,
            apiKeys: baselineApiKeys.value
          }
        : undefined
    })
    if (managedMultiplier.value) delete payload.groupMultiplier
    applyVisionFallbackReasoning(payload)
    if (!form.streamFirstContentTimeoutEnabled) {
      delete payload.streamFirstContentTimeoutMs
      if (isEditing.value && props.channel?.streamFirstContentTimeoutMs) {
        payload.streamFirstContentTimeoutMs = 0
      }
    }
    if (!form.streamInactivityTimeoutEnabled) {
      delete payload.streamInactivityTimeoutMs
      if (isEditing.value && props.channel?.streamInactivityTimeoutMs) {
        payload.streamInactivityTimeoutMs = 0
      }
    }
    if (!form.streamToolCallIdleTimeoutEnabled) {
      delete payload.streamToolCallIdleTimeoutMs
      if (isEditing.value && props.channel?.streamToolCallIdleTimeoutMs) {
        payload.streamToolCallIdleTimeoutMs = 0
      }
    }
    if (isEditing.value && props.channel?.requestTimeoutMs && !payload.requestTimeoutMs) {
      payload.requestTimeoutMs = 0
    }
    if (isEditing.value && props.channel?.responseHeaderTimeoutMs && !payload.responseHeaderTimeoutMs) {
      payload.responseHeaderTimeoutMs = 0
    }
    if (isEditing.value && props.channel?.rateLimitRpm && !payload.rateLimitRpm) {
      payload.rateLimitRpm = 0
    }
    if (isEditing.value && props.channel?.rateLimitWindowMinutes && !payload.rateLimitWindowMinutes) {
      payload.rateLimitWindowMinutes = 0
    }
    if (isEditing.value && props.channel?.rateLimitMaxConcurrent && !payload.rateLimitMaxConcurrent) {
      payload.rateLimitMaxConcurrent = 0
    }
    return payload
  }

  const applyVisionFallbackReasoning = (payload: Partial<Channel>) => {
    const fallbackModel = normalizeSelectableString(form.visionFallbackModel).trim()
    if (!supportsReasoningMappingOptions.value || !fallbackModel) {
      return
    }

    const reasoningMapping = { ...(payload.reasoningMapping || {}) }
    if (form.visionFallbackReasoningEffort) {
      reasoningMapping[fallbackModel] = form.visionFallbackReasoningEffort
    } else if (!modelMappingRows.value.some(row => row.source === fallbackModel && row.reasoning)) {
      delete reasoningMapping[fallbackModel]
    }
    payload.reasoningMapping = reasoningMapping
  }

  // 以打开时的提交内容为基线；映射行在提交前才同步进 form，因此单独纳入比较。
  const initialSubmitSnapshot = ref('')
  const currentSubmitSnapshot = () =>
    stableStringify({
      payload: buildSubmitPayload(),
      modelMapping: draftModelMapping(),
      reasoningMapping: draftReasoningMapping(),
      noVisionModels: modelMappingRows.value.filter(row => row.noVision && row.target).map(row => row.target)
    })
  const hasUnsavedChanges = computed(
    () =>
      props.show &&
      isEditing.value &&
      initialSubmitSnapshot.value !== '' &&
      currentSubmitSnapshot() !== initialSubmitSnapshot.value
  )

  // 表单操作
  const resetForm = () => {
    initialSubmitSnapshot.value = ''
    resetTransientUiState()
    form.name = ''
    form.serviceType = props.channelType === 'images' || props.channelType === 'vectors' ? 'openai' : ''
    form.authHeader = 'auto'
    form.baseUrl = ''
    form.baseUrls = []
    form.website = ''
    form.insecureSkipVerify = false
    form.lowQuality = false
    form.injectDummyThoughtSignature = false
    form.stripThoughtSignature = false
    form.passbackReasoningContent = false
    form.passbackThinkingBlocks = false
    form.stripEmptyTextBlocks = false
    form.normalizeSystemRoleToTopLevel = false
    form.description = ''
    form.apiKeys = []
    baselineApiKeys.value = []
    form.apiKeyConfigs = undefined
    form.groupMultiplier = null
    form.rechargeRate = null
    form.modelMapping = {}
    form.modelCapabilitiesText = ''
    form.modelCapabilityRows = []
    form.embeddingCapabilityRows = []
    form.defaultContextWindowTokens = null
    form.defaultMaxOutputTokens = null
    form.allowUnknownContext = false
    form.reasoningMapping = {}

    // 清空模型映射行
    modelMappingRows.value = []

    form.reasoningParamStyle = 'reasoning'
    form.textVerbosity = ''
    form.fastMode = false
    form.customHeaders = {}
    form.proxyUrl = ''
    form.requestTimeoutMs = null
    form.responseHeaderTimeoutMs = null
    form.streamFirstContentTimeoutEnabled = false
    form.streamFirstContentTimeoutMs = defaultStreamTimeouts.firstContentMs
    form.streamInactivityTimeoutEnabled = false
    form.streamInactivityTimeoutMs = defaultStreamTimeouts.inactivityMs
    form.streamToolCallIdleTimeoutEnabled = false
    form.streamToolCallIdleTimeoutMs = defaultStreamTimeouts.toolCallIdleMs
    form.rateLimitRpm = null
    form.rateLimitWindowMinutes = null
    form.rateLimitMaxConcurrent = null
    form.rateLimitAutoFromHeaders = true
    form.routePrefix = ''
    form.supportedModels = []
    supportedModelsError.value = ''
    form.autoBlacklistBalance = true
    form.circuitBreakerDisabled = false
    form.normalizeMetadataUserId = defaultNormalizeMetadataUserId()
    form.stripBillingHeader = false
    form.codexNativeToolPassthrough = false
    form.codexToolCompat = false
    form.responsesReasoningFold = false
    form.normalizeNonstandardChatRoles = false
    form.stripCodexClientTools = false
    form.stripImageGenerationTool = false
    form.convertImageUrlToB64Json = false
    form.noVision = false
    form.noVisionModels = []
    form.visionFallbackModel = ''
    form.visionFallbackReasoningEffort = ''
    form.historicalImageTurnLimit = 0

    // 重置 baseUrlsText
    baseUrlsText.value = ''

    // 清空模型缓存和状态
    resetTargetModelOptions()
    fetchingModels.value = false
    fetchModelsError.value = ''
    keyModelsStatus.value.clear()
  }

  const loadChannelData = (channel: Channel) => {
    resetTransientUiState()
    form.name = channel.name
    form.serviceType =
      props.channelType === 'images' || props.channelType === 'vectors' ? 'openai' : channel.serviceType
    form.authHeader = channel.authHeader || 'auto'
    form.baseUrl = channel.baseUrl
    form.baseUrls = channel.baseUrls || []
    form.website = channel.website || ''
    form.insecureSkipVerify = !!channel.insecureSkipVerify
    form.lowQuality = !!channel.lowQuality
    form.injectDummyThoughtSignature = !!channel.injectDummyThoughtSignature
    form.stripThoughtSignature = !!channel.stripThoughtSignature
    form.passbackReasoningContent = !!channel.passbackReasoningContent
    form.passbackThinkingBlocks = !!channel.passbackThinkingBlocks
    form.stripEmptyTextBlocks = !!channel.stripEmptyTextBlocks
    form.normalizeSystemRoleToTopLevel = !!channel.normalizeSystemRoleToTopLevel
    form.description = channel.description || ''

    // 同步 baseUrlsText（优先使用 baseUrls，否则使用 baseUrl），保留用户显式配置的原始 URL 形式
    const rawUrls =
      channel.baseUrls && channel.baseUrls.length > 0 ? channel.baseUrls : channel.baseUrl ? [channel.baseUrl] : []
    baseUrlsText.value = rawUrls.join('\n')
    const urls = syncBaseUrlsFormState(baseUrlsText.value, form.serviceType)
    form.baseUrl = urls.baseUrl
    form.baseUrls = urls.baseUrls

    // 直接存储原始密钥，不需要映射关系
    form.apiKeys = [...channel.apiKeys]
    baselineApiKeys.value = [...channel.apiKeys]
    form.groupMultiplier = channel.groupMultiplier ?? null
    form.rechargeRate = channel.rechargeRate ?? null
    form.apiKeyConfigs = channel.apiKeyConfigs
      ? channel.apiKeyConfigs.map(cfg => ({
          ...cfg,
          models: cfg.models ? [...cfg.models] : undefined
        }))
      : undefined

    form.modelMapping = { ...(channel.modelMapping || {}) }
    form.modelCapabilitiesText =
      Object.keys(channel.modelCapabilities || {}).length > 0
        ? JSON.stringify(normalizeModelCapabilities(channel.modelCapabilities), null, 2)
        : ''
    form.modelCapabilityRows = modelCapabilitiesToRows(channel.modelCapabilities || {}, nextCapabilityRowId)
    form.embeddingCapabilityRows = embeddingCapabilitiesToRows(
      channel.embeddingCapabilities || {},
      nextEmbeddingCapabilityRowId
    )
    form.defaultContextWindowTokens = channel.defaultCapability?.contextWindowTokens || null
    form.defaultMaxOutputTokens = channel.defaultCapability?.maxOutputTokens || null
    form.allowUnknownContext = !!channel.allowUnknownContext
    form.reasoningMapping = { ...(channel.reasoningMapping || {}) }

    // 加载模型映射行
    loadModelMappingRows(channel)

    form.reasoningParamStyle = channel.reasoningParamStyle || 'reasoning'
    form.textVerbosity = channel.textVerbosity || ''
    form.fastMode = !!channel.fastMode
    form.customHeaders = { ...(channel.customHeaders || {}) }
    form.proxyUrl = channel.proxyUrl || ''
    form.requestTimeoutMs = channel.requestTimeoutMs || null
    form.responseHeaderTimeoutMs = channel.responseHeaderTimeoutMs || null
    form.streamFirstContentTimeoutEnabled = !!(
      channel.streamFirstContentTimeoutMs && channel.streamFirstContentTimeoutMs > 0
    )
    form.streamFirstContentTimeoutMs =
      channel.streamFirstContentTimeoutMs && channel.streamFirstContentTimeoutMs > 0
        ? channel.streamFirstContentTimeoutMs
        : defaultStreamTimeouts.firstContentMs
    form.streamInactivityTimeoutEnabled = !!(channel.streamInactivityTimeoutMs && channel.streamInactivityTimeoutMs > 0)
    form.streamInactivityTimeoutMs =
      channel.streamInactivityTimeoutMs && channel.streamInactivityTimeoutMs > 0
        ? channel.streamInactivityTimeoutMs
        : defaultStreamTimeouts.inactivityMs
    form.streamToolCallIdleTimeoutEnabled = !!(
      channel.streamToolCallIdleTimeoutMs && channel.streamToolCallIdleTimeoutMs >= 30000
    )
    form.streamToolCallIdleTimeoutMs =
      channel.streamToolCallIdleTimeoutMs && channel.streamToolCallIdleTimeoutMs >= 30000
        ? channel.streamToolCallIdleTimeoutMs
        : defaultStreamTimeouts.toolCallIdleMs
    form.rateLimitRpm = channel.rateLimitRpm && channel.rateLimitRpm > 0 ? channel.rateLimitRpm : null
    form.rateLimitWindowMinutes =
      channel.rateLimitWindowMinutes && channel.rateLimitWindowMinutes > 0 ? channel.rateLimitWindowMinutes : null
    form.rateLimitMaxConcurrent =
      channel.rateLimitMaxConcurrent && channel.rateLimitMaxConcurrent > 0 ? channel.rateLimitMaxConcurrent : null
    form.rateLimitAutoFromHeaders = channel.rateLimitAutoFromHeaders !== false
    form.routePrefix = channel.routePrefix || ''
    const { validPatterns, hasInvalidPatterns } = filterValidSupportedModelPatterns(channel.supportedModels || [])
    form.supportedModels = validPatterns
    supportedModelsError.value = hasInvalidPatterns ? t('addChannel.supportedModelsInvalidPattern') : ''
    form.autoBlacklistBalance = channel.autoBlacklistBalance ?? true
    form.circuitBreakerDisabled = !!channel.circuitBreakerDisabled
    form.normalizeMetadataUserId = channel.normalizeMetadataUserId ?? false
    form.stripBillingHeader = channel.stripBillingHeader ?? false
    form.codexNativeToolPassthrough = !!channel.codexNativeToolPassthrough
    form.codexToolCompat = channel.codexToolCompat ?? channel.stripCodexClientTools ?? false
    form.responsesReasoningFold = !!channel.responsesReasoningFold
    form.normalizeNonstandardChatRoles = !!channel.normalizeNonstandardChatRoles
    form.stripCodexClientTools = channel.codexToolCompat ?? channel.stripCodexClientTools ?? false
    form.stripImageGenerationTool = !!channel.stripImageGenerationTool
    form.convertImageUrlToB64Json = !!channel.convertImageUrlToB64Json
    form.noVision = !!channel.noVision
    form.noVisionModels = [...(channel.noVisionModels || [])]
    form.visionFallbackModel = channel.visionFallbackModel || ''
    form.visionFallbackReasoningEffort = (channel.reasoningMapping?.[form.visionFallbackModel] || '') as
      'none' | 'low' | 'medium' | 'high' | 'xhigh' | 'max' | ''
    form.historicalImageTurnLimit = channel.historicalImageTurnLimit ?? 0

    // 立即同步 baseUrl 到预览变量，避免等待 debounce
    formBaseUrlPreview.value = channel.baseUrl

    // 清空模型缓存和状态（切换渠道时重置）
    resetTargetModelOptions()
    fetchingModels.value = false
    fetchModelsError.value = ''
    keyModelsStatus.value.clear()

    // 如果有模型映射配置，主动预加载模型列表
    if (channel.modelMapping && Object.keys(channel.modelMapping).length > 0) {
      nextTick(() => {
        fetchTargetModels()
      })
    }

    syncModelMappingToForm()
    initialSubmitSnapshot.value = currentSubmitSnapshot()
  }

  const {
    restoringKey,
    disabledKeys,
    visibleDisabledKeys,
    resetRestoredKeys,
    restoreDisabledKey,
    restoringKeyModel,
    disabledKeyModels,
    visibleDisabledKeyModels,
    restoreDisabledKeyModel,
    suspendingKey,
    suspendKey,
    resumeKey,
    removingKey,
    removeDisabledKey,
    changingGroupModel,
    visibleDisabledGroupModels,
    restoreDisabledGroupModel
  } = useDisabledApiKeys({
    apiService,
    channel: computed(() => props.channel),
    channelType: channelTypeRef,
    emitError: message => emit('error', message),
    onChannelConflict: () => {
      // Key 写操作遇到渠道身份冲突：提示列表已刷新，并刷新渠道列表（保留表单草稿）。
      emit('error', t('toast.channelListChanged'))
      emit('updated')
    },
    form
  })

  // 提交状态：本地表单校验期间或父级保存在途时为 true；重复触发直接忽略，失败后由父级复位。
  const validating = ref(false)
  const submitting = computed(() => validating.value || props.saving === true)

  const {
    targetModelOptions,
    resetTargetModelOptions,
    fetchingModels,
    fetchModelsError,
    keyModelsStatus,
    ensureTargetModelsLoaded,
    fetchTargetModels
  } = useTargetModelFetch({
    apiService,
    channel: computed(() => props.channel),
    channelType: channelTypeRef,
    defaultServiceType: defaultServiceTypeValueFallback,
    form,
    isEditing,
    t,
    visibleDisabledKeys
  })

  const { baseUrlHasError, expectedRequestUrls, customHeadersArray, updateCustomHeaders } = useChannelEditorFormDerived(
    channelTypeRef,
    form,
    baseUrlsText
  )

  // 将 modelMappingRows 转换为 form.modelMapping 对象（保存时使用）
  const syncModelMappingToForm = () => {
    form.modelMapping = {}
    form.reasoningMapping = {}
    form.noVisionModels = []
    const noVisionModels = new Set<string>()

    modelMappingRows.value.forEach(row => {
      if (row.source && row.target) {
        form.modelMapping[row.source] = row.target
        if (row.reasoning) {
          form.reasoningMapping[row.source] = row.reasoning
        }
        if (row.noVision) {
          noVisionModels.add(row.target)
        }
      }
    })

    form.noVisionModels = [...noVisionModels]
  }

  // 从渠道数据初始化 modelMappingRows
  const loadModelMappingRows = (channel: Channel) => {
    const mapping = channel.modelMapping || {}
    const reasoning = channel.reasoningMapping || {}
    const noVisionSet = new Set(channel.noVisionModels || [])

    modelMappingRows.value = Object.entries(mapping).map(([source, target]) => ({
      id: ++rowIdCounter,
      source,
      target,
      reasoning: (reasoning[source] || '') as ModelMappingRow['reasoning'],
      noVision: noVisionSet.has(target)
    }))
  }

  const syncModelMappingRowsFromForm = () => {
    const noVisionSet = new Set(form.noVisionModels || [])

    modelMappingRows.value = Object.entries(form.modelMapping || {}).map(([source, target]) => ({
      id: ++rowIdCounter,
      source,
      target,
      reasoning: (form.reasoningMapping[source] || '') as ModelMappingRow['reasoning'],
      noVision: noVisionSet.has(target)
    }))
  }

  const {
    showModelMappingPresets,
    showMessagesOpenAIChannelPresets,
    showClaudeChannelPresets,
    showCodexResponsesChannelPresets,
    applyPreset
  } = useEditChannelPresets({
    channelType: channelTypeRef,
    form,
    supportsOpenAIAdvancedOptions,
    syncModelMappingRowsFromForm
  })

  // 辅助函数：更新表单字段
  const updateForm = (partial: Record<string, any>) => {
    Object.assign(form, partial)
  }

  // 辅助函数：同步上游模型
  const syncUpstreamModels = () => {
    fetchTargetModels()
  }

  const handleSubmit = async () => {
    if (submitting.value || !formRef.value) return
    const source = props.channel
    validating.value = true
    try {
      if (props.channelType === 'vectors') {
        syncEmbeddingCapabilitiesFromMapping()
      } else {
        syncModelCapabilitiesFromMapping()
      }

      const { valid } = await formRef.value.validate()
      if (!valid || !props.show || props.channel !== source) return
      if (modelCapabilitiesError.value) return
      if (embeddingCapabilitiesError.value) return

      // 将模型映射行同步到 form 对象
      syncModelMappingToForm()

      const channelData = buildSubmitPayload()

      const editPatch =
        source && initialSubmitSnapshot.value
          ? channelEditPatch(channelData, JSON.parse(initialSubmitSnapshot.value).payload as typeof channelData)
          : undefined
      emit('save', channelData, source ? { sourceChannel: source, editPatch } : undefined)
      // 父级同步置位在途标志，但 saving prop 要到下一次渲染才传回；等一拍避免按钮 loading 闪烁。
      await nextTick()
    } finally {
      validating.value = false
    }
  }

  const handleCancel = async () => {
    if (hasUnsavedChanges.value) {
      const discard = await dialogStore.confirm({
        message: t('toast.discardChannelDraft'),
        color: 'warning'
      })
      if (!discard || !props.show) return false
    }
    emit('update:show', false)
    resetForm()
    return true
  }

  const diagnosingCompat = ref(false)
  const diagnoseResult = ref<{ type: 'success' | 'error'; message: string; appliedCount: number } | null>(null)
  let diagnoseTimer: ReturnType<typeof setTimeout> | null = null

  const handleDiagnoseCompat = async () => {
    if (props.channel?.index === undefined || props.channel?.index === null) return
    if (props.channelType === 'images' || props.channelType === 'vectors') return

    diagnosingCompat.value = true
    if (diagnoseTimer) {
      clearTimeout(diagnoseTimer)
      diagnoseTimer = null
    }
    diagnoseResult.value = null
    try {
      const type = props.channelType as 'messages' | 'chat' | 'responses' | 'gemini'
      const result = await apiService.diagnoseChannelCompat(type, props.channel.index)
      const applied: string[] = []
      for (const [key, val] of Object.entries(result.recommendations)) {
        if (val !== undefined && (form as Record<string, unknown>)[key] !== val) {
          updateForm({ [key]: val })
          applied.push(key)
        }
      }
      if (result.urlRecommendations?.recommended) {
        const current = result.urlRecommendations.current
        const recommended = result.urlRecommendations.recommended
        const lines = baseUrlsText.value
          .split('\n')
          .map(line => line.trim())
          .filter(Boolean)
        const nextLines =
          lines.length > 0
            ? lines.map((line, index) => (index === 0 || line === current ? recommended : line))
            : [recommended]
        baseUrlsText.value = Array.from(new Set(nextLines)).join('\n')
        applied.push('baseUrl')
      }
      const message = applied.length
        ? t('channelEditor.compat.diagnoseApplied', { count: applied.length })
        : t('channelEditor.compat.diagnoseNoChange')
      diagnoseResult.value = { type: 'success', message, appliedCount: applied.length }
    } catch (e) {
      diagnoseResult.value = {
        type: 'error',
        message: e instanceof Error ? e.message : t('channelEditor.compat.diagnoseFailed'),
        appliedCount: 0
      }
    } finally {
      diagnosingCompat.value = false
      diagnoseTimer = setTimeout(() => {
        diagnoseResult.value = null
      }, 5000)
    }
  }

  // 监听props变化
  watch(
    () => props.show,
    newShow => {
      if (newShow) {
        dialogMode.value = props.channel ? 'edit' : 'create'
        resetRestoredKeys()
        if (diagnoseTimer) {
          clearTimeout(diagnoseTimer)
          diagnoseTimer = null
        }
        diagnoseResult.value = null

        if (dialogMode.value === 'edit' && props.channel) {
          // 编辑模式：使用完整表单
          loadChannelData(props.channel)
        } else {
          // 添加模式：固定使用快速添加
          resetForm()
        }
        restoreChannelDiscoverySession()

        // dialog 渲染完成后绑定滚动监听，同步左侧导航高亮
        nextTick(() => attachScrollListener())
      } else {
        detachScrollListener()
      }
    }
  )

  watch(
    () => props.channel,
    (newChannel, oldChannel) => {
      const action = resolveChannelWatcherAction({
        show: props.show,
        newChannel,
        oldChannel
      })

      if (action === 'load-edit-channel' && newChannel) {
        dialogMode.value = 'edit'
        loadChannelData(newChannel)
        restoreChannelDiscoverySession()
        return
      }

      if (action === 'reset-new-form') {
        dialogMode.value = 'create'
        resetForm()
        restoreChannelDiscoverySession()
      }
    }
  )

  watch(
    () => (props.show ? stableStringify(buildChannelDiscoveryRequest()) : ''),
    () => {
      if (props.show) {
        restoreChannelDiscoverySession()
      }
    }
  )

  watch(
    () => form.baseUrl,
    value => {
      if (formBaseUrlPreviewTimer !== null) {
        window.clearTimeout(formBaseUrlPreviewTimer)
      }
      formBaseUrlPreviewTimer = window.setTimeout(() => {
        formBaseUrlPreview.value = value
      }, 200)
    },
    { immediate: true }
  )

  watch(mappedTargetModels, () => {
    syncModelCapabilitiesFromMappingWhenIdle()
  })

  watch(
    () =>
      JSON.stringify({
        baseUrl: form.baseUrl,
        baseUrls: form.baseUrls,
        apiKeys: form.apiKeys,
        proxyUrl: form.proxyUrl,
        insecureSkipVerify: form.insecureSkipVerify,
        customHeaders: form.customHeaders,
        authHeader: form.authHeader,
        serviceType: form.serviceType,
        routePrefix: form.routePrefix
      }),
    () => {
      resetTargetModelOptions()
      keyModelsStatus.value.clear()
      fetchModelsError.value = ''
    }
  )

  // ESC键监听 & Cmd/Ctrl+Enter 确认
  const handleKeydown = (event: Event) => {
    const keyboardEvent = event as KeyboardEvent
    if (!props.show) return

    if (keyboardEvent.key === 'Escape') {
      if (isAnySelectMenuOpen.value || Date.now() < suppressDialogEscapeUntil.value) {
        keyboardEvent.preventDefault()
        keyboardEvent.stopPropagation()
        return
      }
      keyboardEvent.preventDefault()
      handleCancel()
      return
    }

    // Cmd/Ctrl+Enter 确认提交
    if (keyboardEvent.key === 'Enter' && (keyboardEvent.metaKey || keyboardEvent.ctrlKey) && !keyboardEvent.shiftKey) {
      keyboardEvent.preventDefault()
      handleSubmit()
    }
  }

  // 编辑器不是路由组件，使用可卸载的导航守卫覆盖协议、子代理子页和站点页切换。
  const removeRouteGuard = router.beforeEach(() => {
    if (!props.show || !isEditing.value) return true
    return handleCancel()
  })

  onMounted(() => {
    document.addEventListener('keydown', handleKeydown)
  })

  onUnmounted(() => {
    removeRouteGuard()
    document.removeEventListener('keydown', handleKeydown)
    detachScrollListener()
    if (formBaseUrlPreviewTimer !== null) {
      window.clearTimeout(formBaseUrlPreviewTimer)
    }
    if (diagnoseTimer !== null) {
      window.clearTimeout(diagnoseTimer)
    }
  })

  return {
    formRef,
    managedMultiplier,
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
    hasUnsavedChanges,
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
    visibleDisabledKeyModels,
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
  }
}
