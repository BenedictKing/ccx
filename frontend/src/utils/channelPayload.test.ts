import { describe, expect, it } from 'vitest'
import { buildChannelPayload, embeddingCapabilityRowsToRecord, type ChannelFormLike } from './channelPayload'

describe('buildChannelPayload', () => {
  it('应序列化 reasoningMapping 与渠道级 verbosity/fastMode', () => {
    const result = buildChannelPayload({
      name: '  test-channel  ',
      serviceType: 'openai',
      baseUrl: 'https://api.example.com/v1#',
      baseUrls: [],
      website: ' https://platform.openai.com ',
      insecureSkipVerify: false,
      lowQuality: false,
      injectDummyThoughtSignature: false,
      stripThoughtSignature: false,
      passbackReasoningContent: false,
      passbackThinkingBlocks: false,
      description: '  desc  ',
      apiKeys: ['sk-1', '  ', 'sk-2'],
      groupMultiplier: 0,
      rechargeRate: 1.2,
      apiKeyConfigs: [
        { key: 'sk-1', quotaGroup: 'shared' },
        { key: 'sk-2', weight: 2 }
      ],
      modelMapping: { 'gpt-5': 'gpt-5.4' },
      reasoningMapping: { 'gpt-5': 'max' },
      reasoningParamStyle: 'reasoning_effort',
      textVerbosity: 'medium',
      fastMode: true,
      customHeaders: { 'x-test': '1' },
      proxyUrl: ' http://127.0.0.1:7890 ',
      requestTimeoutMs: 15000,
      responseHeaderTimeoutMs: 90000,
      routePrefix: '',
      supportedModels: ['gpt-5'],
      autoBlacklistBalance: true,
      normalizeMetadataUserId: true,
      stripEmptyTextBlocks: false,
      normalizeSystemRoleToTopLevel: false,
      codexNativeToolPassthrough: false,
      codexToolCompat: true,
      responsesReasoningFold: true,
      stripImageGenerationTool: false,
      noVision: false,
      noVisionModels: [],
      visionFallbackModel: '',
      historicalImageTurnLimit: 3
    })

    expect(result.name).toBe('test-channel')
    expect(result.baseUrl).toBe('https://api.example.com/v1#')
    expect(result.website).toBe('https://platform.openai.com')
    expect(result.description).toBe('desc')
    expect(result.apiKeys).toEqual(['sk-1', 'sk-2'])
    expect(result.groupMultiplier).toBe(0)
    expect(result.rechargeRate).toBe(1.2)
    expect(result.apiKeyConfigs).toEqual([
      { key: 'sk-1', name: undefined, quotaGroup: 'shared', models: undefined },
      { key: 'sk-2', weight: 2, name: undefined, quotaGroup: undefined, models: undefined }
    ])
    expect(result.modelMapping).toEqual({ 'gpt-5': 'gpt-5.4' })
    expect(result.reasoningMapping).toEqual({ 'gpt-5': 'max' })
    expect(result.reasoningParamStyle).toBe('reasoning_effort')
    expect(result.textVerbosity).toBe('medium')
    expect(result.fastMode).toBe(true)
    expect(result.proxyUrl).toBe('http://127.0.0.1:7890')
    expect(result.requestTimeoutMs).toBe(15000)
    expect(result.responseHeaderTimeoutMs).toBe(90000)
    expect(result.historicalImageTurnLimit).toBe(3)
    expect(result.responsesReasoningFold).toBe(true)
  })

  it('Copilot 渠道省略 Base URL 时应写入默认上游地址', () => {
    const result = buildChannelPayload({
      name: 'copilot-channel',
      serviceType: 'copilot',
      baseUrl: '',
      baseUrls: [],
      website: '',
      insecureSkipVerify: false,
      lowQuality: false,
      injectDummyThoughtSignature: false,
      stripThoughtSignature: false,
      passbackReasoningContent: false,
      passbackThinkingBlocks: false,
      description: '',
      apiKeys: [],
      modelMapping: {},
      reasoningMapping: {},
      reasoningParamStyle: 'reasoning',
      textVerbosity: '',
      fastMode: false,
      customHeaders: {},
      proxyUrl: '',
      routePrefix: '',
      supportedModels: [],
      autoBlacklistBalance: true,
      normalizeMetadataUserId: true,
      stripEmptyTextBlocks: false,
      normalizeSystemRoleToTopLevel: false,
      codexNativeToolPassthrough: false,
      codexToolCompat: false,
      stripImageGenerationTool: false,
      noVision: false,
      noVisionModels: [],
      visionFallbackModel: ''
    })

    expect(result.baseUrl).toBe('https://api.githubcopilot.com')
    expect(result.baseUrls).toBeUndefined()
  })

  it('应将模型映射中的 combobox 对象规整为字符串', () => {
    const result = buildChannelPayload({
      name: 'mapping-object',
      serviceType: 'responses',
      baseUrl: 'https://api.example.com/v1',
      baseUrls: [],
      website: '',
      insecureSkipVerify: false,
      lowQuality: false,
      injectDummyThoughtSignature: false,
      stripThoughtSignature: false,
      passbackReasoningContent: false,
      passbackThinkingBlocks: false,
      description: '',
      apiKeys: ['sk-1'],
      modelMapping: {
        '{"title":"codex","value":"codex"}': { title: 'MiMo', value: 'mimo-v2.5-pro' }
      },
      reasoningMapping: {},
      reasoningParamStyle: 'reasoning',
      textVerbosity: '',
      fastMode: false,
      customHeaders: {},
      proxyUrl: '',
      routePrefix: '',
      supportedModels: [],
      autoBlacklistBalance: true,
      normalizeMetadataUserId: true,
      stripEmptyTextBlocks: false,
      normalizeSystemRoleToTopLevel: false,
      codexNativeToolPassthrough: false,
      codexToolCompat: true,
      stripImageGenerationTool: false,
      noVision: false,
      noVisionModels: [],
      visionFallbackModel: { title: 'MiMo', value: 'mimo-v2.5-pro' }
    })

    expect(result.modelMapping).toEqual({ codex: 'mimo-v2.5-pro' })
    expect(result.visionFallbackModel).toBe('mimo-v2.5-pro')
  })

  it('应对多个 baseUrls 去重并保留 baseUrls 输出', () => {
    const result = buildChannelPayload({
      name: 'multi',
      serviceType: 'responses',
      baseUrl: '',
      baseUrls: ['https://api.example.com/v1/', 'https://api.example.com/v1#', 'https://backup.example.com/v1'],
      website: '',
      insecureSkipVerify: false,
      lowQuality: false,
      injectDummyThoughtSignature: false,
      stripThoughtSignature: false,
      passbackReasoningContent: false,
      passbackThinkingBlocks: false,
      description: '',
      apiKeys: ['sk-1'],
      modelMapping: {},
      reasoningMapping: {},
      reasoningParamStyle: 'reasoning',
      textVerbosity: '',
      fastMode: false,
      customHeaders: {},
      proxyUrl: '',
      routePrefix: '',
      supportedModels: [],
      autoBlacklistBalance: true,
      normalizeMetadataUserId: true,
      stripEmptyTextBlocks: false,
      normalizeSystemRoleToTopLevel: false,
      codexNativeToolPassthrough: false,
      codexToolCompat: true,
      stripImageGenerationTool: false,
      noVision: false,
      noVisionModels: [],
      visionFallbackModel: ''
    })

    expect(result.baseUrl).toBe('https://api.example.com')
    expect(result.baseUrls).toEqual([
      'https://api.example.com',
      'https://api.example.com/v1#',
      'https://backup.example.com'
    ])
  })

  it('应将根域名与默认版本前缀 URL 去重为最短形式', () => {
    const result = buildChannelPayload({
      name: 'multi',
      serviceType: 'openai',
      baseUrl: '',
      baseUrls: ['https://new.timefiles.online/v1', 'https://new.timefiles.online'],
      website: '',
      insecureSkipVerify: false,
      lowQuality: false,
      injectDummyThoughtSignature: false,
      stripThoughtSignature: false,
      passbackReasoningContent: false,
      passbackThinkingBlocks: false,
      description: '',
      apiKeys: ['sk-1'],
      modelMapping: {},
      reasoningMapping: {},
      reasoningParamStyle: 'reasoning',
      textVerbosity: '',
      fastMode: false,
      customHeaders: {},
      proxyUrl: '',
      routePrefix: '',
      supportedModels: [],
      autoBlacklistBalance: true,
      normalizeMetadataUserId: true,
      stripEmptyTextBlocks: false,
      normalizeSystemRoleToTopLevel: false,
      codexNativeToolPassthrough: false,
      codexToolCompat: true,
      stripImageGenerationTool: false,
      noVision: false,
      noVisionModels: [],
      visionFallbackModel: ''
    })

    expect(result.baseUrl).toBe('https://new.timefiles.online')
    expect(result.baseUrls).toBeUndefined()
  })

  it('应保留带 # 的 URL 与普通 URL 分离', () => {
    const result = buildChannelPayload({
      name: 'multi',
      serviceType: 'openai',
      baseUrl: '',
      baseUrls: ['https://new.timefiles.online/v1', 'https://new.timefiles.online#'],
      website: '',
      insecureSkipVerify: false,
      lowQuality: false,
      injectDummyThoughtSignature: false,
      stripThoughtSignature: false,
      passbackReasoningContent: false,
      passbackThinkingBlocks: false,
      description: '',
      apiKeys: ['sk-1'],
      modelMapping: {},
      reasoningMapping: {},
      reasoningParamStyle: 'reasoning',
      textVerbosity: '',
      fastMode: false,
      customHeaders: {},
      proxyUrl: '',
      routePrefix: '',
      supportedModels: [],
      autoBlacklistBalance: true,
      normalizeMetadataUserId: true,
      stripEmptyTextBlocks: false,
      normalizeSystemRoleToTopLevel: false,
      codexNativeToolPassthrough: false,
      codexToolCompat: true,
      stripImageGenerationTool: false,
      noVision: false,
      noVisionModels: [],
      visionFallbackModel: ''
    })

    expect(result.baseUrl).toBe('https://new.timefiles.online')
    expect(result.baseUrls).toEqual(['https://new.timefiles.online', 'https://new.timefiles.online#'])
  })

  it('应为 claude 渠道保留模型级思考强度并清空 OpenAI 专属高级参数', () => {
    const result = buildChannelPayload({
      name: 'claude-channel',
      serviceType: 'claude',
      baseUrl: 'https://api.anthropic.com/v1',
      baseUrls: [],
      website: '',
      insecureSkipVerify: false,
      lowQuality: false,
      injectDummyThoughtSignature: false,
      stripThoughtSignature: false,
      passbackReasoningContent: false,
      passbackThinkingBlocks: false,
      description: '',
      apiKeys: ['sk-ant'],
      modelMapping: { opus: 'claude-3-7-sonnet' },
      reasoningMapping: { opus: 'high' },
      reasoningParamStyle: 'reasoning_effort',
      textVerbosity: 'high',
      fastMode: true,
      customHeaders: {},
      proxyUrl: '',
      routePrefix: '',
      supportedModels: ['opus'],
      autoBlacklistBalance: true,
      normalizeMetadataUserId: true,
      stripEmptyTextBlocks: false,
      normalizeSystemRoleToTopLevel: false,
      codexNativeToolPassthrough: false,
      codexToolCompat: true,
      stripImageGenerationTool: false,
      noVision: false,
      noVisionModels: [],
      visionFallbackModel: ''
    })

    expect(result.modelMapping).toEqual({ opus: 'claude-3-7-sonnet' })
    expect(result.reasoningMapping).toEqual({ opus: 'high' })
    expect(result.reasoningParamStyle).toBe('reasoning')
    expect(result.textVerbosity).toBe('')
    expect(result.fastMode).toBe(false)
  })

  it('应携带 autoBlacklistBalance 开关', () => {
    const result = buildChannelPayload({
      name: 'balance-guard',
      serviceType: 'responses',
      baseUrl: 'https://api.example.com/v1',
      baseUrls: [],
      website: '',
      insecureSkipVerify: false,
      lowQuality: false,
      injectDummyThoughtSignature: false,
      stripThoughtSignature: false,
      passbackReasoningContent: false,
      passbackThinkingBlocks: false,
      description: '',
      apiKeys: ['sk-1'],
      modelMapping: {},
      reasoningMapping: {},
      reasoningParamStyle: 'reasoning',
      textVerbosity: '',
      fastMode: false,
      customHeaders: {},
      proxyUrl: '',
      routePrefix: '',
      supportedModels: [],
      autoBlacklistBalance: false,
      circuitBreakerDisabled: true,
      normalizeMetadataUserId: true,
      stripEmptyTextBlocks: false,
      normalizeSystemRoleToTopLevel: false,
      codexNativeToolPassthrough: false,
      codexToolCompat: true,
      stripImageGenerationTool: false,
      noVision: false,
      noVisionModels: [],
      visionFallbackModel: ''
    })

    expect(result.autoBlacklistBalance).toBe(false)
    expect(result.circuitBreakerDisabled).toBe(true)
  })

  it('应仅在 Claude 协议保留 normalizeMetadataUserId 开关', () => {
    const form = {
      name: 'metadata-guard',
      serviceType: 'responses',
      baseUrl: 'https://api.example.com/v1',
      baseUrls: [],
      website: '',
      insecureSkipVerify: false,
      lowQuality: false,
      injectDummyThoughtSignature: false,
      stripThoughtSignature: false,
      passbackReasoningContent: false,
      passbackThinkingBlocks: false,
      description: '',
      apiKeys: ['sk-1'],
      modelMapping: {},
      reasoningMapping: {},
      reasoningParamStyle: 'reasoning',
      textVerbosity: '',
      fastMode: false,
      customHeaders: {},
      proxyUrl: '',
      routePrefix: '',
      supportedModels: [],
      autoBlacklistBalance: true,
      normalizeMetadataUserId: true,
      stripEmptyTextBlocks: false,
      normalizeSystemRoleToTopLevel: false,
      codexNativeToolPassthrough: false,
      codexToolCompat: true,
      stripImageGenerationTool: false,
      noVision: false,
      noVisionModels: [],
      visionFallbackModel: ''
    } satisfies Parameters<typeof buildChannelPayload>[0]

    const responsesResult = buildChannelPayload(form, { channelType: 'responses' })
    const messagesResult = buildChannelPayload({ ...form, serviceType: 'claude' }, { channelType: 'messages' })

    expect(responsesResult.normalizeMetadataUserId).toBe(false)
    expect(messagesResult.normalizeMetadataUserId).toBe(true)
  })

  it('应携带 stripBillingHeader 开关', () => {
    const result = buildChannelPayload({
      name: 'claude-cch-strip',
      serviceType: 'claude',
      baseUrl: 'https://api.example.com/v1',
      baseUrls: [],
      website: '',
      insecureSkipVerify: false,
      lowQuality: false,
      injectDummyThoughtSignature: false,
      stripThoughtSignature: false,
      passbackReasoningContent: false,
      passbackThinkingBlocks: false,
      description: '',
      apiKeys: ['sk-1'],
      modelMapping: {},
      reasoningMapping: {},
      reasoningParamStyle: 'reasoning',
      textVerbosity: '',
      fastMode: false,
      customHeaders: {},
      proxyUrl: '',
      routePrefix: '',
      supportedModels: [],
      autoBlacklistBalance: true,
      normalizeMetadataUserId: true,
      stripBillingHeader: true,
      stripEmptyTextBlocks: false,
      normalizeSystemRoleToTopLevel: false,
      codexNativeToolPassthrough: false,
      codexToolCompat: true,
      stripImageGenerationTool: false,
      noVision: false,
      noVisionModels: [],
      visionFallbackModel: ''
    })

    expect(result.stripBillingHeader).toBe(true)
  })

  it('应携带 stripEmptyTextBlocks 开关', () => {
    const result = buildChannelPayload({
      name: 'claude-strict-upstream',
      serviceType: 'claude',
      baseUrl: 'https://api.example.com/v1',
      baseUrls: [],
      website: '',
      insecureSkipVerify: false,
      lowQuality: false,
      injectDummyThoughtSignature: false,
      stripThoughtSignature: false,
      passbackReasoningContent: false,
      passbackThinkingBlocks: false,
      description: '',
      apiKeys: ['sk-1'],
      modelMapping: {},
      reasoningMapping: {},
      reasoningParamStyle: 'reasoning',
      textVerbosity: '',
      fastMode: false,
      customHeaders: {},
      proxyUrl: '',
      routePrefix: '',
      supportedModels: [],
      autoBlacklistBalance: true,
      normalizeMetadataUserId: true,
      stripEmptyTextBlocks: true,
      normalizeSystemRoleToTopLevel: false,
      codexNativeToolPassthrough: false,
      codexToolCompat: true,
      stripImageGenerationTool: false,
      noVision: false,
      noVisionModels: [],
      visionFallbackModel: ''
    })

    expect(result.stripEmptyTextBlocks).toBe(true)
  })

  it('应携带 passbackThinkingBlocks 开关', () => {
    const result = buildChannelPayload({
      name: 'claude-thinking-passback',
      serviceType: 'claude',
      baseUrl: 'https://api.example.com/v1',
      baseUrls: [],
      website: '',
      insecureSkipVerify: false,
      lowQuality: false,
      injectDummyThoughtSignature: false,
      stripThoughtSignature: false,
      passbackReasoningContent: false,
      passbackThinkingBlocks: true,
      description: '',
      apiKeys: ['sk-1'],
      modelMapping: {},
      reasoningMapping: {},
      reasoningParamStyle: 'reasoning',
      textVerbosity: '',
      fastMode: false,
      customHeaders: {},
      proxyUrl: '',
      routePrefix: '',
      supportedModels: [],
      autoBlacklistBalance: true,
      normalizeMetadataUserId: true,
      stripEmptyTextBlocks: false,
      normalizeSystemRoleToTopLevel: false,
      codexNativeToolPassthrough: false,
      codexToolCompat: true,
      stripImageGenerationTool: false,
      noVision: false,
      noVisionModels: [],
      visionFallbackModel: ''
    })

    expect(result.passbackThinkingBlocks).toBe(true)
  })

  it('应携带 normalizeSystemRoleToTopLevel 开关', () => {
    const result = buildChannelPayload({
      name: 'claude-system-normalize',
      serviceType: 'claude',
      baseUrl: 'https://api.example.com/v1',
      baseUrls: [],
      website: '',
      insecureSkipVerify: false,
      lowQuality: false,
      injectDummyThoughtSignature: false,
      stripThoughtSignature: false,
      passbackReasoningContent: false,
      passbackThinkingBlocks: false,
      description: '',
      apiKeys: ['sk-1'],
      modelMapping: {},
      reasoningMapping: {},
      reasoningParamStyle: 'reasoning',
      textVerbosity: '',
      fastMode: false,
      customHeaders: {},
      proxyUrl: '',
      routePrefix: '',
      supportedModels: [],
      autoBlacklistBalance: true,
      normalizeMetadataUserId: true,
      stripEmptyTextBlocks: false,
      normalizeSystemRoleToTopLevel: true,
      codexNativeToolPassthrough: false,
      codexToolCompat: true,
      stripImageGenerationTool: false,
      noVision: false,
      noVisionModels: [],
      visionFallbackModel: ''
    })

    expect(result.normalizeSystemRoleToTopLevel).toBe(true)
  })

  it('应携带 normalizeNonstandardChatRoles 开关', () => {
    const result = buildChannelPayload({
      name: 'chat-role-guard',
      serviceType: 'openai',
      baseUrl: 'https://api.example.com/v1',
      baseUrls: [],
      website: '',
      insecureSkipVerify: false,
      lowQuality: false,
      injectDummyThoughtSignature: false,
      stripThoughtSignature: false,
      passbackReasoningContent: false,
      passbackThinkingBlocks: false,
      description: '',
      apiKeys: ['sk-1'],
      modelMapping: {},
      reasoningMapping: {},
      reasoningParamStyle: 'reasoning',
      textVerbosity: '',
      fastMode: false,
      customHeaders: {},
      proxyUrl: '',
      routePrefix: '',
      supportedModels: [],
      autoBlacklistBalance: true,
      normalizeMetadataUserId: true,
      stripEmptyTextBlocks: false,
      normalizeSystemRoleToTopLevel: false,
      codexNativeToolPassthrough: false,
      codexToolCompat: true,
      stripImageGenerationTool: false,
      normalizeNonstandardChatRoles: true,
      noVision: false,
      noVisionModels: [],
      visionFallbackModel: ''
    })

    expect(result.normalizeNonstandardChatRoles).toBe(true)
  })

  it('空请求超时不写入 payload，继承全局配置', () => {
    const result = buildChannelPayload({
      name: 'inherit-timeout',
      serviceType: 'openai',
      baseUrl: 'https://api.example.com/v1',
      baseUrls: [],
      website: '',
      insecureSkipVerify: false,
      lowQuality: false,
      injectDummyThoughtSignature: false,
      stripThoughtSignature: false,
      passbackReasoningContent: false,
      passbackThinkingBlocks: false,
      description: '',
      apiKeys: ['sk-1'],
      modelMapping: {},
      reasoningMapping: {},
      reasoningParamStyle: 'reasoning',
      textVerbosity: '',
      fastMode: false,
      customHeaders: {},
      proxyUrl: '',
      requestTimeoutMs: null,
      responseHeaderTimeoutMs: null,
      routePrefix: '',
      supportedModels: [],
      autoBlacklistBalance: true,
      normalizeMetadataUserId: true,
      stripEmptyTextBlocks: false,
      normalizeSystemRoleToTopLevel: false,
      codexNativeToolPassthrough: false,
      codexToolCompat: true,
      stripImageGenerationTool: false,
      noVision: false,
      noVisionModels: [],
      visionFallbackModel: ''
    })

    expect(result.requestTimeoutMs).toBeUndefined()
    expect(result.responseHeaderTimeoutMs).toBeUndefined()
  })

  it('超出上限的请求生命周期超时不写入 payload', () => {
    const result = buildChannelPayload({
      name: 'invalid-timeout',
      serviceType: 'openai',
      baseUrl: 'https://api.example.com/v1',
      baseUrls: [],
      website: '',
      insecureSkipVerify: false,
      lowQuality: false,
      injectDummyThoughtSignature: false,
      stripThoughtSignature: false,
      passbackReasoningContent: false,
      passbackThinkingBlocks: false,
      description: '',
      apiKeys: ['sk-1'],
      modelMapping: {},
      reasoningMapping: {},
      reasoningParamStyle: 'reasoning',
      textVerbosity: '',
      fastMode: false,
      customHeaders: {},
      proxyUrl: '',
      requestTimeoutMs: 301000,
      responseHeaderTimeoutMs: 301000,
      routePrefix: '',
      supportedModels: [],
      autoBlacklistBalance: true,
      normalizeMetadataUserId: true,
      stripEmptyTextBlocks: false,
      normalizeSystemRoleToTopLevel: false,
      codexNativeToolPassthrough: false,
      codexToolCompat: true,
      stripImageGenerationTool: false,
      noVision: false,
      noVisionModels: [],
      visionFallbackModel: ''
    })

    expect(result.requestTimeoutMs).toBeUndefined()
    expect(result.responseHeaderTimeoutMs).toBeUndefined()
  })

  it('应清洗 modelMapping 中的对象值为字符串', () => {
    const result = buildChannelPayload({
      name: 'test',
      serviceType: 'claude',
      baseUrl: 'https://api.example.com',
      baseUrls: [],
      website: '',
      insecureSkipVerify: false,
      lowQuality: false,
      injectDummyThoughtSignature: false,
      stripThoughtSignature: false,
      passbackReasoningContent: false,
      passbackThinkingBlocks: false,
      description: '',
      apiKeys: ['sk-1'],
      // v-combobox 选中下拉后可能产生对象值
      modelMapping: {
        fable: 'claude-3-5-sonnet',
        haiku: { title: 'claude-3-5-haiku', value: 'claude-3-5-haiku' }
      },
      reasoningMapping: {},
      reasoningParamStyle: 'reasoning',
      textVerbosity: '',
      fastMode: false,
      customHeaders: {},
      proxyUrl: '',
      routePrefix: '',
      supportedModels: [],
      autoBlacklistBalance: true,
      normalizeMetadataUserId: true,
      stripEmptyTextBlocks: false,
      normalizeSystemRoleToTopLevel: false,
      codexNativeToolPassthrough: false,
      codexToolCompat: false,
      stripImageGenerationTool: false,
      noVision: false,
      noVisionModels: [],
      visionFallbackModel: ''
    })

    // 确保所有 modelMapping 值都是字符串
    expect(result.modelMapping).toEqual({
      fable: 'claude-3-5-sonnet',
      haiku: 'claude-3-5-haiku'
    })
    expect(result.modelMapping).toBeDefined()
    expect(typeof result.modelMapping!.fable).toBe('string')
    expect(typeof result.modelMapping!.haiku).toBe('string')
  })

  it('应为 Vectors 渠道序列化 embeddingCapabilities', () => {
    const result = buildChannelPayload(
      {
        name: 'vectors-channel',
        serviceType: 'openai',
        baseUrl: 'https://api.example.com/v1',
        baseUrls: [],
        website: '',
        insecureSkipVerify: false,
        lowQuality: false,
        injectDummyThoughtSignature: false,
        stripThoughtSignature: false,
        passbackReasoningContent: false,
        passbackThinkingBlocks: false,
        description: '',
        apiKeys: ['sk-1'],
        modelMapping: { 'embed-public': 'embedding-model-a' },
        embeddingCapabilityRows: [
          {
            id: 1,
            model: 'embedding-model-a',
            embeddingSpaceId: 'shared-space',
            dimensions: 1536,
            supportedDimensionsText: '1024, 1536, 1024',
            normalized: 'false'
          }
        ],
        reasoningMapping: {},
        reasoningParamStyle: 'reasoning',
        textVerbosity: '',
        fastMode: false,
        customHeaders: {},
        proxyUrl: '',
        routePrefix: '',
        supportedModels: ['embed-public'],
        autoBlacklistBalance: true,
        normalizeMetadataUserId: true,
        stripEmptyTextBlocks: false,
        normalizeSystemRoleToTopLevel: false,
        codexNativeToolPassthrough: false,
        codexToolCompat: false,
        stripImageGenerationTool: false,
        noVision: false,
        noVisionModels: [],
        visionFallbackModel: ''
      },
      { channelType: 'vectors' }
    )

    expect(result.embeddingCapabilities).toEqual({
      'embedding-model-a': {
        embeddingSpaceId: 'shared-space',
        dimensions: 1536,
        supportedDimensions: [1024, 1536],
        normalized: false
      }
    })
  })

  it('非 Vectors 渠道不应写出 embeddingCapabilities', () => {
    const result = buildChannelPayload(
      {
        name: 'chat-channel',
        serviceType: 'openai',
        baseUrl: 'https://api.example.com/v1',
        baseUrls: [],
        website: '',
        insecureSkipVerify: false,
        lowQuality: false,
        injectDummyThoughtSignature: false,
        stripThoughtSignature: false,
        passbackReasoningContent: false,
        passbackThinkingBlocks: false,
        description: '',
        apiKeys: ['sk-1'],
        modelMapping: {},
        embeddingCapabilityRows: [
          {
            id: 1,
            model: 'embedding-model-a',
            embeddingSpaceId: 'shared-space',
            dimensions: 1536,
            supportedDimensionsText: '',
            normalized: 'true'
          }
        ],
        reasoningMapping: {},
        reasoningParamStyle: 'reasoning',
        textVerbosity: '',
        fastMode: false,
        customHeaders: {},
        proxyUrl: '',
        routePrefix: '',
        supportedModels: [],
        autoBlacklistBalance: true,
        normalizeMetadataUserId: true,
        stripEmptyTextBlocks: false,
        normalizeSystemRoleToTopLevel: false,
        codexNativeToolPassthrough: false,
        codexToolCompat: false,
        stripImageGenerationTool: false,
        noVision: false,
        noVisionModels: [],
        visionFallbackModel: ''
      },
      { channelType: 'chat' }
    )

    expect(result.embeddingCapabilities).toBeUndefined()
  })

  it('应跳过只有模型名的空白 Embedding 兼容性行', () => {
    const result = buildChannelPayload(
      {
        name: 'vectors-channel',
        serviceType: 'openai',
        baseUrl: 'https://api.example.com/v1',
        baseUrls: [],
        website: '',
        insecureSkipVerify: false,
        lowQuality: false,
        injectDummyThoughtSignature: false,
        stripThoughtSignature: false,
        passbackReasoningContent: false,
        passbackThinkingBlocks: false,
        description: '',
        apiKeys: ['sk-1'],
        modelMapping: { 'embed-public': 'embedding-model-a' },
        embeddingCapabilityRows: [
          {
            id: 1,
            model: 'embedding-model-a',
            embeddingSpaceId: '',
            dimensions: null,
            supportedDimensionsText: '',
            normalized: ''
          }
        ],
        reasoningMapping: {},
        reasoningParamStyle: 'reasoning',
        textVerbosity: '',
        fastMode: false,
        customHeaders: {},
        proxyUrl: '',
        routePrefix: '',
        supportedModels: ['embed-public'],
        autoBlacklistBalance: true,
        normalizeMetadataUserId: true,
        stripEmptyTextBlocks: false,
        normalizeSystemRoleToTopLevel: false,
        codexNativeToolPassthrough: false,
        codexToolCompat: false,
        stripImageGenerationTool: false,
        noVision: false,
        noVisionModels: [],
        visionFallbackModel: ''
      },
      { channelType: 'vectors' }
    )

    expect(result.embeddingCapabilities).toEqual({})
  })

  it('应保留仅填写 normalized=false 的 Embedding 兼容性行', () => {
    expect(
      embeddingCapabilityRowsToRecord([
        {
          id: 1,
          model: 'embedding-model-a',
          embeddingSpaceId: '',
          dimensions: null,
          supportedDimensionsText: '',
          normalized: 'false'
        }
      ])
    ).toEqual({
      'embedding-model-a': {
        normalized: false
      }
    })
  })

  it('应拒绝非法 Embedding 兼容性行', () => {
    expect(
      embeddingCapabilityRowsToRecord([
        {
          id: 1,
          model: 'embedding-model-a',
          embeddingSpaceId: '',
          dimensions: 0,
          supportedDimensionsText: '',
          normalized: ''
        }
      ])
    ).toBeNull()

    expect(
      embeddingCapabilityRowsToRecord([
        {
          id: 2,
          model: '',
          embeddingSpaceId: 'space',
          dimensions: null,
          supportedDimensionsText: '',
          normalized: ''
        }
      ])
    ).toBeNull()
  })
})

describe('buildChannelPayload 编辑提交语义（默认能力与 Key 基线）', () => {
  const form = (overrides: Partial<ChannelFormLike> = {}): ChannelFormLike => ({
    name: 'edit',
    serviceType: 'openai',
    baseUrl: 'https://example.test',
    baseUrls: [],
    website: '',
    insecureSkipVerify: false,
    lowQuality: false,
    injectDummyThoughtSignature: false,
    stripThoughtSignature: false,
    passbackReasoningContent: false,
    passbackThinkingBlocks: false,
    description: '',
    apiKeys: ['a', 'b'],
    modelMapping: {},
    reasoningMapping: {},
    reasoningParamStyle: 'reasoning',
    textVerbosity: '',
    fastMode: false,
    customHeaders: {},
    proxyUrl: '',
    routePrefix: '',
    supportedModels: [],
    autoBlacklistBalance: true,
    normalizeMetadataUserId: false,
    stripEmptyTextBlocks: false,
    normalizeSystemRoleToTopLevel: false,
    codexNativeToolPassthrough: false,
    codexToolCompat: false,
    noVision: false,
    noVisionModels: [],
    visionFallbackModel: '',
    ...overrides
  })
  const original = {
    apiKeys: ['a', 'b'],
    defaultCapability: { contextWindowTokens: 200000, maxOutputTokens: 8192 },
    allowUnknownContext: true
  }
  const loaded = (overrides: Partial<ChannelFormLike> = {}) =>
    form({
      defaultContextWindowTokens: 200000,
      defaultMaxOutputTokens: 8192,
      allowUnknownContext: true,
      ...overrides
    })

  it('新建渠道仍写表单默认能力空对象与未知上下文开关', () => {
    const payload = buildChannelPayload(form(), { channelType: 'messages' })
    expect(payload.defaultCapability).toEqual({})
    expect(payload.allowUnknownContext).toBe(false)
    expect('baseApiKeys' in payload).toBe(false)
  })

  it('打开编辑不改默认能力时，两项都不提交，后台写入的渠道默认能力不会被清空', () => {
    const payload = buildChannelPayload(loaded(), { channelType: 'messages', original })
    expect('defaultCapability' in payload).toBe(false)
    expect('allowUnknownContext' in payload).toBe(false)
  })

  it('只提交用户实际改动的项：默认能力或未知上下文单独变化', () => {
    const capabilityOnly = buildChannelPayload(loaded({ defaultContextWindowTokens: 128000 }), { original })
    expect(capabilityOnly.defaultCapability).toEqual({ contextWindowTokens: 128000, maxOutputTokens: 8192 })
    expect('allowUnknownContext' in capabilityOnly).toBe(false)

    const unknownOnly = buildChannelPayload(loaded({ allowUnknownContext: false }), { original })
    expect('defaultCapability' in unknownOnly).toBe(false)
    expect(unknownOnly.allowUnknownContext).toBe(false)
  })

  it('原渠道未设置默认能力时，空表单同样视为未改动', () => {
    const payload = buildChannelPayload(form({ allowUnknownContext: false }), {
      original: { apiKeys: ['a'], allowUnknownContext: undefined }
    })
    expect('defaultCapability' in payload).toBe(false)
    expect('allowUnknownContext' in payload).toBe(false)
  })

  it('编辑提交携带打开时的 Key 基线，且不共享原数组引用', () => {
    const payload = buildChannelPayload(form({ apiKeys: ['a', 'new-key'] }), { channelType: 'messages', original })
    expect(payload.baseApiKeys).toEqual(['a', 'b'])
    expect(payload.apiKeys).toEqual(['a', 'new-key'])
    payload.baseApiKeys?.push('mutated')
    expect(original.apiKeys).toEqual(['a', 'b'])
  })
})
