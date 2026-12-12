import { computed, reactive, ref } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import { useEditChannelPresets } from './useEditChannelPresets'

type Options = Parameters<typeof useEditChannelPresets>[0]
const claudeSources = ['fable', 'haiku', 'opus', 'sonnet']
const codexSources = ['astra', 'codex-auto-review', 'luna', 'sol', 'terra']

function makeForm(serviceType: Options['form']['serviceType']): Options['form'] {
  return reactive({
    serviceType,
    fastMode: false,
    textVerbosity: '',
    passbackReasoningContent: false,
    passbackThinkingBlocks: false,
    stripEmptyTextBlocks: false,
    normalizeSystemRoleToTopLevel: false,
    normalizeMetadataUserId: false,
    stripBillingHeader: false,
    stripImageGenerationTool: false,
    noVision: false,
    noVisionModels: [],
    visionFallbackModel: '',
    visionFallbackReasoningEffort: '',
    modelMapping: {},
    reasoningMapping: {},
    reasoningParamStyle: 'reasoning',
    codexNativeToolPassthrough: false,
    codexToolCompat: false,
    stripCodexClientTools: false,
    normalizeNonstandardChatRoles: false,
    authHeader: 'auto'
  })
}

describe('网关一键预设', () => {
  for (const channelType of ['messages', 'responses'] as const) {
    for (const serviceType of ['openai', 'claude'] as const) {
      it.each([
        ['deepseek', 'deepseek-flash'],
        ['kimi', 'kimi-k3.1-pro'],
        ['glm', 'glm-5.4'],
        ['minimax', 'MiniMax-M4']
      ])(`${channelType}/${serviceType} 按入口选择 %s 源模型类别`, (provider, target) => {
        const form = makeForm(serviceType)
        const sync = vi.fn()
        if (provider === 'minimax') {
          form.noVision = true
          form.noVisionModels = ['MiniMax-M3']
          form.visionFallbackModel = 'MiniMax-M2.7'
        }
        useEditChannelPresets({
          form,
          channelType: computed(() => channelType),
          supportsOpenAIAdvancedOptions: computed(() => serviceType === 'openai'),
          syncModelMappingRowsFromForm: sync
        }).applyPreset(provider)
        expect(Object.keys(form.modelMapping).sort()).toEqual(
          channelType === 'responses' ? codexSources : claudeSources
        )
        if (provider === 'glm') {
          expect(form.modelMapping).toEqual(
            channelType === 'responses'
              ? {
                  astra: 'glm-5.4',
                  'codex-auto-review': 'glm-5.3-flash',
                  luna: 'glm-5.3-flash',
                  sol: 'glm-5.4',
                  terra: 'glm-5.3-flash'
                }
              : {
                  fable: 'glm-5.4',
                  haiku: 'glm-5.3-flash',
                  opus: 'glm-5.4',
                  sonnet: 'glm-5.3-flash'
                }
          )
        } else if (provider === 'kimi' && channelType === 'messages') {
          expect(form.modelMapping).toEqual({
            fable: 'k3.1-pro',
            haiku: 'kimi-for-coding',
            opus: 'k3.1-pro',
            sonnet: 'kimi-for-coding'
          })
        } else if (provider === 'minimax') {
          expect(form.modelMapping).toEqual(
            channelType === 'responses'
              ? {
                  astra: 'MiniMax-M4',
                  'codex-auto-review': 'MiniMax-M3.1-Flash',
                  luna: 'MiniMax-M3.1-Flash',
                  sol: 'MiniMax-M4',
                  terra: 'MiniMax-M3.1-Flash'
                }
              : {
                  fable: 'MiniMax-M4',
                  haiku: 'MiniMax-M3.1-Flash',
                  opus: 'MiniMax-M4',
                  sonnet: 'MiniMax-M3.1-Flash'
                }
          )
        } else {
          expect(Object.values(form.modelMapping)).toEqual(Array(channelType === 'responses' ? 5 : 4).fill(target))
        }
        if (provider === 'minimax') {
          expect(form.reasoningMapping).toEqual(
            channelType === 'responses'
              ? {
                  astra: 'max',
                  'codex-auto-review': 'high',
                  luna: 'medium',
                  sol: 'xhigh',
                  terra: 'high'
                }
              : {
                  fable: 'max',
                  haiku: 'medium',
                  opus: 'xhigh',
                  sonnet: 'high'
                }
          )
        } else if (channelType === 'messages') {
          const expected =
            provider === 'glm'
              ? { fable: 'max', haiku: 'high', opus: 'high', sonnet: 'max' }
              : provider === 'kimi'
                ? { fable: 'max', haiku: 'high', opus: 'high', sonnet: 'max' }
                : { fable: 'max', haiku: 'high', opus: 'high', sonnet: 'high' }
          expect(form.reasoningMapping).toEqual(expected)
        } else {
          expect(form.reasoningMapping).toEqual({
            astra: 'max',
            'codex-auto-review': provider === 'glm' ? 'max' : 'high',
            luna: provider === 'deepseek' || provider === 'glm' ? 'high' : 'low',
            sol: 'high',
            terra: provider === 'glm' ? 'max' : 'high'
          })
        }
        expect(form.serviceType).toBe(serviceType)
        expect(form.noVision).toBe(false)
        if (provider === 'minimax') {
          expect(form.noVisionModels).toEqual([])
          expect(form.visionFallbackModel).toBe('')
        }
        if (provider !== 'deepseek') expect(form.reasoningParamStyle).toBe('reasoning_effort')
        expect(sync).toHaveBeenCalledOnce()
      })
    }
  }

  for (const serviceType of ['openai', 'claude'] as const) {
    it.each(['deepseek', 'mimo', 'glm', 'kimi'])(`${serviceType} %s 的 Responses 对齐 Messages 角色`, provider => {
      const channelType = ref<'messages' | 'responses'>('messages')
      const form = makeForm(serviceType)
      const presets = useEditChannelPresets({
        form,
        channelType: computed(() => channelType.value),
        supportsOpenAIAdvancedOptions: computed(() => serviceType === 'openai'),
        syncModelMappingRowsFromForm: vi.fn()
      })

      presets.applyPreset(provider)
      const opusEffort = form.reasoningMapping.opus
      const sonnetModel = form.modelMapping.sonnet
      const responseSonnetModel = provider === 'kimi' ? 'kimi-k3.1-pro' : sonnetModel
      const sonnetEffort = form.reasoningMapping.sonnet
      // Kimi Responses 统一映射 kimi-k3.1-pro 并保留 high，不套用 Messages 的 Sonnet=max 例外。
      const responseSonnetEffort = provider === 'kimi' ? 'high' : sonnetEffort
      channelType.value = 'responses'
      presets.applyPreset(provider)

      expect(form.reasoningMapping.sol).toBe(opusEffort)
      expect(form.reasoningMapping.sol).toBe('high')
      expect(form.modelMapping['codex-auto-review']).toBe(responseSonnetModel)
      expect(form.modelMapping.terra).toBe(responseSonnetModel)
      expect(form.reasoningMapping['codex-auto-review']).toBe(responseSonnetEffort)
      expect(form.reasoningMapping.terra).toBe(responseSonnetEffort)
    })
  }
})
