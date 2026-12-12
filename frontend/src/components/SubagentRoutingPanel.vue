<template>
  <div class="subagent-panel">
    <ChannelActivityGradientDefs />
    <template v-if="loading && !channels.length">
      <section class="sa-toolbar">
        <slot name="leading" />
      </section>
      <v-skeleton-loader type="list-item-three-line" class="sa-skeleton" />
    </template>
    <template v-else>
      <section class="sa-toolbar">
        <slot name="leading" />
        <v-text-field
          v-model="searchQuery"
          density="compact"
          variant="outlined"
          :placeholder="t('orchestration.searchPlaceholder')"
          :aria-label="t('orchestration.searchPlaceholder')"
          prepend-inner-icon="mdi-magnify"
          clearable
          hide-details
          single-line
          :disabled="saving || loading"
          class="sa-search"
        />
      </section>
      <v-alert
        v-if="errorMessage"
        type="error"
        variant="tonal"
        density="comfortable"
        class="sa-alert"
        closable
        @click:close="errorMessage = ''"
      >
        {{ errorMessage }}
      </v-alert>

      <v-divider />
      <div class="sa-list-wrap">
        <div class="sa-sequence-toolbar">
          <div class="text-subtitle-2 text-medium-emphasis d-flex align-center flex-shrink-0 text-no-wrap">
            <v-icon size="small" class="mr-1" color="success">mdi-play-circle</v-icon>
            {{ t('subagentRouting.channelSequence') }}
            <v-chip size="x-small" class="ml-2">{{ enabledCount }}/{{ channels.length }}</v-chip>
          </div>
          <div class="d-flex align-center ga-2">
            <span class="text-caption text-medium-emphasis">{{ t('orchestration.dragHint') }}</span>
            <v-progress-circular v-if="saving" indeterminate size="16" width="2" color="primary" />
            <v-btn
              v-if="!activated"
              color="primary"
              variant="flat"
              size="small"
              class="sa-btn sa-btn--primary"
              :disabled="!canActivate"
              @click="persist"
            >
              {{ t('subagentRouting.activate') }}
            </v-btn>
          </div>
        </div>
        <div v-if="!usableCount" class="sa-notice sa-notice--warn">
          <v-icon size="small" class="sa-notice__icon">mdi-alert</v-icon>
          <span>{{ t('subagentRouting.noEnabled') }}</span>
        </div>

        <draggable
          v-model="channels"
          item-key="channelUid"
          handle=".drag-handle"
          ghost-class="ghost"
          :disabled="searchActive || saving || loading"
          class="sa-list"
          @start="dragging = true"
          @end="dragging = false"
          @change="persist"
        >
          <template #item="{ element, index }">
            <div
              v-show="matchesSearch(element)"
              class="sa-row"
              :class="{ 'sa-row--off': !element.enabled, 'sa-row--paused': element.status === 'suspended' }"
            >
              <ChannelActivityBars :bars="getActivityBars(element.channelIndex)" />
              <span
                class="sa-drag drag-handle"
                :title="t('subagentRouting.priorityHint')"
                :aria-label="t('subagentRouting.priorityHint')"
              >
                <v-icon size="small">mdi-drag-vertical</v-icon>
              </span>
              <span class="sa-rank">{{ index + 1 }}</span>
              <div class="sa-row__body">
                <div class="sa-row__title">
                  <span class="sa-name">{{ element.channelName }}</span>
                  <ChannelGroupMultiplierChip :channel="element" />
                  <v-chip
                    v-if="element.status === 'suspended'"
                    size="x-small"
                    color="warning"
                    variant="tonal"
                    class="sa-badge sa-badge--warn"
                  >
                    {{ t('status.paused') }}
                  </v-chip>
                </div>
              </div>
              <div class="sa-row__tools">
                <div class="sa-toggle" :title="t('subagentRouting.channelEnabled')">
                  <span class="sa-toggle__text">{{ t('subagentRouting.enabledShort') }}</span>
                  <v-switch
                    v-model="element.enabled"
                    color="primary"
                    density="compact"
                    hide-details
                    inset
                    :disabled="saving || loading"
                    :aria-label="t('subagentRouting.channelEnabled')"
                    @update:model-value="persist"
                  />
                </div>
              </div>
            </div>
          </template>
        </draggable>

        <div v-if="!channels.length" class="sa-empty">{{ t('subagentRouting.noChannels') }}</div>
      </div>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import draggable from 'vuedraggable'
import {
  api,
  ApiError,
  type Channel,
  type ChannelRecentActivity,
  type SubagentRoutingChannelView,
  type SubagentRoutingView,
  type TextChannelKind
} from '../services/api'
import { useI18n } from '../i18n'
import { useGlobalTick } from '../composables/useGlobalTick'
import { useChannelActivity } from '../composables/useChannelActivity'
import ChannelGroupMultiplierChip from './channel-orchestration/ChannelGroupMultiplierChip.vue'
import ChannelActivityGradientDefs from './channel-orchestration/ChannelActivityGradientDefs.vue'
import ChannelActivityBars from './channel-orchestration/ChannelActivityBars.vue'

const props = defineProps<{
  channelType: TextChannelKind
  availableChannels?: Channel[]
  dashboardRecentActivity?: ChannelRecentActivity[]
}>()
const emit = defineEmits<{ success: [message: string]; error: [message: string] }>()
const { t } = useI18n()
const loading = ref(false)
const saving = ref(false)
const activated = ref(false)
const revision = ref('')
const channels = ref<SubagentRoutingChannelView[]>([])
const searchQuery = ref('')
const errorMessage = ref('')
const dragging = ref(false)
let requestSequence = 0
let pendingLoad = 0
let latestView: SubagentRoutingView | undefined

const recentActivity = ref<ChannelRecentActivity[]>([])
const activityUpdateTick = ref(0)
watch(
  () => props.dashboardRecentActivity,
  activity => {
    recentActivity.value = activity ?? []
  },
  { immediate: true }
)
const { getActivityBars } = useChannelActivity(recentActivity, activityUpdateTick)
const activityTick = useGlobalTick(2000, 'SubagentRouting-activity')
activityTick.onTick(() => {
  activityUpdateTick.value++
})

const enabledCount = computed(() => channels.value.filter(channel => channel.enabled).length)
// 暂停渠道不会被调度，无可调度渠道时子代理请求按普通请求改用普通渠道
const usableCount = computed(
  () => channels.value.filter(channel => channel.enabled && channel.status === 'active').length
)
const searchActive = computed(() => Boolean(searchQuery.value?.trim()))
// 加载失败时没有服务端视图，禁止把空策略写回。
const canPersist = computed(() => Boolean(latestView) && !loading.value && !saving.value)
const canActivate = computed(() => canPersist.value && !activated.value)

// 备用池不属于子代理选择空间；保存时只写回可见渠道。
function viewChannels(view: SubagentRoutingView) {
  return (view.channels || [])
    .filter(channel => channel.status !== 'disabled')
    .map(channel => ({
      ...channel,
      enabled: view.policy.channels.find(entry => entry.channelUid === channel.channelUid)?.enabled ?? channel.enabled
    }))
}

function applyView(view: SubagentRoutingView) {
  latestView = view
  activated.value = view.activated
  revision.value = view.revision
  channels.value = viewChannels(view)
  errorMessage.value = ''
}

async function load(background = false) {
  // 拖拽中刷新会替换列表并打断拖拽；保存中的结果以保存响应为准。
  if (background && (pendingLoad || saving.value || dragging.value)) return
  const sequence = ++requestSequence
  pendingLoad = sequence
  if (!background) loading.value = true
  try {
    const view = await api.getSubagentRouting(props.channelType)
    if (sequence === requestSequence) applyView(view)
  } catch (error) {
    if (sequence === requestSequence && !background)
      errorMessage.value = error instanceof Error ? error.message : String(error)
  } finally {
    if (pendingLoad === sequence) {
      pendingLoad = 0
      loading.value = false
    }
  }
}

function matchesSearch(channel: SubagentRoutingChannelView) {
  const query = searchQuery.value?.trim().toLowerCase()
  return (
    !query || channel.channelName.toLowerCase().includes(query) || channel.serviceType.toLowerCase().includes(query)
  )
}

function policyChannels(list: SubagentRoutingChannelView[]) {
  return list.map(channel => ({ channelUid: channel.channelUid, enabled: channel.enabled }))
}

function currentPolicy() {
  return { channels: policyChannels(channels.value) }
}

function policyChanged() {
  const saved = latestView ? { channels: policyChannels(viewChannels(latestView)) } : undefined
  return JSON.stringify(currentPolicy()) !== JSON.stringify(saved)
}

// 与普通请求排序一致：拖拽和开关变更后立即写回完整可见策略。
async function persist() {
  if (!canPersist.value || (activated.value && !policyChanged())) return
  const sequence = ++requestSequence
  const wasActivated = activated.value
  saving.value = true
  errorMessage.value = ''
  try {
    const view = await api.updateSubagentRouting(props.channelType, revision.value, currentPolicy())
    if (sequence !== requestSequence) return
    applyView(view)
    if (!wasActivated) emit('success', t('subagentRouting.saved'))
  } catch (error) {
    if (sequence !== requestSequence) return
    let message = error instanceof Error ? error.message : String(error)
    let restored = false
    if (
      error instanceof ApiError &&
      error.status === 409 &&
      typeof error.details === 'object' &&
      error.details !== null &&
      (error.details as { code?: unknown }).code === 'SUBAGENT_ROUTING_CONFLICT'
    ) {
      try {
        const view = await api.getSubagentRouting(props.channelType)
        if (sequence !== requestSequence) return
        applyView(view)
        restored = true
      } catch {
        // 读回失败时退回最近一次服务端视图，后台刷新会继续重试。
      }
      if (sequence !== requestSequence) return
      message = t('subagentRouting.conflictHint')
    }
    // 保存失败回滚到服务端视图，避免界面顺序与实际调度不一致。
    if (!restored && latestView) applyView(latestView)
    errorMessage.value = message
    emit('error', message)
  } finally {
    saving.value = false
  }
}

watch(
  () => props.channelType,
  () => {
    searchQuery.value = ''
    channels.value = []
    latestView = undefined
    void load()
  },
  { immediate: true }
)
// 只在影响子代理视图的渠道字段变化时后台刷新，dashboard 轮询换新数组本身不触发读取。
const channelSignature = computed(() =>
  JSON.stringify(
    (props.availableChannels ?? []).map(channel => [
      channel.channelUid,
      channel.name,
      channel.serviceType,
      channel.status,
      channel.priority,
      channel.siteGroup,
      channel.groupMultiplier
    ])
  )
)
watch(channelSignature, () => {
  void load(true)
})
</script>

<style scoped>
/* Neo-brutalism, the same system as the regular channel orchestration tab. */
.subagent-panel {
  --sa-ink: rgb(var(--v-theme-on-surface));
  --sa-edge: 2px solid var(--sa-ink);
  --sa-shadow: 4px 4px 0 0 var(--sa-ink);
  position: relative;
  margin: 0 0 24px;
  background: transparent;
  border: 0;
  box-shadow: none;
  overflow: visible;
}
.v-theme--dark .subagent-panel {
  --sa-ink: rgba(255, 255, 255, 0.78);
}
.v-theme--dark .sa-toggle__text {
  color: rgba(var(--v-theme-on-surface), 0.82);
}

/* Shared retro badge */
.sa-badge.v-chip {
  border: 1px solid var(--sa-ink);
  border-radius: 0 !important;
  height: 22px;
  font-size: 0.75rem;
  letter-spacing: 0;
}
.sa-badge--warn.v-chip {
  color: rgb(var(--v-theme-warning));
  border-color: rgb(var(--v-theme-warning));
  background: rgba(var(--v-theme-warning), 0.12) !important;
}

/* Buttons */
.sa-btn.v-btn {
  border: var(--sa-edge);
  border-radius: 0;
  box-shadow: 3px 3px 0 0 var(--sa-ink);
  letter-spacing: 0;
}
.sa-btn.v-btn:hover {
  transform: translate(-1px, -1px);
  box-shadow: 4px 4px 0 0 var(--sa-ink);
}
.sa-btn.v-btn:active {
  transform: translate(2px, 2px);
  box-shadow: none;
}
.sa-btn--primary.v-btn {
  color: #fff;
}

/* Notices */
.sa-notice {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  margin: 0 0 12px;
  padding: 10px 12px;
  border: var(--sa-edge);
  box-shadow: var(--sa-shadow);
  font-size: 0.8125rem;
  line-height: 1.5;
  background: rgba(var(--v-theme-info), 0.08);
}
.sa-notice--warn {
  background: rgba(var(--v-theme-warning), 0.12);
}
.sa-notice__icon {
  flex: 0 0 auto;
  margin-top: 2px;
}
.sa-alert.v-alert {
  margin: 0 0 12px;
  border: var(--sa-edge);
  border-radius: 0;
  box-shadow: var(--sa-shadow);
}
.sa-skeleton {
  padding: 20px;
}

/* Toolbar: mode toggle + search */
.sa-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  padding: 12px 0;
}
.sa-sequence-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 8px;
}
.sa-search {
  width: clamp(220px, 28vw, 320px);
  max-width: 100%;
  flex: 0 1 auto;
}
/* Channel list */
.sa-list-wrap {
  padding: 12px 0 8px;
}
.sa-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}
.sa-row {
  position: relative;
  display: grid;
  grid-template-columns: 28px 28px minmax(0, 1fr) auto;
  align-items: center;
  gap: 6px;
  height: 60px;
  min-height: 60px;
  margin: 2px;
  padding: 10px 12px;
  background: rgb(var(--v-theme-surface));
  border: var(--sa-edge);
  box-shadow: var(--sa-shadow);
  overflow: hidden;
  transition:
    transform 0.1s ease,
    box-shadow 0.1s ease,
    background-color 0.1s ease,
    opacity 0.1s ease;
}
.sa-row:hover {
  transform: translate(-2px, -2px);
  box-shadow: 6px 6px 0 0 var(--sa-ink);
  background: rgba(var(--v-theme-primary), 0.06);
}
/* 与普通请求页签的暂停行共用同一组状态色变量，不另立一套配色 */
.sa-row--paused {
  background: var(--ccx-channel-row-suspended-bg);
  border-color: var(--ccx-channel-row-suspended-border);
  box-shadow: var(--ccx-channel-row-shadow);
}
.sa-row--paused:hover {
  background: var(--ccx-channel-row-suspended-hover-bg);
  box-shadow: var(--ccx-channel-row-shadow-hover);
}
.sa-row--off {
  opacity: 0.58;
}
.ghost {
  opacity: 0.5;
  background: rgba(var(--v-theme-primary), 0.18);
  border: 2px dashed rgb(var(--v-theme-primary));
  box-shadow: none;
}

.sa-drag {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  cursor: grab;
  color: rgba(var(--v-theme-on-surface), 0.82);
}
.sa-drag:hover {
  background: rgba(var(--v-theme-primary), 0.18);
}
.sa-drag:active {
  cursor: grabbing;
}
.sa-rank {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border: var(--sa-edge);
  background: rgb(var(--v-theme-primary));
  color: #fff;
  font-size: 0.75rem;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}
.sa-drag,
.sa-rank,
.sa-row__body,
.sa-row__tools {
  position: relative;
  z-index: 1;
}
.sa-row__body {
  min-width: 0;
  min-height: 36px;
  display: flex;
  flex-direction: column;
  justify-content: center;
}
.sa-row__title {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  min-width: 0;
}
.sa-name {
  font-size: 0.875rem;
  font-weight: 700;
  color: rgb(var(--v-theme-on-surface));
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.sa-row__tools {
  display: flex;
  align-items: center;
}
.sa-toggle {
  display: flex;
  align-items: center;
  gap: 8px;
}
.sa-toggle__text {
  font-size: 0.75rem;
  font-weight: 700;
  color: rgba(var(--v-theme-on-surface), 0.72);
  white-space: nowrap;
}
.sa-toggle :deep(.v-switch__track) {
  border-radius: 0 !important;
  border: var(--sa-edge);
}
.sa-toggle :deep(.v-switch__thumb) {
  border-radius: 0 !important;
}

.sa-empty {
  padding: 34px 16px;
  text-align: center;
  font-size: 0.8125rem;
  color: rgba(var(--v-theme-on-surface), 0.62);
  border: 2px dashed var(--sa-ink);
}

@media (max-width: 700px) {
  .sa-toolbar {
    flex-direction: column;
    align-items: stretch;
    gap: 8px;
  }
  .sa-search {
    width: 100%;
  }
  .sa-row {
    grid-template-columns: 26px 28px minmax(0, 1fr) auto;
    gap: 8px;
    padding: 9px;
  }
  .sa-row__body {
    min-height: 0;
  }
  .sa-row__tools {
    justify-content: flex-end;
  }
  .sa-toggle__text {
    display: none;
  }
  .sa-row:hover {
    transform: none;
  }
}
@media (prefers-reduced-motion: reduce) {
  .sa-row,
  .sa-btn.v-btn {
    transition: none;
  }
  .sa-row:hover,
  .sa-btn.v-btn:hover {
    transform: none;
  }
}
</style>
