import { computed, ref, type ComputedRef } from 'vue'
import { ApiService, isChannelIdentityConflict, type Channel, type ChannelKind } from '../services/api'
import type { APIKeyConfig, DisabledGroupModelInfo } from '../services/api-types'
import { groupModelPolicyKey } from '../utils/channelApiKeys'

type FormLike = {
  apiKeys: string[]
  apiKeyConfigs?: APIKeyConfig[]
}

type DisabledApiKeyOptions = {
  apiService: ApiService
  channel: ComputedRef<Channel | null | undefined>
  channelType: ComputedRef<ChannelKind>
  emitError: (message: string) => void
  /** 渠道身份冲突（409）时的处理：提示列表已刷新并刷新渠道列表。 */
  onChannelConflict?: () => void
  form: FormLike
}

export function useDisabledApiKeys(options: DisabledApiKeyOptions) {
  const restoringKey = ref('')
  const localRestoredKeys = ref(new Set<string>())
  const restoringKeyModel = ref('')
  const localRestoredKeyModels = ref(new Set<string>())
  const removingKey = ref('')
  const localRemovedKeys = ref(new Set<string>())
  const changingGroupModel = ref('')
  const localRestoredGroupModels = ref(new Set<string>())

  const keyModelKey = (apiKey: string, model: string) => `${apiKey}|${model}`

  // 所有按下标定位的 Key 写操作都携带渠道 UID；渠道没有 UID（旧网关）时省略参数。
  const channelUid = () => options.channel.value?.channelUid || undefined

  const reportError = (error: unknown, fallback: string) => {
    if (isChannelIdentityConflict(error)) {
      options.onChannelConflict?.()
      return
    }
    options.emitError(error instanceof Error ? error.message : fallback)
  }

  const disabledKeys = computed(() => options.channel.value?.disabledApiKeys || [])
  const visibleDisabledKeys = computed(() =>
    (options.channel.value?.disabledApiKeys || []).filter(
      dk => !localRestoredKeys.value.has(dk.key) && !localRemovedKeys.value.has(dk.key)
    )
  )

  const disabledKeyModels = computed(() => options.channel.value?.disabledKeyModels || [])
  const visibleDisabledKeyModels = computed(() =>
    (options.channel.value?.disabledKeyModels || []).filter(
      dm => !localRestoredKeyModels.value.has(keyModelKey(dm.key, dm.model))
    )
  )

  // 遗留的分组模型限制只读展示并可恢复；新的禁用模型改用 supportedModels 的 ! 排除规则。
  const visibleDisabledGroupModels = computed(() =>
    (options.channel.value?.disabledGroupModels || []).filter(
      record => !localRestoredGroupModels.value.has(groupModelPolicyKey(record))
    )
  )

  const suspendingKey = ref('')

  const resetRestoredKeys = () => {
    localRestoredKeys.value = new Set<string>()
    restoringKey.value = ''
    localRestoredKeyModels.value = new Set<string>()
    restoringKeyModel.value = ''
    localRemovedKeys.value = new Set<string>()
    removingKey.value = ''
    localRestoredGroupModels.value = new Set<string>()
    changingGroupModel.value = ''
    suspendingKey.value = ''
  }

  const setKeyEnabled = (apiKey: string, enabled: boolean | undefined) => {
    let found = false
    const configs = (options.form.apiKeyConfigs || []).map(config => {
      if (config.key !== apiKey) return config
      found = true
      return { ...config, enabled }
    })
    if (!found && enabled !== undefined) configs.push({ key: apiKey, enabled })
    options.form.apiKeyConfigs = configs
  }

  const setKeySuspended = async (apiKey: string, suspended: boolean) => {
    const channel = options.channel.value
    if (!channel || suspendingKey.value) return
    suspendingKey.value = apiKey
    try {
      await options.apiService.setApiKeySuspended(
        options.channelType.value,
        channel.index,
        apiKey,
        suspended,
        channelUid()
      )
      setKeyEnabled(apiKey, suspended ? false : undefined)
    } catch (error) {
      reportError(error, suspended ? 'Suspend failed' : 'Resume failed')
    } finally {
      suspendingKey.value = ''
    }
  }

  const suspendKey = (apiKey: string) => setKeySuspended(apiKey, true)
  const resumeKey = (apiKey: string) => setKeySuspended(apiKey, false)

  const removeDisabledKey = async (apiKey: string) => {
    const channel = options.channel.value
    if (!channel || removingKey.value) return
    removingKey.value = apiKey
    try {
      await options.apiService.removeChannelApiKey(options.channelType.value, channel.index, apiKey, channelUid())
      localRemovedKeys.value = new Set([...localRemovedKeys.value, apiKey])
      options.form.apiKeys = options.form.apiKeys.filter(key => key !== apiKey)
    } catch (error) {
      reportError(error, 'Remove failed')
    } finally {
      removingKey.value = ''
    }
  }

  const restoreDisabledGroupModel = async (record: DisabledGroupModelInfo) => {
    const channel = options.channel.value
    const policyKey = groupModelPolicyKey(record)
    if (!channel || changingGroupModel.value) return
    changingGroupModel.value = policyKey
    try {
      await options.apiService.updateGroupModelRestriction(
        options.channelType.value,
        channel.index,
        record.key || '',
        record.quotaGroup || '',
        record.model,
        false,
        channelUid()
      )
      localRestoredGroupModels.value = new Set([...localRestoredGroupModels.value, policyKey])
    } catch (error) {
      reportError(error, 'Restore failed')
    } finally {
      changingGroupModel.value = ''
    }
  }

  const restoreDisabledKey = async (apiKey: string) => {
    const channel = options.channel.value
    if (!channel) return
    restoringKey.value = apiKey
    try {
      await options.apiService.restoreChannelApiKey(options.channelType.value, channel.index, apiKey, channelUid())
      localRestoredKeys.value.add(apiKey)
      options.form.apiKeys.push(apiKey)
    } catch (error) {
      reportError(error, 'Restore failed')
    } finally {
      restoringKey.value = ''
    }
  }

  const restoreDisabledKeyModel = async (apiKey: string, model: string) => {
    const channel = options.channel.value
    if (!channel) return
    restoringKeyModel.value = keyModelKey(apiKey, model)
    try {
      await options.apiService.restoreChannelApiKeyModel(
        options.channelType.value,
        channel.index,
        apiKey,
        model,
        channelUid()
      )
      localRestoredKeyModels.value.add(keyModelKey(apiKey, model))
    } catch (error) {
      reportError(error, 'Restore failed')
    } finally {
      restoringKeyModel.value = ''
    }
  }

  return {
    restoringKey,
    localRestoredKeys,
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
  }
}
