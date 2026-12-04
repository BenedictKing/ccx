import { ref, computed, watch } from 'vue'
import { useDesktopActivity } from '@/composables/useDesktopActivity'
import { useAdminApi } from '@/composables/useAdminApi'
import { useChannelPlacementPreference } from '@/composables/useChannelPlacementPreference'
import { consoleSelectionChannelType, useConsoleSelection } from '@/composables/useConsoleSelection'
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
  subagentRecentActivity: ChannelRecentActivity[] | undefined
}

const EMPTY_CACHE: DashboardCache = { metrics: [], stats: undefined, recentActivity: undefined, subagentRecentActivity: undefined }

// ===== 模块级单例状态 =====

const activeTab = ref<ChannelType>(consoleSelectionChannelType(useConsoleSelection().consoleSelection.value))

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
const incompletePlacement = ref<Partial<Record<ChannelType, string>>>({})
const readsByType: Partial<Record<ChannelType, Promise<string | undefined>>> = {}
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
      subagentRecentActivity: dashboard.subagentRecentActivity ?? undefined,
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

function readDashboard(tab: ChannelType) {
  return readsByType[tab] ??= doRefresh(tab).finally(() => { delete readsByType[tab] })
}

async function refreshChannels(tab: ChannelType = activeTab.value) {
  // 写入前发出的读取可能返回旧快照。等它发布后再读，同期完成的写入可共用下一次读取。
  if (readsByType[tab]) await readsByType[tab]
  return readDashboard(tab)
}

// ===== 频道 CRUD 操作 =====

async function saveChannel(
  payload: Omit<Channel, 'index' | 'latency' | 'status'>,
  editingIndex: number | null,
  options?: { isQuickAdd?: boolean },
  channelType: ChannelType = activeTab.value,
) {
  const typeApi = getChannelTypeApi(channelType)
  if (editingIndex !== null) {
    await typeApi.updateChannel(editingIndex, payload)
    await refreshChannels(channelType)
    return { success: true, messageKey: 'channelEditor.toast.updated' }
  }
  const placement = options?.isQuickAdd ? useChannelPlacementPreference().newChannelPlacement.value : undefined
  await typeApi.addChannel(payload)
  const refreshFailure = await refreshChannels(channelType)
  const added = { success: true, messageKey: 'channelEditor.toast.added' }
  if (!placement) return added

  const enabled = channelsByType.value[channelType].channels.filter(ch => ch.status !== 'disabled')
  const matches = enabled.filter(ch => ch.name === payload.name)
  if (refreshFailure === undefined && matches.length === 1) {
    const [created] = matches
    const others = enabled.filter(ch => ch.index !== created.index)
      .sort((a, b) => (a.priority ?? a.index) - (b.priority ?? b.index))
      .map(ch => ch.index)
    try {
      await typeApi.reorder(placement === 'bottom' ? [...others, created.index] : [created.index, ...others])
      if (placement === 'top') await typeApi.promote(created.index, 300)
      return added
    } catch (err) {
      console.warn('设置快速添加优先级失败:', err)
    } finally {
      await refreshChannels(channelType)
    }
  }
  incompletePlacement.value[channelType] = payload.name
  return { success: true, messageKey: 'channelEditor.toast.placementIncomplete' }
}

async function deleteChannel(channelId: number, expectedChannelUid: string, channelType: ChannelType = activeTab.value) {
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
  const channel = resolveChannelPingTarget(current, target, channelId, result)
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
      if (!target) continue
      const channel = resolveChannelPingTarget(current, target, result.id, result)
      if (channel) applyPingResult(channel, result, now)
    }
  } finally {
    if (visit === pingVisit) isPingingAll.value = false
  }
}

async function reorderChannels(order: number[], channelType: ChannelType = activeTab.value) {
  const typeApi = getChannelTypeApi(channelType)
  await typeApi.reorder(order)
  await refreshChannels(channelType)
}

async function setChannelStatus(channelId: number, status: 'active' | 'suspended' | 'disabled', channelType: ChannelType = activeTab.value) {
  const typeApi = getChannelTypeApi(channelType)
  await typeApi.setStatus(channelId, status)
  await refreshChannels(channelType)
}

async function resumeChannel(channelId: number, channelType: ChannelType = activeTab.value) {
  const typeApi = getChannelTypeApi(channelType)
  const result = await typeApi.resume(channelId)
  await typeApi.setStatus(channelId, 'active')
  await refreshChannels(channelType)
  return result
}

async function promoteChannel(channelId: number, durationSeconds: number, channelType: ChannelType = activeTab.value) {
  const typeApi = getChannelTypeApi(channelType)
  await typeApi.promote(channelId, durationSeconds)
  await refreshChannels(channelType)
}

// ===== Key 管理 =====

async function addApiKey(channelId: number, key: string, channelType: ChannelType = activeTab.value) {
  const typeApi = getChannelTypeApi(channelType)
  await typeApi.addApiKey(channelId, key)
  await refreshChannels(channelType)
}

async function removeApiKey(channelId: number, key: string, channelType: ChannelType = activeTab.value) {
  const typeApi = getChannelTypeApi(channelType)
  await typeApi.removeApiKey(channelId, key)
  await refreshChannels(channelType)
}

async function restoreApiKey(channelId: number, key: string, channelType: ChannelType = activeTab.value) {
  const typeApi = getChannelTypeApi(channelType)
  await typeApi.restoreApiKey(channelId, key)
  await refreshChannels(channelType)
}

async function moveApiKeyToTop(channelId: number, key: string, channelType: ChannelType = activeTab.value) {
  const typeApi = getChannelTypeApi(channelType)
  await typeApi.moveApiKeyToTop(channelId, key)
  await refreshChannels(channelType)
}

async function moveApiKeyToBottom(channelId: number, key: string, channelType: ChannelType = activeTab.value) {
  const typeApi = getChannelTypeApi(channelType)
  await typeApi.moveApiKeyToBottom(channelId, key)
  await refreshChannels(channelType)
}

export function useConsoleChannels() {
  return {
    // 状态
    activeTab,
    channelsByType,
    dashboardCache,
    isPingingAll,
    refreshError,
    incompletePlacement,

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
