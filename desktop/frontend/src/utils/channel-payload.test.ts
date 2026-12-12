import { describe, expect, it } from 'vitest'
import { buildChannelPayload, type ChannelFormLike } from './channel-payload'

describe('buildChannelPayload', () => {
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

  describe('编辑提交语义', () => {
    const form = (overrides: Partial<ChannelFormLike> = {}): ChannelFormLike => ({
      name: 'edit-channel',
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
      apiKeys: ['sk-a', 'sk-b'],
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
      visionFallbackModel: '',
      ...overrides
    })
    const original = {
      apiKeys: ['sk-a', 'sk-b'],
      defaultCapability: { contextWindowTokens: 200000, maxOutputTokens: 32000 },
      allowUnknownContext: true
    }

    it('新建渠道仍提交空默认能力，不带 Key 基线', () => {
      const result = buildChannelPayload(form())
      expect(result.defaultCapability).toEqual({})
      expect(result.allowUnknownContext).toBe(false)
      expect(result.baseApiKeys).toBeUndefined()
    })

    it('编辑未改动默认能力时不提交，避免清掉后台写入的值', () => {
      const result = buildChannelPayload(
        form({
          defaultContextWindowTokens: 200000,
          defaultMaxOutputTokens: 32000,
          allowUnknownContext: true
        }),
        { original }
      )
      expect(result).not.toHaveProperty('defaultCapability')
      expect(result).not.toHaveProperty('allowUnknownContext')
    })

    it('编辑改动默认能力或未知上下文开关时提交新值', () => {
      const result = buildChannelPayload(
        form({
          defaultContextWindowTokens: 128000,
          defaultMaxOutputTokens: 32000,
          allowUnknownContext: false
        }),
        { original }
      )
      expect(result.defaultCapability).toEqual({ contextWindowTokens: 128000, maxOutputTokens: 32000 })
      expect(result.allowUnknownContext).toBe(false)
    })

    it('编辑时携带打开时的 Key 列表基线', () => {
      const result = buildChannelPayload(form({ apiKeys: ['sk-a', 'sk-c'] }), { original })
      expect(result.apiKeys).toEqual(['sk-a', 'sk-c'])
      expect(result.baseApiKeys).toEqual(['sk-a', 'sk-b'])
    })
  })
})
