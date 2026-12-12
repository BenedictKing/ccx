import { computed, reactive, ref } from 'vue'
import { describe, expect, it } from 'vitest'
import { useChannelEditPresets } from './useChannelEditPresets'
import type { ModelMappingRow } from './useChannelModelMapping'

type Options = Parameters<typeof useChannelEditPresets>[0]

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
    visionFallbackModel: '',
    visionFallbackReasoningEffort: '',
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
        const rows = ref<ModelMappingRow[]>([])
        let id = 0
        if (provider === 'minimax') {
          form.noVision = true
          form.visionFallbackModel = 'MiniMax-M2.7'
        }
        useChannelEditPresets({
          form,
          channelType: () => channelType,
          modelMappingRows: rows,
          nextRowId: () => ++id,
          supportsOpenAIAdvanced: computed(() => serviceType === 'openai')
        }).applyPreset(provider)
        const sources =
          channelType === 'responses'
            ? ['astra', 'codex-auto-review', 'luna', 'sol', 'terra']
            : ['fable', 'haiku', 'opus', 'sonnet']
        expect(rows.value.map(row => row.source).sort()).toEqual(sources)
        if (provider === 'glm') {
          expect(Object.fromEntries(rows.value.map(row => [row.source, row.target]))).toEqual(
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
          expect(Object.fromEntries(rows.value.map(row => [row.source, row.target]))).toEqual({
            fable: 'k3.1-pro',
            haiku: 'kimi-for-coding',
            opus: 'k3.1-pro',
            sonnet: 'kimi-for-coding'
          })
        } else if (provider === 'minimax') {
          expect(Object.fromEntries(rows.value.map(row => [row.source, row.target]))).toEqual(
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
          expect(rows.value.every(row => row.target === target)).toBe(true)
        }
        if (provider === 'minimax') {
          expect(Object.fromEntries(rows.value.map(row => [row.source, row.reasoning]))).toEqual(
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
          expect(Object.fromEntries(rows.value.map(row => [row.source, row.reasoning]))).toEqual(expected)
        } else {
          expect(Object.fromEntries(rows.value.map(row => [row.source, row.reasoning]))).toEqual({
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
          expect(rows.value.every(row => !row.noVision)).toBe(true)
          expect(form.visionFallbackModel).toBe('')
        }
        if (provider !== 'deepseek') expect(form.reasoningParamStyle).toBe('reasoning_effort')
      })
    }
  }

  for (const serviceType of ['openai', 'claude'] as const) {
    it.each(['deepseek', 'mimo', 'glm', 'kimi'])(`${serviceType} %s 的 Responses 对齐 Messages 角色`, provider => {
      let channelType: 'messages' | 'responses' = 'messages'
      const form = makeForm(serviceType)
      const rows = ref<ModelMappingRow[]>([])
      let id = 0
      const presets = useChannelEditPresets({
        form,
        channelType: () => channelType,
        modelMappingRows: rows,
        nextRowId: () => ++id,
        supportsOpenAIAdvanced: computed(() => serviceType === 'openai')
      })
      const reasoningOf = (source: string) => rows.value.find(row => row.source === source)?.reasoning

      presets.applyPreset(provider)
      const opusEffort = reasoningOf('opus')
      const sonnetModel = rows.value.find(row => row.source === 'sonnet')?.target
      const responseSonnetModel = provider === 'kimi' ? 'kimi-k3.1-pro' : sonnetModel
      const sonnetEffort = reasoningOf('sonnet')
      // Kimi Responses 统一映射 kimi-k3.1-pro 并保留 high，不套用 Messages 的 Sonnet=max 例外。
      const responseSonnetEffort = provider === 'kimi' ? 'high' : sonnetEffort
      channelType = 'responses'
      presets.applyPreset(provider)

      expect(reasoningOf('sol')).toBe(opusEffort)
      expect(reasoningOf('sol')).toBe('high')
      expect(rows.value.find(row => row.source === 'codex-auto-review')?.target).toBe(responseSonnetModel)
      expect(rows.value.find(row => row.source === 'terra')?.target).toBe(responseSonnetModel)
      expect(reasoningOf('codex-auto-review')).toBe(responseSonnetEffort)
      expect(reasoningOf('terra')).toBe(responseSonnetEffort)
    })
  }
})
