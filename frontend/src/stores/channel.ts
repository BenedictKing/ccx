import { applyPingResult } from '../../../shared/channel-ping'
import { defineStore } from 'pinia'
import { ref, computed, unref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { usePreferencesStore } from '@/stores/preferences'
import { useAuthStore } from '@/stores/auth'
import { api, channelKindFromRoute, type ChannelKind, type Channel, type ChannelsResponse, type ChannelDashboardResponse } from '@/services/api'
import { normalizeLocale } from '@/i18n/core'
import { translate } from '@/i18n'
import { registerGlobalTick } from '@/composables/useGlobalTick'
import { captureChannelPingTargets, mergeChannelsWithLocalData, resolveChannelPingTarget, uniqueChannelsByIdentity } from '../../../shared/channel-merge'

/**
 * 渠道数据管理 Store
 *
 * 职责：
 * - 管理六种协议的渠道数据与 dashboard 缓存
 * - 管理渠道指标和统计数据
 * - 提供渠道操作方法（添加、编辑、删除、测试延迟等）
 * - 管理自动刷新定时器
 */
export const useChannelStore = defineStore('channel', () => {
  const auth = useAuthStore()
  const preferencesStore = usePreferencesStore()
  const t = (key: Parameters<typeof translate>[1], params?: Parameters<typeof translate>[2]) => {
    return translate(normalizeLocale(preferencesStore.uiLanguage as unknown as string), key, params)
  }
  // ===== 状态 =====

  const router = useRouter()
  const activeTab = computed(() => channelKindFromRoute(router.currentRoute.value.params.type))
  const channelPageVersion = ref(0)
  const dashboards = ref<Partial<Record<ChannelKind, ChannelDashboardResponse>>>({})
  const isPingingAll = ref(false)

  watch(() => router.currentRoute.value.params.type, () => {
    channelPageVersion.value++
    isPingingAll.value = false
  }, { flush: 'sync' })

  // 最后一次刷新状态（用于 systemStatus 更新）
  const lastRefreshSuccess = ref(true)

  // 全局 tick 订阅（5s），与图表等组件共用同一个 setInterval，visibility hidden 时自动暂停
  const AUTO_REFRESH_INTERVAL = 5000 // 5秒，降低统计聚合与锁竞争压力
  let autoRefreshRunning = false
  let autoRefreshUnsubscribe: (() => void) | null = null

  // 刷新并发控制：同一时间只允许一个 refresh 在跑；期间再次调用会被合并成一次后续刷新
  let refreshQueue: { requested: boolean; running: Promise<void> | null } = { requested: false, running: null }

  // ===== 计算属性 =====

  const currentDashboard = computed(() => dashboards.value[activeTab.value])
  const currentChannelsData = computed<ChannelsResponse>(() => ({
    channels: currentDashboard.value?.channels ?? [],
    current: -1
  }))
  const currentDashboardMetrics = computed(() => currentDashboard.value?.metrics ?? [])
  const currentDashboardStats = computed(() => currentDashboard.value?.stats)
  const currentDashboardRecentActivity = computed(() => currentDashboard.value?.recentActivity)

  // 活跃渠道数（仅 active 状态）
  const activeChannelCount = computed(() => {
    const data = currentChannelsData.value
    if (!data.channels) return 0
    return data.channels.filter(ch => ch.status === 'active' || ch.status === undefined || ch.status === '').length
  })

  // 参与故障转移的渠道数（active + suspended）
  const failoverChannelCount = computed(() => {
    const data = currentChannelsData.value
    if (!data.channels) return 0
    return data.channels.filter(ch => ch.status !== 'disabled').length
  })

  // ===== 辅助方法 =====

  // 合并渠道数据 + 冻结不可变字段的纯函数已抽到 @/utils/channelMerge，便于单元测试

  // ===== 操作方法 =====

  /**
   * 刷新渠道数据
   */
  async function refreshChannels() {
    const queue = refreshQueue
    queue.requested = true
    if (queue.running) return queue.running

    const doRefresh = async (tab: ChannelKind) => {
      const page = channelPageVersion.value
      try {
        // 统一使用 dashboard 接口
        const dashboard = await api.getChannelDashboard(tab)
        if (page !== channelPageVersion.value) return

        dashboards.value[tab] = {
          ...dashboard,
          channels: mergeChannelsWithLocalData(dashboard.channels, dashboards.value[tab]?.channels)
        }
        lastRefreshSuccess.value = true
      } catch (error) {
        if (page !== channelPageVersion.value) return
        lastRefreshSuccess.value = false
        throw error
      }
    }

    queue.running = (async () => {
      try {
        while (queue.requested) {
          queue.requested = false
          const tab = activeTab.value
          await doRefresh(tab)
        }
      } finally {
        queue.running = null
      }
    })()

    return queue.running
  }

  /**
   * 保存渠道（添加或更新）
   */
  async function saveChannel(
    channel: Omit<Channel, 'index' | 'latency' | 'status'>,
    editingChannelIndex: number | null,
    options?: { isQuickAdd?: boolean }
  ): Promise<{ success: boolean; message: string; quickAddMessage?: string; channelId?: number }> {
    const session = auth.sessionVersion
    const type = activeTab.value
    const placeAtBottom = unref(preferencesStore.newChannelPlacement) === 'bottom'
    const isResponses = type === 'responses'
    const isGemini = type === 'gemini'
    const isChat = type === 'chat'
    const isImages = type === 'images'
    const isVectors = type === 'vectors'

    if (editingChannelIndex !== null) {
      // 更新现有渠道
      if (isChat) {
        await api.updateChatChannel(editingChannelIndex, channel)
      } else if (isVectors) {
        await api.updateVectorsChannel(editingChannelIndex, channel)
      } else if (isImages) {
        await api.updateImagesChannel(editingChannelIndex, channel)
      } else if (isGemini) {
        await api.updateGeminiChannel(editingChannelIndex, channel)
      } else if (isResponses) {
        await api.updateResponsesChannel(editingChannelIndex, channel)
      } else {
        await api.updateChannel(editingChannelIndex, channel)
      }
      return { success: true, message: t('store.channel.updated'), channelId: editingChannelIndex }
    } else {
      // 添加新渠道
      if (isChat) {
        await api.addChatChannel(channel)
      } else if (isVectors) {
        await api.addVectorsChannel(channel)
      } else if (isImages) {
        await api.addImagesChannel(channel)
      } else if (isGemini) {
        await api.addGeminiChannel(channel)
      } else if (isResponses) {
        await api.addResponsesChannel(channel)
      } else {
        await api.addChannel(channel)
      }

      const added = { success: true, message: t('store.channel.added') }
      if (!options?.isQuickAdd) return added

      auth.assertSession(session)
      try {
        const { channels } = await api.getChannelDashboard(type)
        auth.assertSession(session)
        const enabled = channels.filter(ch => ch.status !== 'disabled')
        const matches = enabled.filter(ch => ch.name === channel.name)
        if (matches.length === 1) {
          const [created] = matches
          const others = enabled.filter(ch => ch.index !== created.index)
            .sort((a, b) => (a.priority ?? a.index) - (b.priority ?? b.index))
            .map(ch => ch.index)
          const order = placeAtBottom ? [...others, created.index] : [created.index, ...others]
          await api.reorderChannels(type, order)
          if (placeAtBottom) return added
          auth.assertSession(session)
          await api.setChannelPromotion(type, created.index, 300)
          return { ...added, quickAddMessage: t('store.channel.quickAddPrioritized', { name: channel.name }) }
        }
      } catch (err) {
        auth.assertSession(session)
        console.warn('设置快速添加优先级失败:', err)
      }
      return { ...added, quickAddMessage: t('store.channel.quickAddIncomplete') }
    }
  }

  /**
   * 删除渠道
   */
  async function deleteChannel(channelId: number, expectedChannelUid: string) {
    const page = channelPageVersion.value
    if (activeTab.value === 'chat') {
      await api.deleteChatChannel(channelId, expectedChannelUid)
    } else if (activeTab.value === 'vectors') {
      await api.deleteVectorsChannel(channelId, expectedChannelUid)
    } else if (activeTab.value === 'images') {
      await api.deleteImagesChannel(channelId, expectedChannelUid)
    } else if (activeTab.value === 'gemini') {
      await api.deleteGeminiChannel(channelId, expectedChannelUid)
    } else if (activeTab.value === 'responses') {
      await api.deleteResponsesChannel(channelId, expectedChannelUid)
    } else {
      await api.deleteChannel(channelId, expectedChannelUid)
    }
    if (page === channelPageVersion.value) await refreshChannels()
    return { success: true, message: t('store.channel.deleted') }
  }

  async function waitForPingDashboard(page: number) {
    // 加入已发出的读取，避免首次测速额外排队刷新。切页后的旧读取可能未发布本页数据。
    if (refreshQueue.running) await refreshQueue.running
    if (page === channelPageVersion.value && !currentDashboard.value) await refreshChannels()
  }

  async function pingChannel(channelId: number) {
    const page = channelPageVersion.value
    if (!currentDashboard.value) await waitForPingDashboard(page)
    if (page !== channelPageVersion.value) return { success: false }

    const target = captureChannelPingTargets(currentChannelsData.value.channels).get(channelId)
    if (!target) return { success: false }
    const result = await api.pingChannel(activeTab.value, channelId)
    if (page !== channelPageVersion.value) return { success: false }

    const current = uniqueChannelsByIdentity(currentChannelsData.value.channels)
    const channel = resolveChannelPingTarget(current, target.identity, channelId)
    if (!channel) return { success: false }
    applyPingResult(channel, result, Date.now())
    return { success: channel.latency !== null }
  }

  async function pingAllChannels() {
    if (isPingingAll.value) return { success: false, message: t('store.channel.pinging') }

    const page = channelPageVersion.value
    isPingingAll.value = true
    try {
      if (!currentDashboard.value) await waitForPingDashboard(page)
      if (page !== channelPageVersion.value) return { success: false }

      const targets = captureChannelPingTargets(currentChannelsData.value.channels)
      if (!targets.size) return { success: true }
      const results = await api.pingAllChannels(activeTab.value)
      if (page !== channelPageVersion.value) return { success: false }

      const current = uniqueChannelsByIdentity(currentChannelsData.value.channels)
      const now = Date.now()
      for (const result of results) {
        const target = targets.get(result.id)
        if (!target || target.name !== result.name) continue
        const channel = resolveChannelPingTarget(current, target.identity, result.id)
        if (channel) applyPingResult(channel, result, now)
      }
      return { success: true }
    } finally {
      if (page === channelPageVersion.value) isPingingAll.value = false
    }
  }

  /**
   * 启动自动刷新定时器（使用全局 tick，visibility hidden 时自动暂停）
   */
  function startAutoRefresh() {
    stopAutoRefresh()
    autoRefreshRunning = true

    // 退订旧订阅（如果 `stopAutoRefresh` 未被调用过）
    if (autoRefreshUnsubscribe) { autoRefreshUnsubscribe(); autoRefreshUnsubscribe = null }

    autoRefreshUnsubscribe = registerGlobalTick(AUTO_REFRESH_INTERVAL, () => {
      if (!autoRefreshRunning) return
      void refreshChannels().catch((error) => {
        console.warn(t('store.channel.autoRefreshFailed'), error)
      })
    })
  }

  /**
   * 停止自动刷新定时器
   */
  function stopAutoRefresh() {
    autoRefreshRunning = false
    if (autoRefreshUnsubscribe) {
      autoRefreshUnsubscribe()
      autoRefreshUnsubscribe = null
    }
  }

  /**
   * 清空所有渠道数据（用于注销）
   */
  function clearChannels() {
    channelPageVersion.value++
    refreshQueue.requested = false
    refreshQueue = { requested: false, running: null }
    dashboards.value = {}

    // 重置状态标志，避免注销后状态残留
    lastRefreshSuccess.value = true
    isPingingAll.value = false
  }

  watch(() => auth.sessionVersion, clearChannels, { flush: 'sync' })

  // ===== 返回公开接口 =====
  return {
    // 状态
    activeTab,
    channelPageVersion,
    isPingingAll,
    lastRefreshSuccess,

    // 计算属性
    currentChannelsData,
    currentDashboardMetrics,
    currentDashboardStats,
    currentDashboardRecentActivity,
    activeChannelCount,
    failoverChannelCount,

    // 方法
    refreshChannels,
    saveChannel,
    deleteChannel,
    pingChannel,
    pingAllChannels,
    startAutoRefresh,
    stopAutoRefresh,
    clearChannels,
  }
})
