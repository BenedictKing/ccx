import { computed, reactive } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import { ApiError, ApiService, type Channel } from '../services/api'
import type { APIKeyConfig } from '../services/api-types'
import { useDisabledApiKeys } from './useDisabledApiKeys'

type ChannelType = 'messages' | 'chat' | 'responses' | 'gemini' | 'images' | 'vectors'

function createState(channelType: ChannelType = 'chat', channelUid: string | null = 'channel-7') {
  const form = reactive<{ apiKeys: string[]; apiKeyConfigs?: APIKeyConfig[] }>({
    apiKeys: ['sk-test'],
    apiKeyConfigs: [{ key: 'sk-test', weight: 2 }]
  })
  const apiService = {
    setApiKeySuspended: vi.fn().mockResolvedValue(undefined),
    removeChannelApiKey: vi.fn().mockResolvedValue(undefined),
    restoreChannelApiKey: vi.fn().mockResolvedValue(undefined),
    restoreChannelApiKeyModel: vi.fn().mockResolvedValue(undefined),
    updateGroupModelRestriction: vi.fn().mockResolvedValue({ success: true })
  } as unknown as ApiService
  const emitError = vi.fn()
  const onChannelConflict = vi.fn()
  const state = useDisabledApiKeys({
    apiService,
    channel: computed(
      () =>
        ({
          index: 7,
          channelUid: channelUid ?? undefined,
          disabledApiKeys: [{ key: 'sk-blocked', reason: 'invalid', message: '', disabledAt: '' }],
          disabledGroupModels: [{ quotaGroup: 'vip', model: 'Model-A', disabledAt: '' }]
        }) as Channel
    ),
    channelType: computed(() => channelType),
    emitError,
    onChannelConflict,
    form
  })
  return { apiService, form, state, emitError, onChannelConflict }
}

describe('useDisabledApiKeys 暂停与恢复', () => {
  it('暂停调用当前协议端点并保留其他 Key 配置', async () => {
    const { apiService, form, state } = createState()

    await state.suspendKey('sk-test')

    expect(apiService.setApiKeySuspended).toHaveBeenCalledWith('chat', 7, 'sk-test', true, 'channel-7')
    expect(form.apiKeys).toEqual(['sk-test'])
    expect(form.apiKeyConfigs?.[0]).toMatchObject({
      key: 'sk-test',
      enabled: false,
      weight: 2
    })
    expect(state.suspendingKey.value).toBe('')
  })

  it('恢复清除 enabled 限制', async () => {
    const { apiService, form, state } = createState('messages')
    form.apiKeyConfigs = [{ key: 'sk-test', enabled: false, name: 'primary' }]

    await state.resumeKey('sk-test')

    expect(apiService.setApiKeySuspended).toHaveBeenCalledWith('messages', 7, 'sk-test', false, 'channel-7')
    expect(form.apiKeyConfigs?.[0].enabled).toBeUndefined()
    expect(form.apiKeyConfigs?.[0].name).toBe('primary')
  })

  it('没有附加配置的 Key 也能暂停', async () => {
    const { form, state } = createState()
    form.apiKeyConfigs = undefined

    await state.suspendKey('sk-test')

    expect(form.apiKeyConfigs).toEqual([{ key: 'sk-test', enabled: false }])
  })

  it.each(['messages', 'chat', 'responses', 'gemini', 'images', 'vectors'] as const)(
    '%s permanently removes a disabled key from the list through the shared client',
    async channelType => {
      const { apiService, state } = createState(channelType)

      await state.removeDisabledKey('sk-blocked')

      expect(apiService.removeChannelApiKey).toHaveBeenCalledWith(channelType, 7, 'sk-blocked', 'channel-7')
      expect(state.visibleDisabledKeys.value).toEqual([])
      expect(state.removingKey.value).toBe('')
    }
  )

  it.each(['messages', 'chat', 'responses', 'gemini', 'images', 'vectors'] as const)(
    '%s restores keys and key-model limits through the shared client',
    async channelType => {
      const { apiService, state } = createState(channelType)
      await state.restoreDisabledKey('sk-blocked')
      await state.restoreDisabledKeyModel('sk-blocked', 'model-a')
      expect(apiService.restoreChannelApiKey).toHaveBeenCalledWith(channelType, 7, 'sk-blocked', 'channel-7')
      expect(apiService.restoreChannelApiKeyModel).toHaveBeenCalledWith(
        channelType,
        7,
        'sk-blocked',
        'model-a',
        'channel-7'
      )
    }
  )

  it('渠道身份冲突（409 CHANNEL_IDENTITY_CONFLICT）走刷新提示，不显示通用失败', async () => {
    const { apiService, state, emitError, onChannelConflict } = createState()
    vi.mocked(apiService.removeChannelApiKey).mockRejectedValue(
      new ApiError('渠道身份冲突', 409, { error: '渠道身份冲突', code: 'CHANNEL_IDENTITY_CONFLICT' })
    )
    await state.removeDisabledKey('sk-blocked')
    expect(emitError).not.toHaveBeenCalled()
    expect(onChannelConflict).toHaveBeenCalledTimes(1)
    expect(state.removingKey.value).toBe('')
    // 冲突后不应把 Key 从本地列表隐藏或改表单。
    expect(state.visibleDisabledKeys.value).toHaveLength(1)

    vi.mocked(apiService.removeChannelApiKey).mockRejectedValue(new ApiError('其他冲突', 409, { code: 'OTHER' }))
    await state.removeDisabledKey('sk-blocked')
    expect(emitError).toHaveBeenCalledWith('其他冲突')
  })

  it('渠道没有 UID（旧网关）时省略身份参数，沿用按下标写入', async () => {
    const { apiService, state } = createState('chat', null)
    await state.suspendKey('sk-test')
    await state.restoreDisabledKey('sk-blocked')
    expect(apiService.setApiKeySuspended).toHaveBeenCalledWith('chat', 7, 'sk-test', true, undefined)
    expect(apiService.restoreChannelApiKey).toHaveBeenCalledWith('chat', 7, 'sk-blocked', undefined)
  })

  it('遗留分组模型限制按策略标识恢复', async () => {
    const { apiService, state } = createState()

    expect(state.visibleDisabledGroupModels.value).toHaveLength(1)
    const record = state.visibleDisabledGroupModels.value[0]

    await state.restoreDisabledGroupModel(record)

    expect(apiService.updateGroupModelRestriction).toHaveBeenLastCalledWith(
      'chat',
      7,
      '',
      'vip',
      'Model-A',
      false,
      'channel-7'
    )
    expect(state.visibleDisabledGroupModels.value).toEqual([])
  })
})
