// Capability test 状态管理逻辑，从 App.vue 抽出。
// 原始代码原样搬运，仅加函数包装。
import { ref, toRaw, watch } from 'vue'
import {
  api,
  type CapabilityTestJob,
  type CapabilityProtocolJobResult,
  type CapabilityModelJobResult,
  type CapabilitySnapshot,
  type Channel,
  type ChannelKind,
  type CapabilityTestJobStartResponse,
  type ChannelLogRetestRequest,
  ApiError
} from '../services/api'

type CapabilityChannelKind = 'messages' | 'chat' | 'responses' | 'gemini'

export function useCapabilityTestManager(
  channelStore: any,
  dialogStore: any,
  showToast: (message: string, type: 'success' | 'error' | 'warning' | 'info') => void,
  t: (key: string, params?: Record<string, any>) => string,
  refreshChannels: () => Promise<void>
) {
  const showCapabilityTestDialog = ref(false)
  const capabilityTestChannelName = ref('')
  const capabilityTestChannel = ref<Channel | null>(null)
  const capabilityTestChannelId = ref<number | null>(null)
  const capabilityTestChannelType = ref<CapabilityChannelKind>('messages')
  const capabilityTestSourceTab = ref<CapabilityChannelKind>('messages')
  const capabilityTestDialogRef = ref<any | null>(null)
  const capabilityTestJobId = ref('')
  const capabilityPollers = ref<Record<string, ReturnType<typeof setInterval>>>({})
  const capabilityTestJob = ref<CapabilityTestJob | null>(null)
  const capabilityTestRpm = ref(30)
  const capabilityTestPreviousJobId = ref('') // 记录上一次的 jobId，用于复用成功结果
  const capabilityRetryPendingUntil = ref<Record<string, number>>({})

  type CapabilityChannelKind = 'messages' | 'chat' | 'responses' | 'gemini'

  const isCapabilityChannelKind = (tab: string): tab is CapabilityChannelKind => {
    return tab === 'messages' || tab === 'chat' || tab === 'responses' || tab === 'gemini'
  }

  const capabilityPlaceholderModels: Record<string, string[]> = {
    // ⚠️ 修改此处时必须同步修改后端 backend-go/internal/handlers/capability_probe_models.go
    // 用于开始接口返回前的首屏占位
    messages: [
      'claude-fable-5-2',
      'claude-opus-5-6',
      'claude-opus-5-5',
      'claude-sonnet-5-6',
      'claude-sonnet-5-5',
      'claude-haiku-5-5'
    ],
    chat: [
      'gpt-6.3-astra',
      'gpt-6.2-astra',
      'gpt-6.2-sol',
      'gpt-6.1-sol',
      'gpt-6.1-terra',
      'gpt-6-astra',
      'gpt-6-sol',
      'gpt-6-luna',
      'codex-auto-review'
    ],
    responses: [
      'gpt-6.3-astra',
      'gpt-6.2-astra',
      'gpt-6.2-sol',
      'gpt-6.1-sol',
      'gpt-6.1-terra',
      'gpt-6-astra',
      'gpt-6-sol',
      'gpt-6-luna',
      'codex-auto-review'
    ],
    gemini: [
      'gemini-helium',
      'gemini-4-hydrogen',
      'gemini-4-carbon',
      'gemini-4-neon',
      'gemini-3.8-flash',
      'gemini-3.6-flash',
      'gemini-3.5-flash-lite',
      'gemini-3.1-pro-preview',
      'gemini-3-flash-preview',
      'gemini-3.1-flash-lite'
    ],
    images: ['gpt-image-2', 'gpt-image-1', 'dall-e-3', 'dall-e-2']
  }

  // 复合协议支持：将 from->to 的 from 映射到对应的占位模型集
  const getPlaceholderModelsForProtocol = (protocol: string): string[] => {
    if (protocol.includes('->')) {
      const from = protocol.split('->')[0]
      return capabilityPlaceholderModels[from] ?? []
    }
    return capabilityPlaceholderModels[protocol] ?? []
  }

  const capabilityBaseProtocolOrder = ['messages', 'responses', 'chat', 'gemini'] as const
  type CapabilityBaseProtocol = (typeof capabilityBaseProtocolOrder)[number]
  type CapabilityCopyTargetProtocol = CapabilityBaseProtocol | 'images'

  const capabilityNativeServiceTypeByProtocol: Record<CapabilityCopyTargetProtocol, Channel['serviceType']> = {
    messages: 'claude',
    responses: 'responses',
    chat: 'openai',
    gemini: 'gemini',
    images: 'openai'
  }

  const getCapabilityNativeServiceType = (protocol: string): Channel['serviceType'] | null => {
    return capabilityNativeServiceTypeByProtocol[protocol as CapabilityCopyTargetProtocol] ?? null
  }

  // 判断协议是否为已知协议（基础协议 或 复合协议 from->to，其中 from 是已知基础协议）
  const isCapabilityProtocol = (protocol: string): boolean => {
    if (capabilityBaseProtocolOrder.includes(protocol as CapabilityBaseProtocol)) return true
    if (protocol.includes('->')) {
      const from = protocol.split('->')[0]
      return capabilityBaseProtocolOrder.includes(from as CapabilityBaseProtocol)
    }
    return false
  }

  const buildCapabilityModels = (
    protocol: string,
    status: CapabilityModelJobResult['status'],
    models?: string[]
  ): CapabilityModelJobResult[] => {
    const now = new Date().toISOString()
    const targetModels = models?.length ? models : getPlaceholderModelsForProtocol(protocol)
    return targetModels.map(model => ({
      model,
      status,
      lifecycle: status === 'running' ? 'active' : 'pending',
      outcome: 'unknown',
      success: false,
      latency: 0,
      streamingSupported: false,
      testedAt: now
    }))
  }

  const buildCapabilityProtocolResult = (
    protocol: string,
    status: CapabilityProtocolJobResult['status'],
    models?: string[]
  ): CapabilityProtocolJobResult => {
    const now = new Date().toISOString()
    const modelStatus: CapabilityModelJobResult['status'] =
      status === 'running' ? 'running' : status === 'queued' ? 'queued' : 'idle'
    const modelResults = buildCapabilityModels(protocol, modelStatus, models)
    return {
      protocol,
      status,
      lifecycle: status === 'running' ? 'active' : 'pending',
      outcome: 'unknown',
      success: false,
      latency: 0,
      streamingSupported: false,
      testedModel: '',
      modelResults,
      successCount: 0,
      attemptedModels: modelResults.length,
      testedAt: now
    }
  }

  const toRetryingCapabilityModel = (modelResult: CapabilityModelJobResult): CapabilityModelJobResult => ({
    ...modelResult,
    status: 'running',
    lifecycle: 'active',
    outcome: 'unknown',
    success: false,
    error: undefined,
    reason: undefined
  })

  const markCapabilityModelRetrying = (job: CapabilityTestJob, protocol: string, model: string): CapabilityTestJob => ({
    ...job,
    tests: job.tests.map(test => {
      if (test.protocol !== protocol) return test
      return {
        ...test,
        modelResults: (test.modelResults ?? []).map(modelResult => {
          if (modelResult.model !== model) return modelResult
          return toRetryingCapabilityModel(modelResult)
        })
      }
    })
  })

  const applyCapabilityRetryPending = (
    job: CapabilityTestJob,
    pendingMap: Record<string, number>,
    now: number
  ): CapabilityTestJob => ({
    ...job,
    tests: job.tests.map(test => ({
      ...test,
      modelResults: (test.modelResults ?? []).map(modelResult => {
        const key = `${test.protocol}:${modelResult.model}`
        const pendingUntil = pendingMap[key]
        if (!pendingUntil || now >= pendingUntil) {
          delete pendingMap[key]
          return modelResult
        }
        if (modelResult.lifecycle === 'pending' || modelResult.lifecycle === 'active') {
          return modelResult
        }
        return toRetryingCapabilityModel(modelResult)
      })
    }))
  })

  const isIdleCapabilityTest = (test: CapabilityProtocolJobResult): boolean => {
    return (test.status as string) === 'idle'
  }

  const isActiveCapabilityTest = (test: CapabilityProtocolJobResult): boolean => {
    return (
      !isIdleCapabilityTest(test) &&
      test.lifecycle !== 'cancelled' &&
      test.lifecycle !== 'done' &&
      (test.lifecycle === 'active' || test.status === 'running')
    )
  }

  const isBusyCapabilityTest = (test: CapabilityProtocolJobResult): boolean => {
    return (
      !isIdleCapabilityTest(test) &&
      test.lifecycle !== 'cancelled' &&
      test.lifecycle !== 'done' &&
      (test.lifecycle === 'pending' ||
        test.lifecycle === 'active' ||
        test.status === 'queued' ||
        test.status === 'running')
    )
  }

  const isBusyCapabilityModel = (test: CapabilityProtocolJobResult, model: string): boolean => {
    const modelResult = test.modelResults?.find(result => result.model === model)
    if (!modelResult || modelResult.status === 'idle') return false
    return (
      modelResult.lifecycle === 'pending' ||
      modelResult.lifecycle === 'active' ||
      modelResult.status === 'queued' ||
      modelResult.status === 'running'
    )
  }

  const isPendingCapabilityTest = (test: CapabilityProtocolJobResult): boolean => {
    return (
      !isIdleCapabilityTest(test) &&
      test.lifecycle !== 'cancelled' &&
      test.lifecycle !== 'done' &&
      (test.lifecycle === 'pending' || test.status === 'queued')
    )
  }

  const isSuccessfulCapabilityTest = (test: CapabilityProtocolJobResult): boolean => {
    return test.success || test.outcome === 'success'
  }

  const getCapabilityAggregateState = (
    tests: CapabilityProtocolJobResult[]
  ): {
    status: CapabilityTestJob['status']
    lifecycle: CapabilityTestJob['lifecycle']
    outcome: CapabilityTestJob['outcome']
    activeOperations: number
  } => {
    const nonIdleTests = tests.filter(test => !isIdleCapabilityTest(test))
    const activeOperations = tests.filter(isActiveCapabilityTest).length
    if (nonIdleTests.length === 0) {
      return {
        status: 'idle' as const,
        lifecycle: 'pending' as const,
        outcome: 'unknown' as const,
        activeOperations: 0
      }
    }
    if (activeOperations > 0) {
      return { status: 'running' as const, lifecycle: 'active' as const, outcome: 'unknown' as const, activeOperations }
    }
    if (tests.some(isPendingCapabilityTest)) {
      return {
        status: 'queued' as const,
        lifecycle: 'pending' as const,
        outcome: 'unknown' as const,
        activeOperations: 0
      }
    }

    const cancelledCount = nonIdleTests.filter(
      test => test.lifecycle === 'cancelled' || test.outcome === 'cancelled'
    ).length
    if (cancelledCount === nonIdleTests.length) {
      return {
        status: 'cancelled' as const,
        lifecycle: 'cancelled' as const,
        outcome: 'cancelled' as const,
        activeOperations: 0
      }
    }

    const successCount = nonIdleTests.filter(isSuccessfulCapabilityTest).length
    if (successCount === 0) {
      return { status: 'failed' as const, lifecycle: 'done' as const, outcome: 'failed' as const, activeOperations: 0 }
    }

    const outcome = successCount === tests.length ? 'success' : 'partial'
    return { status: 'completed' as const, lifecycle: 'done' as const, outcome, activeOperations: 0 }
  }

  const buildCapabilityProgress = (tests: CapabilityProtocolJobResult[]) => {
    const progress = {
      totalModels: 0,
      queuedModels: 0,
      runningModels: 0,
      successModels: 0,
      failedModels: 0,
      skippedModels: 0,
      completedModels: 0
    }

    for (const test of tests) {
      for (const modelResult of test.modelResults ?? []) {
        progress.totalModels += 1
        if ((modelResult.status as string) === 'idle') continue
        if (modelResult.lifecycle === 'cancelled' || modelResult.status === 'skipped') {
          progress.skippedModels += 1
          progress.completedModels += 1
          continue
        }
        if (modelResult.lifecycle === 'active' || modelResult.status === 'running') {
          progress.runningModels += 1
          continue
        }
        if (modelResult.lifecycle === 'pending') {
          progress.queuedModels += 1
          continue
        }
        if (modelResult.status === 'success' || modelResult.outcome === 'success') {
          progress.successModels += 1
          progress.completedModels += 1
          continue
        }
        progress.failedModels += 1
        progress.completedModels += 1
      }
    }

    return progress
  }

  // normalizeCapabilityTests 将测试结果归一化：
  // 1. 保留所有已知协议（含复合协议），复合协议排在最前
  // 2. 补齐缺失的基础协议（以 idle 状态占位）
  const mergeCapabilityProtocolResult = (
    baseTest: CapabilityProtocolJobResult,
    incomingTest: CapabilityProtocolJobResult
  ): CapabilityProtocolJobResult => {
    const modelResultsByModel = new Map<string, CapabilityModelJobResult>()
    for (const modelResult of baseTest.modelResults ?? []) {
      modelResultsByModel.set(modelResult.model, modelResult)
    }
    for (const modelResult of incomingTest.modelResults ?? []) {
      modelResultsByModel.set(modelResult.model, modelResult)
    }
    const modelResults = Array.from(modelResultsByModel.values())

    const attemptedModels = modelResults.filter(modelResult => (modelResult.status as string) !== 'idle').length

    return {
      ...baseTest,
      ...incomingTest,
      modelResults,
      attemptedModels,
      successCount: modelResults.filter(
        modelResult => modelResult.status === 'success' || modelResult.outcome === 'success'
      ).length
    }
  }

  const normalizeCapabilityTests = (tests: CapabilityProtocolJobResult[]): CapabilityProtocolJobResult[] => {
    const testsByProtocol = new Map<string, CapabilityProtocolJobResult>()

    for (const test of tests) {
      if (!isCapabilityProtocol(test.protocol)) continue
      const existingTest = testsByProtocol.get(test.protocol)
      testsByProtocol.set(test.protocol, existingTest ? mergeCapabilityProtocolResult(existingTest, test) : test)
    }

    const compositeTests = Array.from(testsByProtocol.values()).filter(test => test.protocol.includes('->'))
    const baseTests = capabilityBaseProtocolOrder.map(
      protocol => testsByProtocol.get(protocol) ?? buildCapabilityProtocolResult(protocol, 'idle')
    )

    // 复合协议排在基础协议前面
    return [...compositeTests, ...baseTests]
  }

  const buildCapabilityIdleJob = (
    channelId: number,
    channelName: string,
    channelKind: CapabilityChannelKind
  ): CapabilityTestJob => {
    const now = new Date().toISOString()
    const tests = capabilityBaseProtocolOrder.map(protocol => buildCapabilityProtocolResult(protocol, 'idle'))
    const progress = buildCapabilityProgress(tests)

    return {
      jobId: '',
      channelId,
      channelName,
      channelKind,
      sourceType: '',
      status: 'idle',
      lifecycle: 'pending',
      outcome: 'unknown',
      runMode: 'fresh',
      tests,
      compatibleProtocols: [],
      totalDuration: 0,
      updatedAt: now,
      targetProtocols: [...capabilityBaseProtocolOrder],
      progress
    }
  }

  const mergeCapabilityJob = (baseJob: CapabilityTestJob, incomingJob: CapabilityTestJob): CapabilityTestJob => {
    const tests = normalizeCapabilityTests([...baseJob.tests, ...incomingJob.tests])
    const aggregate = getCapabilityAggregateState(tests)
    const protocolsInIncoming = incomingJob.tests.map(test => test.protocol).filter(isCapabilityProtocol)
    const protocolJobIds = { ...(baseJob.protocolJobIds ?? {}), ...(incomingJob.protocolJobIds ?? {}) }
    const protocolJobRefs = { ...(baseJob.protocolJobRefs ?? {}), ...(incomingJob.protocolJobRefs ?? {}) }

    if (incomingJob.jobId) {
      for (const protocol of protocolsInIncoming) {
        const incomingProtocolJobId =
          incomingJob.protocolJobRefs?.[protocol]?.jobId || incomingJob.protocolJobIds?.[protocol] || incomingJob.jobId
        protocolJobIds[protocol] = incomingProtocolJobId
        protocolJobRefs[protocol] = incomingJob.protocolJobRefs?.[protocol] ?? {
          jobId: incomingProtocolJobId,
          channelKind: incomingJob.channelKind as CapabilityChannelKind,
          channelId: incomingJob.channelId
        }
      }
    }

    return {
      ...baseJob,
      ...incomingJob,
      protocolJobIds,
      protocolJobRefs,
      status: aggregate.status,
      lifecycle: aggregate.lifecycle,
      outcome: aggregate.outcome,
      activeOperations: aggregate.activeOperations,
      tests,
      compatibleProtocols: tests.filter(isSuccessfulCapabilityTest).map(test => test.protocol),
      progress: buildCapabilityProgress(tests),
      targetProtocols: [...capabilityBaseProtocolOrder],
      updatedAt: incomingJob.updatedAt || baseJob.updatedAt || new Date().toISOString()
    }
  }

  const getCapabilitySnapshotJobId = (snapshot: CapabilitySnapshot): string => {
    const activeProtocol = snapshot.tests.find(
      test => test.lifecycle === 'active' || test.lifecycle === 'pending'
    )?.protocol
    if (activeProtocol) {
      return snapshot.protocolJobRefs?.[activeProtocol]?.jobId || snapshot.protocolJobIds?.[activeProtocol] || ''
    }
    return Object.values(snapshot.protocolJobIds ?? {})[0] ?? ''
  }

  const buildCapabilityJobFromSnapshot = (
    snapshot: CapabilitySnapshot,
    channelId: number,
    channelName: string,
    channelKind: CapabilityChannelKind
  ): CapabilityTestJob => {
    const baseJob = buildCapabilityIdleJob(channelId, channelName, channelKind)
    const snapshotJobId = getCapabilitySnapshotJobId(snapshot)
    const snapshotJob: CapabilityTestJob = {
      ...baseJob,
      jobId: snapshotJobId,
      protocolJobIds: snapshot.protocolJobIds,
      protocolJobRefs: snapshot.protocolJobRefs,
      sourceType: snapshot.sourceType,
      tests: snapshot.tests,
      compatibleProtocols: snapshot.compatibleProtocols,
      totalDuration: snapshot.totalDuration,
      progress: snapshot.progress,
      lifecycle: snapshot.lifecycle,
      outcome: snapshot.outcome,
      status:
        snapshot.lifecycle === 'active'
          ? 'running'
          : snapshot.lifecycle === 'cancelled'
            ? 'cancelled'
            : snapshot.lifecycle === 'done'
              ? 'completed'
              : 'queued',
      updatedAt: snapshot.updatedAt,
      snapshotUpdatedAt: snapshot.updatedAt
    }
    return {
      ...mergeCapabilityJob(baseJob, snapshotJob),
      snapshotUpdatedAt: snapshot.updatedAt
    }
  }

  const isCurrentCapabilitySource = (source: Channel | null) =>
    source !== null && showCapabilityTestDialog.value && capabilityTestChannel.value === source

  watch(
    showCapabilityTestDialog,
    open => {
      if (!open) {
        stopAllCapabilityPolling()
        capabilityRetryPendingUntil.value = {}
        capabilityTestChannelName.value = ''
        capabilityTestChannel.value = null
        capabilityTestChannelId.value = null
        capabilityTestJob.value = null
        capabilityTestJobId.value = ''
        capabilityTestPreviousJobId.value = ''
      }
    },
    { flush: 'sync' }
  )

  const collectActiveJobIds = (job: CapabilityTestJob | null): string[] => {
    if (!job) return []
    const seen = new Set<string>()
    for (const test of job.tests) {
      if (test.lifecycle === 'active' || test.lifecycle === 'pending') {
        const jId = job.protocolJobRefs?.[test.protocol]?.jobId || job.protocolJobIds?.[test.protocol]
        if (jId && !seen.has(jId)) seen.add(jId)
      }
    }
    return Array.from(seen)
  }

  const isCapabilityJobTerminal = (job: CapabilityTestJob | null | undefined) => {
    if (!job) return false
    return job.lifecycle === 'done' || job.lifecycle === 'cancelled'
  }
  const stopCapabilityPolling = (jobId: string) => {
    if (!jobId || !capabilityPollers.value[jobId]) return
    clearInterval(capabilityPollers.value[jobId])
    delete capabilityPollers.value[jobId]
  }

  const stopAllCapabilityPolling = () => {
    for (const jobId of Object.keys(capabilityPollers.value)) {
      clearInterval(capabilityPollers.value[jobId])
    }
    capabilityPollers.value = {}
  }

  const startCapabilityPolling = (channelType: CapabilityChannelKind, channelId: number, jobId: string) => {
    if (!jobId || capabilityPollers.value[jobId]) return
    const source = capabilityTestChannel.value
    capabilityPollers.value[jobId] = setInterval(async () => {
      if (!isCurrentCapabilitySource(source)) return
      try {
        const latest = await api.getChannelCapabilityTestStatus(channelType, channelId, jobId)
        if (!isCurrentCapabilitySource(source)) return
        updateCapabilityJob(latest)
      } catch (error) {
        console.error('Failed to poll capability test job:', error)
      }
    }, 1000)
  }

  const updateCapabilityJob = (job: CapabilityTestJob) => {
    const incomingJob = applyCapabilityRetryPending(job, capabilityRetryPendingUntil.value, Date.now())
    const currentJob = capabilityTestJob.value
    const channelKind = isCapabilityChannelKind(job.channelKind)
      ? job.channelKind
      : isCapabilityChannelKind(channelStore.activeTab)
        ? channelStore.activeTab
        : 'messages'
    const baseJob =
      currentJob && currentJob.channelId === job.channelId && currentJob.channelKind === job.channelKind
        ? currentJob
        : buildCapabilityIdleJob(job.channelId, job.channelName, channelKind)
    const mergedJob = mergeCapabilityJob(baseJob, incomingJob)

    capabilityTestJob.value = mergedJob
    capabilityTestJobId.value = job.jobId
    if (isCapabilityJobTerminal(job)) {
      stopCapabilityPolling(job.jobId)
    }
  }

  const getCapabilityPreviousJobId = (protocol: string): string | undefined => {
    const currentJob = capabilityTestJob.value
    return (
      currentJob?.protocolJobRefs?.[protocol]?.jobId ||
      currentJob?.protocolJobIds?.[protocol] ||
      capabilityTestPreviousJobId.value ||
      undefined
    )
  }

  const testChannelCapability = async (channelId: number, clickedChannel?: Channel) => {
    if (!isCapabilityChannelKind(channelStore.activeTab)) {
      showToast(t('toast.unsupportedProtocol', { protocol: channelStore.activeTab }), 'warning')
      return
    }

    const channel = channelStore.currentChannelsData.channels?.find((ch: Channel) => ch.index === channelId)
    const matchesClickedRow =
      !clickedChannel ||
      clickedChannel === channel ||
      (clickedChannel.channelUid && clickedChannel.channelUid === channel?.channelUid)
    if (!channel || !matchesClickedRow) {
      showToast(t('toast.sourceChannelMissing'), 'error')
      return
    }

    // 从渠道的实际 serviceType 推导 channelKind，而不是从 activeTab
    const channelType = channelStore.activeTab // API 路径由渠道配置位置决定
    const sourceTab = channelStore.activeTab // 当前查看的 Tab 协议类型
    capabilityTestChannelName.value = channel.name || t('capability.channelFallback', { id: channelId })
    const previousJobId =
      capabilityTestChannelType.value === channelType &&
      capabilityTestChannelId.value === channelId &&
      capabilityTestChannel.value?.channelUid === channel.channelUid
        ? capabilityTestJobId.value
        : ''
    capabilityTestChannel.value = globalThis.structuredClone(toRaw(channel))
    const source = capabilityTestChannel.value
    capabilityTestChannelId.value = channelId
    capabilityTestChannelType.value = channelType
    capabilityTestSourceTab.value = sourceTab

    if (dialogStore.showAddChannelModal) {
      dialogStore.closeAddChannelModal()
    }
    if (dialogStore.showEditChannelModal) {
      dialogStore.closeEditChannelModal()
    }

    showCapabilityTestDialog.value = true
    stopAllCapabilityPolling()
    capabilityRetryPendingUntil.value = {}
    capabilityTestPreviousJobId.value = previousJobId
    capabilityTestJobId.value = ''
    capabilityTestJob.value = buildCapabilityIdleJob(channelId, capabilityTestChannelName.value, channelType)

    try {
      // sourceTab 是渠道的实际协议类型，channelType 是 API 路径
      const snapshot = await api.getChannelCapabilitySnapshot(channelType, channelId, sourceTab)
      if (!isCurrentCapabilitySource(source)) return
      const snapshotJob = buildCapabilityJobFromSnapshot(
        snapshot,
        channelId,
        capabilityTestChannelName.value,
        channelType
      )
      capabilityTestJob.value = snapshotJob
      capabilityTestJobId.value = snapshotJob.jobId
      if (!isCapabilityJobTerminal(snapshotJob)) {
        const activeIds = collectActiveJobIds(snapshotJob)
        for (const jId of activeIds) {
          startCapabilityPolling(channelType, channelId, jId)
        }
      }
    } catch (error) {
      if (!isCurrentCapabilitySource(source)) return
      if (error instanceof ApiError && error.status === 404) return
      if (error instanceof ApiError && error.status === 401) {
        // 401 已由 ApiService 清除认证，关闭能力测试对话框
        showCapabilityTestDialog.value = false
        return
      }
      const message = error instanceof Error ? error.message : t('system.unknown')
      capabilityTestDialogRef.value?.setError(t('toast.capabilityFailed', { message }))
    }
  }

  const handleTestCapabilityProtocol = async (
    protocol: string,
    models?: string[],
    options?: { reasoningEffort?: string; force?: boolean; allowBusy?: boolean }
  ) => {
    if (!isCapabilityChannelKind(channelStore.activeTab) || !isCapabilityProtocol(protocol)) {
      return
    }
    if (capabilityTestChannelId.value === null) return

    const existingTest = capabilityTestJob.value?.tests.find(test => test.protocol === protocol)
    // force 只跳过缓存，不能绕过同一协议正在执行的任务；避免快速重复点击产生竞态。
    if (!options?.allowBusy && existingTest && isBusyCapabilityTest(existingTest)) return

    const channelType = capabilityTestChannelType.value
    const channelId = capabilityTestChannelId.value
    const previousJobId = options?.force ? undefined : getCapabilityPreviousJobId(protocol)
    const source = capabilityTestChannel.value
    const currentJob =
      capabilityTestJob.value ?? buildCapabilityIdleJob(channelId, capabilityTestChannelName.value, channelType)
    capabilityTestJob.value = mergeCapabilityJob(currentJob, {
      ...currentJob,
      jobId: '',
      status: 'queued',
      lifecycle: 'pending',
      outcome: 'unknown',
      tests: [buildCapabilityProtocolResult(protocol, 'queued', models)],
      targetProtocols: [protocol],
      updatedAt: new Date().toISOString()
    })
    try {
      const startResp: CapabilityTestJobStartResponse = await api.startChannelCapabilityTest(channelType, channelId, {
        targetProtocols: [protocol],
        previousJobId,
        rpm: capabilityTestRpm.value,
        sourceTab: capabilityTestSourceTab.value,
        models,
        reasoningEffort: options?.reasoningEffort,
        force: options?.force
      })
      if (!isCurrentCapabilitySource(source)) return
      capabilityTestJobId.value = startResp.jobId

      if (startResp.job) {
        updateCapabilityJob(startResp.job)
      }

      if (
        isCapabilityJobTerminal(startResp.job) &&
        !(startResp.job?.activeOperations && startResp.job.activeOperations > 0)
      ) {
        return
      }

      startCapabilityPolling(channelType, channelId, startResp.jobId)
    } catch (error) {
      if (isCurrentCapabilitySource(source)) {
        const message = error instanceof Error ? error.message : t('system.unknown')
        capabilityTestDialogRef.value?.setError(t('toast.capabilityFailed', { message }))
      }
    }
  }

  const handleTestCapabilityProtocolWithModels = handleTestCapabilityProtocol

  const retestCapabilityModel = async (request: ChannelLogRetestRequest) => {
    const opening = testChannelCapability(request.channelId)
    const source = capabilityTestChannel.value
    await opening
    if (!isCurrentCapabilitySource(source) || capabilityTestChannelId.value !== request.channelId) return
    await handleTestCapabilityProtocol(request.protocol, [request.model], {
      reasoningEffort: request.reasoningEffort,
      force: true
    })
  }

  const getCapabilityConflictMessage = (error: unknown, operation: 'cancel' | 'retry'): string => {
    if (!(error instanceof ApiError) || error.status !== 409) return ''
    // 这些能力操作的后端 409 不带错误码；带其他错误码时仍按通用失败处理。
    if (typeof error.details === 'object' && error.details !== null && 'code' in error.details) return ''
    if (operation === 'cancel') return t('capability.cancelNotRunning')
    const message = error.message.toLowerCase()
    if (message.includes('still running')) return t('capability.retryStillRunning')
    if (message.includes('not retryable')) return t('capability.modelNotRetryable')
    return ''
  }

  const showCapabilityFailure = (error: unknown) => {
    const message = error instanceof Error ? error.message : t('system.unknown')
    capabilityTestDialogRef.value?.setError(t('toast.capabilityFailed', { message }))
  }

  const refreshCapabilityJob = async (
    channelType: CapabilityChannelKind,
    channelId: number,
    source: Channel | null
  ) => {
    stopAllCapabilityPolling()
    const snapshot = await api.getChannelCapabilitySnapshot(channelType, channelId, channelType)
    if (!isCurrentCapabilitySource(source)) return
    const snapshotJob = buildCapabilityJobFromSnapshot(
      snapshot,
      channelId,
      capabilityTestChannelName.value,
      channelType
    )
    capabilityTestJob.value = snapshotJob
    capabilityTestJobId.value = snapshotJob.jobId
    if (!isCapabilityJobTerminal(snapshotJob)) {
      const refreshedActiveIds = collectActiveJobIds(snapshotJob)
      for (const jId of refreshedActiveIds) {
        startCapabilityPolling(channelType, channelId, jId)
      }
    }
  }

  const handleCancelCapabilityTest = async () => {
    if (!capabilityTestJob.value) return
    if (!capabilityTestChannelType.value) return
    if (capabilityTestChannelId.value === null) return
    const source = capabilityTestChannel.value
    try {
      const activeIds = collectActiveJobIds(capabilityTestJob.value)
      const channelType = capabilityTestChannelType.value
      const channelId = capabilityTestChannelId.value
      let conflictMessage = ''
      for (const jId of activeIds) {
        if (!isCurrentCapabilitySource(source)) return
        try {
          await api.cancelCapabilityTest(channelType, channelId, jId)
        } catch (error) {
          const conflict = getCapabilityConflictMessage(error, 'cancel')
          if (conflict) {
            conflictMessage = conflict
            continue
          }
          if (error instanceof ApiError && error.status === 409) {
            if (isCurrentCapabilitySource(source)) showCapabilityFailure(error)
            return
          }
          console.error('Failed to cancel capability test job:', jId, error)
        }
      }
      if (!isCurrentCapabilitySource(source)) return
      await refreshCapabilityJob(channelType, channelId, source)
      if (isCurrentCapabilitySource(source) && conflictMessage) {
        capabilityTestDialogRef.value?.setError(conflictMessage)
      }
    } catch (error) {
      console.error('Failed to cancel capability test:', error)
      if (isCurrentCapabilitySource(source)) showCapabilityFailure(error)
    }
  }

  const handleRetryCapabilityModel = async (protocol: string, model: string) => {
    if (!capabilityTestJob.value) return
    if (!capabilityTestChannelType.value) return
    if (capabilityTestChannelId.value === null) return
    const channelId = capabilityTestChannelId.value
    const job = capabilityTestJob.value
    const source = capabilityTestChannel.value
    const protocolTest = job.tests.find(t => t.protocol === protocol)
    if (!protocolTest) return
    if (isBusyCapabilityTest(protocolTest)) return
    if (isBusyCapabilityModel(protocolTest, model)) return
    const retryJobId = job.protocolJobRefs?.[protocol]?.jobId || job.protocolJobIds?.[protocol]
    if (!retryJobId) {
      // 没有 jobId（虚拟协议未测试过），启动单模型测试
      handleTestCapabilityProtocolWithModels(protocol, [model])
      return
    }
    try {
      const pendingKey = `${protocol}:${model}`
      capabilityRetryPendingUntil.value[pendingKey] = Date.now() + 1000

      capabilityTestJob.value = markCapabilityModelRetrying(capabilityTestJob.value, protocol, model)

      await api.retryCapabilityTestModel(capabilityTestChannelType.value, channelId, retryJobId, protocol, model)
      if (!isCurrentCapabilitySource(source)) return
      startCapabilityPolling(capabilityTestChannelType.value, channelId, retryJobId)
    } catch (error) {
      if (!isCurrentCapabilitySource(source)) return
      const conflictMessage = getCapabilityConflictMessage(error, 'retry')
      if (conflictMessage) {
        try {
          await refreshCapabilityJob(capabilityTestChannelType.value, channelId, source)
          if (isCurrentCapabilitySource(source)) capabilityTestDialogRef.value?.setError(conflictMessage)
        } catch (refreshError) {
          if (isCurrentCapabilitySource(source)) showCapabilityFailure(refreshError)
        }
        return
      }
      if (error instanceof ApiError && error.status === 404) {
        await handleTestCapabilityProtocolWithModels(protocol, [model], { allowBusy: true })
        return
      }
      console.error('Failed to retry capability test model:', error)
      showCapabilityFailure(error)
    }
  }

  // 复制渠道到目标协议 Tab
  const handleCopyToTab = async (targetProtocol: string, serviceProtocol = targetProtocol) => {
    const sourceChannel = capabilityTestChannel.value
    if (!showCapabilityTestDialog.value || !sourceChannel) return

    const targetServiceType = getCapabilityNativeServiceType(serviceProtocol)
    if (!targetServiceType) {
      showToast(t('toast.unsupportedProtocol', { protocol: serviceProtocol }), 'error')
      return
    }

    // 构造渠道配置（仅复制核心连接信息）
    const channelConfig: Omit<Channel, 'index' | 'latency' | 'status'> = {
      name: sourceChannel.name,
      serviceType: targetServiceType,
      baseUrl: sourceChannel.baseUrl,
      baseUrls: sourceChannel.baseUrls,
      apiKeys: [...sourceChannel.apiKeys],
      description: sourceChannel.description,
      website: sourceChannel.website,
      proxyUrl: sourceChannel.proxyUrl,
      requestTimeoutMs: sourceChannel.requestTimeoutMs,
      streamFirstContentTimeoutMs: sourceChannel.streamFirstContentTimeoutMs,
      streamInactivityTimeoutMs: sourceChannel.streamInactivityTimeoutMs,
      insecureSkipVerify: sourceChannel.insecureSkipVerify,
      modelMapping: sourceChannel.modelMapping,
      reasoningMapping: sourceChannel.reasoningMapping,
      reasoningParamStyle: sourceChannel.reasoningParamStyle,
      textVerbosity: sourceChannel.textVerbosity,
      fastMode: sourceChannel.fastMode,
      customHeaders: sourceChannel.customHeaders,
      pinned: sourceChannel.pinned,
      priority: sourceChannel.priority,
      lowQuality: sourceChannel.lowQuality,
      injectDummyThoughtSignature: sourceChannel.injectDummyThoughtSignature,
      stripThoughtSignature: sourceChannel.stripThoughtSignature,
      passbackReasoningContent: sourceChannel.passbackReasoningContent,
      passbackThinkingBlocks: sourceChannel.passbackThinkingBlocks,
      supportedModels: sourceChannel.supportedModels,
      stripEmptyTextBlocks: sourceChannel.stripEmptyTextBlocks,
      normalizeSystemRoleToTopLevel: sourceChannel.normalizeSystemRoleToTopLevel,
      normalizeNonstandardChatRoles: sourceChannel.normalizeNonstandardChatRoles,
      stripImageGenerationTool: sourceChannel.stripImageGenerationTool,
      rateLimitRpm: sourceChannel.rateLimitRpm,
      rateLimitBurst: sourceChannel.rateLimitBurst,
      rateLimitMaxConcurrent: sourceChannel.rateLimitMaxConcurrent,
      rateLimitAutoFromHeaders: sourceChannel.rateLimitAutoFromHeaders,
      rpm: sourceChannel.rpm ?? 30
    }

    try {
      const targetType = ['messages', 'chat', 'gemini', 'responses', 'images'].find(
        (type): type is ChannelKind => type === targetProtocol
      )
      if (!targetType) {
        showToast(t('toast.unsupportedProtocol', { protocol: targetProtocol }), 'error')
        return
      }

      await api.addChannel(targetType, channelConfig)
      if (!isCurrentCapabilitySource(sourceChannel)) return
      showToast(t('toast.channelCopied', { protocol: targetProtocol }), 'success')
      await refreshChannels()
    } catch (error) {
      if (isCurrentCapabilitySource(sourceChannel)) {
        showToast(
          t('toast.copyFailed', { message: error instanceof Error ? error.message : t('system.unknown') }),
          'error'
        )
      }
    }
  }

  return {
    showCapabilityTestDialog,
    capabilityTestChannelName,
    capabilityTestChannel,
    capabilityTestChannelId,
    capabilityTestChannelType,
    capabilityTestSourceTab,
    capabilityTestDialogRef,
    capabilityTestJobId,
    capabilityPollers,
    capabilityTestJob,
    capabilityTestRpm,
    capabilityTestPreviousJobId,
    capabilityRetryPendingUntil,
    isCapabilityChannelKind,
    capabilityPlaceholderModels,
    getPlaceholderModelsForProtocol,
    capabilityBaseProtocolOrder,
    capabilityNativeServiceTypeByProtocol,
    getCapabilityNativeServiceType,
    isCapabilityProtocol,
    buildCapabilityModels,
    buildCapabilityProtocolResult,
    toRetryingCapabilityModel,
    markCapabilityModelRetrying,
    applyCapabilityRetryPending,
    isIdleCapabilityTest,
    isActiveCapabilityTest,
    isBusyCapabilityTest,
    isPendingCapabilityTest,
    isSuccessfulCapabilityTest,
    getCapabilityAggregateState,
    buildCapabilityProgress,
    mergeCapabilityProtocolResult,
    normalizeCapabilityTests,
    buildCapabilityIdleJob,
    mergeCapabilityJob,
    getCapabilitySnapshotJobId,
    buildCapabilityJobFromSnapshot,
    collectActiveJobIds,
    isCapabilityJobTerminal,
    stopCapabilityPolling,
    stopAllCapabilityPolling,
    startCapabilityPolling,
    updateCapabilityJob,
    getCapabilityPreviousJobId,
    testChannelCapability,
    retestCapabilityModel,
    handleTestCapabilityProtocol,
    handleTestCapabilityProtocolWithModels,
    handleCancelCapabilityTest,
    handleRetryCapabilityModel,
    handleCopyToTab
  }
}

export type { CapabilityChannelKind }
