import { ref, computed, watch } from 'vue'
import { useStatus } from '@/composables/useStatus'
import { useDesktopActivity } from '@/composables/useDesktopActivity'
import { isChannelIdentityConflict, useAdminApi } from '@/composables/useAdminApi'
import { useChannelPlacementPreference } from '@/composables/useChannelPlacementPreference'
import { consoleSelectionChannelType, useConsoleSelection } from '@/composables/useConsoleSelection'
import {
  captureChannelPingTargets,
  mergeChannelsWithLocalData,
  resolveChannelPingTarget,
  uniqueChannelsByIdentity
} from '../../../../shared/channel-merge'
import { applyPingResult } from '../../../../shared/channel-ping'
import { getChannelTypeApi, type ManagedChannelType } from '@/utils/channel-type-api'
import type {
  Channel,
  ChannelsResponse,
  ChannelMetrics,
  ChannelDashboardResponse,
  ChannelRecentActivity,
  SchedulerStatsResponse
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

const EMPTY_CACHE: DashboardCache = {
  metrics: [],
  stats: undefined,
  recentActivity: undefined,
  subagentRecentActivity: undefined
}

// ===== 模块级单例状态 =====

const activeTab = ref<ChannelType>(consoleSelectionChannelType(useConsoleSelection().consoleSelection.value))

// 六种协议的频道数据（独立缓存，切换不闪烁）
const channelsByType = ref<Record<ChannelType, ChannelsResponse>>({
  messages: { channels: [], current: -1 },
  chat: { channels: [], current: -1 },
  responses: { channels: [], current: -1 },
  gemini: { channels: [], current: -1 },
  images: { channels: [], current: -1 },
  vectors: { channels: [], current: -1 }
})

// 六种协议的 dashboard 缓存
const dashboardCache = ref<Record<ChannelType, DashboardCache>>({
  messages: { ...EMPTY_CACHE },
  chat: { ...EMPTY_CACHE },
  responses: { ...EMPTY_CACHE },
  gemini: { ...EMPTY_CACHE },
  images: { ...EMPTY_CACHE },
  vectors: { ...EMPTY_CACHE }
})

const isPingingAll = ref(false)
const pingingChannels = ref(new Set<string | number>())
const pingError = ref('')
const refreshError = ref('')

// 渠道列表按协议记录首次加载状态，区分四种呈现：
// loaded=false 且 error 为空 → 加载中；loaded=false 且 error 非空 → 首次加载失败（错误+重试）；
// loaded=true → 已就绪（含空列表），此后的失败只写 refreshError，保留当前列表或空态。
type ChannelListStatus = { loaded: boolean; error: string }
const listStatusByType = ref<Record<ChannelType, ChannelListStatus>>({
  messages: { loaded: false, error: '' },
  chat: { loaded: false, error: '' },
  responses: { loaded: false, error: '' },
  gemini: { loaded: false, error: '' },
  images: { loaded: false, error: '' },
  vectors: { loaded: false, error: '' }
})
const incompletePlacement = ref<Partial<Record<ChannelType, string>>>({})
const readsByType: Partial<Record<ChannelType, Promise<string | undefined>>> = {}
let pingVisit = 0

watch(
  [activeTab, useDesktopActivity().isConsoleChannelsActive, () => useStatus().status.value.running],
  () => {
    pingVisit++
    isPingingAll.value = false
    pingingChannels.value.clear()
    pingError.value = ''
    refreshError.value = ''
  },
  { flush: 'sync' }
)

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
    const dashboard = await api.get<ChannelDashboardResponse>(`/api/messages/channels/dashboard?type=${tab}`)
    const existing = channelsByType.value[tab].channels
    channelsByType.value[tab] = {
      channels: mergeChannelsWithLocalData(dashboard.channels, existing),
      current: typeof dashboard.current === 'number' ? dashboard.current : channelsByType.value[tab].current
    }
    dashboardCache.value[tab] = {
      metrics: dashboard.metrics,
      stats: dashboard.stats,
      recentActivity: dashboard.recentActivity,
      subagentRecentActivity: dashboard.subagentRecentActivity ?? undefined
    }
    if (visit === pingVisit && tab === activeTab.value) refreshError.value = ''
    listStatusByType.value[tab] = { loaded: true, error: '' }
  } catch (e) {
    const msg = e instanceof Error ? e.message : String(e)
    // 网络层 TypeError 包装为友好提示
    const message = msg.includes('Failed to fetch')
      ? translate('adminApi.error.networkUnavailable', '服务未运行或网络不可达，请检查后端是否已启动')
      : msg
    if (visit === pingVisit && tab === activeTab.value) refreshError.value = message
    // 已成功加载过的协议保留 loaded=true，失败只体现为刷新提示，不回退到错误页或加载态。
    const previous = listStatusByType.value[tab]
    listStatusByType.value[tab] = { loaded: previous.loaded, error: previous.loaded ? '' : message }
    return message
  }
}

function readDashboard(tab: ChannelType) {
  return (readsByType[tab] ??= doRefresh(tab).finally(() => {
    delete readsByType[tab]
  }))
}

async function refreshChannels(tab: ChannelType = activeTab.value) {
  // 写入前发出的读取可能返回旧快照。等它发布后再读，同期完成的写入可共用下一次读取。
  if (readsByType[tab]) await readsByType[tab]
  return readDashboard(tab)
}

// 身份冲突后的动作只能基于成功刷新后的列表。失败时保留草稿，并交由原调用方显示实际错误。
async function refreshChannelsAfterConflict(tab: ChannelType) {
  const failure = await refreshChannels(tab)
  if (failure !== undefined) throw new Error(failure)
}

// ===== 频道 CRUD 操作 =====

/** 按下标取当前列表中的渠道 UID。界面以同一份列表渲染，取到的就是用户看到的渠道；旧网关无 UID 时返回 undefined。 */
function channelUidOf(channelType: ChannelType, channelId: number): string | undefined {
  return channelsByType.value[channelType].channels.find(ch => ch.index === channelId)?.channelUid || undefined
}

/**
 * 执行按下标定位的渠道写操作。后端返回渠道身份冲突（409）时说明列表已在别处变化、本次写入未执行：
 * 刷新列表并改抛可读提示，避免显示成通用失败；其余错误原样抛出。
 */
async function withConflictRefresh<T>(channelType: ChannelType, write: () => Promise<T>): Promise<T> {
  try {
    return await write()
  } catch (err) {
    if (!isChannelIdentityConflict(err)) throw err
    await refreshChannelsAfterConflict(channelType)
    throw new Error(translate('toast.channelListChanged', '渠道列表已变化，已刷新，请重试'))
  }
}

export type SaveChannelResult =
  | { success: true; messageKey: string }
  // 编辑保存遇到渠道身份冲突且列表已刷新：按打开时的 UID 在新列表中的下标，弹窗据此继续编辑同一渠道。
  | { success: false; conflict: 'relocated'; editingIndex: number }
  // 打开时的渠道 UID 已不在刷新后的列表中，调用方应关闭编辑弹窗并提示渠道已被删除。
  | { success: false; conflict: 'deleted' }

async function saveChannel(
  payload: Omit<Channel, 'index' | 'latency' | 'status'>,
  editingIndex: number | null,
  options?: { isQuickAdd?: boolean; expectedChannelUid?: string; editPatch?: Partial<Channel> },
  channelType: ChannelType = activeTab.value
): Promise<SaveChannelResult> {
  const typeApi = getChannelTypeApi(channelType)
  if (editingIndex !== null) {
    // 编辑弹窗打开期间列表仍会刷新，身份必须用打开时的渠道 UID，不能在保存时按下标重新查找。
    try {
      await typeApi.updateChannel(editingIndex, options?.editPatch ?? payload, options?.expectedChannelUid)
    } catch (err) {
      if (!isChannelIdentityConflict(err)) throw err
      await refreshChannelsAfterConflict(channelType)
      // 冲突后按打开时的 UID 在新列表重新定位：找到则交回新下标，表单与 Key 基线仍由弹窗持有打开时的快照。
      // 没有 UID 就不做定位，避免把「同为空」当成同一渠道。
      const openedUid = options?.expectedChannelUid
      const opened = openedUid
        ? channelsByType.value[channelType].channels.find(ch => ch.channelUid === openedUid)
        : undefined
      return opened
        ? { success: false, conflict: 'relocated', editingIndex: opened.index }
        : { success: false, conflict: 'deleted' }
    }
    await refreshChannels(channelType)
    return { success: true, messageKey: 'channelEditor.toast.updated' }
  }
  const placement = options?.isQuickAdd ? useChannelPlacementPreference().newChannelPlacement.value : undefined
  await typeApi.addChannel(payload)
  const refreshFailure = await refreshChannels(channelType)
  const added: SaveChannelResult = { success: true, messageKey: 'channelEditor.toast.added' }
  if (!placement) return added

  const enabled = channelsByType.value[channelType].channels.filter(ch => ch.status !== 'disabled')
  const matches = enabled.filter(ch => ch.name === payload.name)
  if (refreshFailure === undefined && matches.length === 1) {
    const [created] = matches
    const others = enabled
      .filter(ch => ch.index !== created.index)
      .sort((a, b) => (a.priority ?? a.index) - (b.priority ?? b.index))
    const ordered = placement === 'bottom' ? [...others, created] : [created, ...others]
    try {
      await typeApi.reorder(
        ordered.map(ch => ch.index),
        ordered.map(ch => ch.channelUid)
      )
      if (placement === 'top') await typeApi.promote(created.index, 300, created.channelUid || undefined)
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

async function deleteChannel(
  channelId: number,
  expectedChannelUid: string,
  channelType: ChannelType = activeTab.value
) {
  const typeApi = getChannelTypeApi(channelType)
  await withConflictRefresh(channelType, () => typeApi.deleteChannel(channelId, expectedChannelUid))
  await refreshChannels(channelType)
}

// 首次测速需要渠道身份。直接等当前 dashboard 读取，后续排队的轮询无需等待。
function firstDashboard(tab: ChannelType, visit: number) {
  if (dashboardCache.value[tab].stats) return
  return readDashboard(tab).then(error => {
    if (visit === pingVisit && error !== undefined) throw new Error(error)
  })
}

async function pingChannel(channelId: number, channelUID?: string) {
  const visit = pingVisit
  const tab = activeTab.value
  const key = channelUID || channelId
  if (isPingingAll.value || pingingChannels.value.has(key)) return
  pingingChannels.value.add(key)
  pingError.value = ''
  try {
    const first = firstDashboard(tab, visit)
    if (first) await first
    if (visit !== pingVisit) return
    const target = captureChannelPingTargets(channelsByType.value[tab].channels).get(channelId)
    if (!target || (channelUID && target.identity !== `uid:${channelUID}`)) return
    const result = await getChannelTypeApi(tab).pingChannel(channelId)
    if (visit !== pingVisit) return
    const current = uniqueChannelsByIdentity(channelsByType.value[tab].channels)
    const channel = resolveChannelPingTarget(current, target, channelId, result)
    if (!channel) return
    applyPingResult(channel, result, Date.now())
    return result
  } catch (error) {
    if (visit === pingVisit) {
      pingError.value = error instanceof Error ? error.message : String(error)
      throw error
    }
  } finally {
    if (visit === pingVisit) pingingChannels.value.delete(key)
  }
}

async function pingAllChannels() {
  if (isPingingAll.value || pingingChannels.value.size) return
  const visit = pingVisit
  const tab = activeTab.value
  isPingingAll.value = true
  pingError.value = ''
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
  } catch (error) {
    if (visit === pingVisit) {
      pingError.value = error instanceof Error ? error.message : String(error)
      throw error
    }
  } finally {
    if (visit === pingVisit) isPingingAll.value = false
  }
}

async function reorderChannels(order: number[], channelType: ChannelType = activeTab.value) {
  const typeApi = getChannelTypeApi(channelType)
  await withConflictRefresh(channelType, () =>
    typeApi.reorder(
      order,
      order.map(id => channelUidOf(channelType, id))
    )
  )
  await refreshChannels(channelType)
}

async function setChannelStatus(
  channelId: number,
  status: 'active' | 'suspended' | 'disabled',
  channelType: ChannelType = activeTab.value
) {
  const typeApi = getChannelTypeApi(channelType)
  await withConflictRefresh(channelType, () =>
    typeApi.setStatus(channelId, status, channelUidOf(channelType, channelId))
  )
  await refreshChannels(channelType)
}

async function resumeChannel(channelId: number, channelType: ChannelType = activeTab.value) {
  const typeApi = getChannelTypeApi(channelType)
  const uid = channelUidOf(channelType, channelId)
  const result = await withConflictRefresh(channelType, async () => {
    const resumed = await typeApi.resume(channelId, uid)
    await typeApi.setStatus(channelId, 'active', uid)
    return resumed
  })
  await refreshChannels(channelType)
  return result
}

async function promoteChannel(channelId: number, durationSeconds: number, channelType: ChannelType = activeTab.value) {
  const typeApi = getChannelTypeApi(channelType)
  await withConflictRefresh(channelType, () =>
    typeApi.promote(channelId, durationSeconds, channelUidOf(channelType, channelId))
  )
  await refreshChannels(channelType)
}

// ===== Key 管理 =====

async function addApiKey(channelId: number, key: string, channelType: ChannelType = activeTab.value) {
  const typeApi = getChannelTypeApi(channelType)
  await withConflictRefresh(channelType, () => typeApi.addApiKey(channelId, key, channelUidOf(channelType, channelId)))
  await refreshChannels(channelType)
}

async function removeApiKey(channelId: number, key: string, channelType: ChannelType = activeTab.value) {
  const typeApi = getChannelTypeApi(channelType)
  await withConflictRefresh(channelType, () =>
    typeApi.removeApiKey(channelId, key, channelUidOf(channelType, channelId))
  )
  await refreshChannels(channelType)
}

async function restoreApiKey(channelId: number, key: string, channelType: ChannelType = activeTab.value) {
  const typeApi = getChannelTypeApi(channelType)
  await withConflictRefresh(channelType, () =>
    typeApi.restoreApiKey(channelId, key, channelUidOf(channelType, channelId))
  )
  await refreshChannels(channelType)
}

async function moveApiKeyToTop(channelId: number, key: string, channelType: ChannelType = activeTab.value) {
  const typeApi = getChannelTypeApi(channelType)
  await withConflictRefresh(channelType, () =>
    typeApi.moveApiKeyToTop(channelId, key, channelUidOf(channelType, channelId))
  )
  await refreshChannels(channelType)
}

async function moveApiKeyToBottom(channelId: number, key: string, channelType: ChannelType = activeTab.value) {
  const typeApi = getChannelTypeApi(channelType)
  await withConflictRefresh(channelType, () =>
    typeApi.moveApiKeyToBottom(channelId, key, channelUidOf(channelType, channelId))
  )
  await refreshChannels(channelType)
}

export function useConsoleChannels() {
  return {
    // 状态
    activeTab,
    channelsByType,
    dashboardCache,
    isPingingAll,
    pingingChannels,
    pingError,
    refreshError,
    listStatusByType,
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
    moveApiKeyToBottom
  }
}
