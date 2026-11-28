import { defineStore } from 'pinia'
import { ref, computed, unref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { usePreferencesStore } from '@/stores/preferences'
import { useAuthStore } from '@/stores/auth'
import { api, channelKindFromRoute, type ChannelKind, type Channel, type ChannelsResponse, type ChannelDashboardResponse } from '@/services/api'
import { normalizeLocale } from '@/i18n/core'
import { translate } from '@/i18n'
import { registerGlobalTick } from '@/composables/useGlobalTick'
import { mergeChannelsWithLocalData } from '../../../shared/channel-merge'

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

      // 快速添加模式：根据用户偏好将新渠道放到队列顶部（含 5 分钟促销期）或末尾
      if (options?.isQuickAdd) {
        auth.assertSession(session)
        // 写操作直接读回创建协议的数据，页面轮询和切换不参与定位。
        const { channels: allChannels } = await api.getChannelDashboard(type)
        auth.assertSession(session)
        // 后端 AddUpstream 把新渠道 prepend 到首位，因此通过 name 精确匹配定位
        // （不能用 "index 最大" 启发——后端是 unshift，新渠道 index = 0；其他渠道 index 全部 +1）
        const newChannel = allChannels.find(ch => ch.name === channel.name && ch.status !== 'disabled')
        if (newChannel) {
          try {
            // 1. 重新排序：根据偏好决定新渠道放首位还是末尾（其余渠道按既有 priority/index 升序）
            const otherIndexes = allChannels
              .filter(ch => ch.index !== newChannel.index && ch.status !== 'disabled')
              .sort((a, b) => (a.priority ?? a.index) - (b.priority ?? b.index))
              .map(ch => ch.index)
            const newOrder = placeAtBottom
              ? [...otherIndexes, newChannel.index]
              : [newChannel.index, ...otherIndexes]

            await api.reorderChannels(type, newOrder)

            // 2. 仅 top 模式设置 5 分钟促销期（300 秒）；bottom 模式不设促销期
            if (!placeAtBottom) {
              auth.assertSession(session)
              await api.setChannelPromotion(type, newChannel.index, 300)
            }

            return placeAtBottom
              ? {
                  success: true,
                  message: t('store.channel.added')
                }
              : {
                  success: true,
                  message: t('store.channel.added'),
                  quickAddMessage: t('store.channel.quickAddPrioritized', { name: channel.name })
                }
          } catch (err) {
            auth.assertSession(session)
            console.warn('设置快速添加优先级失败:', err)
            // 不影响主流程
          }
        }
      }

      return { success: true, message: t('store.channel.added') }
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

  /**
   * 测试单个渠道延迟
   */
  async function pingChannel(channelId: number) {
    const page = channelPageVersion.value
    const result = await api.pingChannel(activeTab.value, channelId)
    if (page !== channelPageVersion.value) return { success: true }

    const channel = currentChannelsData.value.channels.find(c => c.index === channelId)
    if (channel) {
      channel.latency = result.latency
      channel.latencyTestTime = Date.now()  // 记录测试时间，用于 5 分钟后清除
    }

    return { success: true }
  }

  /**
   * 批量测试所有渠道延迟
   */
  async function pingAllChannels() {
    if (isPingingAll.value) return { success: false, message: t('store.channel.pinging') }

    const page = channelPageVersion.value
    isPingingAll.value = true
    try {
      const results = await api.pingAllChannels(activeTab.value)
      if (page !== channelPageVersion.value) return { success: true }

      const data = currentChannelsData.value
      const now = Date.now()
      results.forEach(result => {
        const channel = data.channels?.find(c => c.index === result.id)
        if (channel) {
          channel.latency = result.latency
          channel.latencyTestTime = now  // 记录测试时间，用于 5 分钟后清除
        }
      })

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
