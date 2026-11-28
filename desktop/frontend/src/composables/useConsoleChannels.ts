import { ref, computed, watch } from 'vue'
import { useDesktopActivity } from '@/composables/useDesktopActivity'
import { useAdminApi } from '@/composables/useAdminApi'
import { useChannelPlacementPreference } from '@/composables/useChannelPlacementPreference'
import { captureChannelPingTargets, mergeChannelsWithLocalData, resolveChannelPingTarget, uniqueChannelsByIdentity } from '../../../../shared/channel-merge'
import { applyPingResult } from '../../../../shared/channel-ping'
import { getChannelTypeApi, type ManagedChannelType } from '@/utils/channel-type-api'
import type {
  Channel,
  ChannelsResponse,
  ChannelMetrics,
  ChannelDashboardResponse,
  ChannelRecentActivity,
  SchedulerStatsResponse,
} from '@/services/admin-api'

/**
 * 管理控制台频道状态层
 *
 * 使用 composable 单例模式（模块级 state），与 Desktop 现有架构一致。
 * 替代根 frontend 的 Pinia channel store，通过 HTTP 直接调后端 /api/*。
 */

type ChannelType = ManagedChannelType
type DashboardCache = {
  metrics: ChannelMetrics[]
  stats: SchedulerStatsResponse | undefined
  recentActivity: ChannelRecentActivity[] | undefined
}

const EMPTY_CACHE: DashboardCache = { metrics: [], stats: undefined, recentActivity: undefined }

// ===== 模块级单例状态 =====

const activeTab = ref<ChannelType>('messages')

// 六种协议的频道数据（独立缓存，切换不闪烁）
const channelsByType = ref<Record<ChannelType, ChannelsResponse>>({
  messages: { channels: [], current: -1 },
  chat: { channels: [], current: -1 },
  responses: { channels: [], current: -1 },
  gemini: { channels: [], current: -1 },
  images: { channels: [], current: -1 },
  vectors: { channels: [], current: -1 },
})

// 六种协议的 dashboard 缓存
const dashboardCache = ref<Record<ChannelType, DashboardCache>>({
  messages: { ...EMPTY_CACHE },
  chat: { ...EMPTY_CACHE },
  responses: { ...EMPTY_CACHE },
  gemini: { ...EMPTY_CACHE },
  images: { ...EMPTY_CACHE },
  vectors: { ...EMPTY_CACHE },
})

const isPingingAll = ref(false)
const refreshError = ref('')
type DashboardReads = {
  read?: Promise<string | undefined>
  refreshLoop?: Promise<void>
  refreshRequested: boolean
}
const readsByType: Partial<Record<ChannelType, DashboardReads>> = {}
let pingVisit = 0

watch([activeTab, useDesktopActivity().isConsoleChannelsActive], () => {
  pingVisit++
  isPingingAll.value = false
  refreshError.value = ''
}, { flush: 'sync' })

function translate(key: string, fallback: string): string {
  const i18n = (globalThis as any).__CCX_I18N__
  const translated = i18n?.global?.t?.(key)
  return translated && translated !== key ? translated : fallback
}

// ===== 计算属性 =====

const currentChannelsData = computed(() => channelsByType.value[activeTab.value])
const currentDashboardMetrics = computed(() => dashboardCache.value[activeTab.value].metrics)
const currentDashboardStats = computed(() => dashboardCache.value[activeTab.value].stats)
const currentDashboardRecentActivity = computed(() => dashboardCache.value[activeTab.value].recentActivity)

const activeChannelCount = computed(() => {
  const chs = currentChannelsData.value.channels
  return chs.filter(ch => ch.status === 'active' || ch.status === undefined || ch.status === '').length
})

const failoverChannelCount = computed(() => {
  const chs = currentChannelsData.value.channels
  return chs.filter(ch => ch.status !== 'disabled').length
})

// ===== 刷新逻辑 =====

async function doRefresh(tab: ChannelType) {
  const visit = pingVisit
  const api = useAdminApi()
  try {
    // 统一 dashboard 接口：GET /api/messages/channels/dashboard?type=<tab>
    const dashboard = await api.get<ChannelDashboardResponse>(
      `/api/messages/channels/dashboard?type=${tab}`
    )
    const existing = channelsByType.value[tab].channels
    channelsByType.value[tab] = {
      channels: mergeChannelsWithLocalData(dashboard.channels, existing),
      current: typeof dashboard.current === 'number' ? dashboard.current : channelsByType.value[tab].current,
    }
    dashboardCache.value[tab] = {
      metrics: dashboard.metrics,
      stats: dashboard.stats,
      recentActivity: dashboard.recentActivity,
    }
    if (visit === pingVisit && tab === activeTab.value) refreshError.value = ''
  } catch (e) {
    const msg = e instanceof Error ? e.message : String(e)
    // 网络层 TypeError 包装为友好提示
    const message = msg.includes('Failed to fetch')
      ? translate('adminApi.error.networkUnavailable', '服务未运行或网络不可达，请检查后端是否已启动')
      : msg
    if (visit === pingVisit && tab === activeTab.value) refreshError.value = message
    return message
  }
}

function dashboardReads(tab: ChannelType) {
  return readsByType[tab] ??= { refreshRequested: false }
}

function readDashboard(tab: ChannelType) {
  const reads = dashboardReads(tab)
  return reads.read ??= doRefresh(tab).finally(() => { reads.read = undefined })
}

async function refreshChannels(tab: ChannelType = activeTab.value) {
  activeTab.value = tab
  const reads = dashboardReads(tab)
  reads.refreshRequested = true
  return reads.refreshLoop ??= (async () => {
    try {
      while (reads.refreshRequested) {
        reads.refreshRequested = false
        await readDashboard(tab)
      }
    } finally {
      reads.refreshLoop = undefined
    }
  })()
}

// ===== 频道 CRUD 操作 =====

async function saveChannel(
  payload: Omit<Channel, 'index' | 'latency' | 'status'>,
  editingIndex: number | null,
  options?: { isQuickAdd?: boolean },
  channelType: ChannelType = activeTab.value,
) {
  activeTab.value = channelType
  const typeApi = getChannelTypeApi(channelType)
  if (editingIndex !== null) {
    await typeApi.updateChannel(editingIndex, payload)
    await refreshChannels(channelType)
    return { success: true, messageKey: 'channelEditor.toast.updated' }
  }
  await typeApi.addChannel(payload)
  await refreshChannels(channelType)

  // 快速添加模式：根据用户偏好将新渠道放到队列顶部（含 5 分钟促销期）或末尾
  if (options?.isQuickAdd) {
    const { newChannelPlacement } = useChannelPlacementPreference()
    const allChannels = channelsByType.value[channelType].channels || []
    // 后端 AddUpstream 把新渠道 prepend 到首位；通过 name 精确匹配定位
    const newChannel = allChannels.find(ch => ch.name === payload.name && ch.status !== 'disabled')
    if (newChannel) {
      try {
        const placeAtBottom = newChannelPlacement.value === 'bottom'
        const otherIndexes = allChannels
          .filter(ch => ch.index !== newChannel.index && ch.status !== 'disabled')
          .sort((a, b) => (a.priority ?? a.index) - (b.priority ?? b.index))
          .map(ch => ch.index)
        const newOrder = placeAtBottom
          ? [...otherIndexes, newChannel.index]
          : [newChannel.index, ...otherIndexes]
        await typeApi.reorder(newOrder)
        if (!placeAtBottom) {
          await typeApi.promote(newChannel.index, 300)
        }
        await refreshChannels(channelType)
      } catch (err) {
        console.warn('设置快速添加优先级失败:', err)
        // 不影响主流程
      }
    }
  }

  return { success: true, messageKey: 'channelEditor.toast.added' }
}

async function deleteChannel(channelId: number, expectedChannelUid: string, channelType: ChannelType = activeTab.value) {
  activeTab.value = channelType
  const typeApi = getChannelTypeApi(channelType)
  await typeApi.deleteChannel(channelId, expectedChannelUid)
  await refreshChannels(channelType)
}

// 首次测速需要渠道身份。直接等当前 dashboard 读取，后续排队的轮询无需等待。
function firstDashboard(tab: ChannelType, visit: number) {
  if (dashboardCache.value[tab].stats) return
  return readDashboard(tab).then(error => {
    if (visit === pingVisit && error !== undefined) throw new Error(error)
  })
}

async function pingChannel(channelId: number) {
  const visit = pingVisit
  const tab = activeTab.value
  const first = firstDashboard(tab, visit)
  if (first) await first
  if (visit !== pingVisit) return

  const target = captureChannelPingTargets(channelsByType.value[tab].channels).get(channelId)
  if (!target) return
  const result = await getChannelTypeApi(tab).pingChannel(channelId)
  if (visit !== pingVisit) return
  const current = uniqueChannelsByIdentity(channelsByType.value[tab].channels)
  const channel = resolveChannelPingTarget(current, target.identity, channelId)
  if (!channel) return
  applyPingResult(channel, result, Date.now())
  return result
}

async function pingAllChannels() {
  if (isPingingAll.value) return
  const visit = pingVisit
  const tab = activeTab.value
  isPingingAll.value = true
  try {
    const first = firstDashboard(tab, visit)
    if (first) await first
    if (visit !== pingVisit) return

    const targets = captureChannelPingTargets(channelsByType.value[tab].channels)
    if (!targets.size) return
    const results = await getChannelTypeApi(tab).pingAll()
    if (visit !== pingVisit) return
    const current = uniqueChannelsByIdentity(channelsByType.value[tab].channels)
    const now = Date.now()
    for (const result of results) {
      const target = targets.get(result.id)
      if (!target || target.name !== result.name) continue
      const channel = resolveChannelPingTarget(current, target.identity, result.id)
      if (channel) applyPingResult(channel, result, now)
    }
  } finally {
    if (visit === pingVisit) isPingingAll.value = false
  }
}

async function reorderChannels(order: number[], channelType: ChannelType = activeTab.value) {
  activeTab.value = channelType
  const typeApi = getChannelTypeApi(channelType)
  await typeApi.reorder(order)
  await refreshChannels(channelType)
}

async function setChannelStatus(channelId: number, status: 'active' | 'suspended' | 'disabled', channelType: ChannelType = activeTab.value) {
  activeTab.value = channelType
  const typeApi = getChannelTypeApi(channelType)
  await typeApi.setStatus(channelId, status)
  await refreshChannels(channelType)
}

async function resumeChannel(channelId: number, channelType: ChannelType = activeTab.value) {
  activeTab.value = channelType
  const typeApi = getChannelTypeApi(channelType)
  const result = await typeApi.resume(channelId)
  await typeApi.setStatus(channelId, 'active')
  await refreshChannels(channelType)
  return result
}

async function promoteChannel(channelId: number, durationSeconds: number, channelType: ChannelType = activeTab.value) {
  activeTab.value = channelType
  const typeApi = getChannelTypeApi(channelType)
  await typeApi.promote(channelId, durationSeconds)
  await refreshChannels(channelType)
}

// ===== Key 管理 =====

async function addApiKey(channelId: number, key: string) {
  const typeApi = getChannelTypeApi(activeTab.value)
  await typeApi.addApiKey(channelId, key)
  await refreshChannels()
}

async function removeApiKey(channelId: number, key: string) {
  const typeApi = getChannelTypeApi(activeTab.value)
  await typeApi.removeApiKey(channelId, key)
  await refreshChannels()
}

async function restoreApiKey(channelId: number, key: string, channelType: ChannelType = activeTab.value) {
  activeTab.value = channelType
  const typeApi = getChannelTypeApi(channelType)
  await typeApi.restoreApiKey(channelId, key)
  await refreshChannels(channelType)
}

async function moveApiKeyToTop(channelId: number, key: string) {
  const typeApi = getChannelTypeApi(activeTab.value)
  await typeApi.moveApiKeyToTop(channelId, key)
  await refreshChannels()
}

async function moveApiKeyToBottom(channelId: number, key: string) {
  const typeApi = getChannelTypeApi(activeTab.value)
  await typeApi.moveApiKeyToBottom(channelId, key)
  await refreshChannels()
}

export function useConsoleChannels() {
  return {
    // 状态
    activeTab,
    channelsByType,
    dashboardCache,
    isPingingAll,
    refreshError,

    // 当前 tab 的计算属性
    currentChannelsData,
    currentDashboardMetrics,
    currentDashboardStats,
    currentDashboardRecentActivity,
    activeChannelCount,
    failoverChannelCount,

    // 操作
    readDashboard,
    refreshChannels,
    saveChannel,
    deleteChannel,
    pingChannel,
    pingAllChannels,
    reorderChannels,
    setChannelStatus,
    resumeChannel,
    promoteChannel,

    // Key 管理
    addApiKey,
    removeApiKey,
    restoreApiKey,
    moveApiKeyToTop,
    moveApiKeyToBottom,

  }
}
