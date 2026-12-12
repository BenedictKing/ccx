<template>
  <SubagentRoutingPanel
    v-if="isSubagentTab"
    :channel-type="channelType as TextChannelKind"
    :available-channels="channelStore.currentChannelsData.channels"
    :dashboard-recent-activity="channelStore.currentDashboardSubagentRecentActivity"
    v-bind="$attrs"
  >
    <template #leading>
      <RoutingModeToggle :model-value="routingMode" @update:model-value="changeMode" />
    </template>
  </SubagentRoutingPanel>

  <v-skeleton-loader v-else-if="channelStore.currentLoadState === 'loading'" type="list-item-three-line" class="pa-6" />

  <v-card v-else-if="channelStore.currentLoadState === 'error'" elevation="2" class="text-center pa-12" rounded="lg">
    <v-icon size="60" color="error" class="mb-4">mdi-alert-circle-outline</v-icon>
    <div class="text-h5 mb-2">{{ t('channels.load.failed') }}</div>
    <div class="text-body-2 text-medium-emphasis mb-6" role="alert">{{ channelStore.currentLoadError }}</div>
    <v-btn color="primary" size="large" prepend-icon="mdi-refresh" variant="elevated" @click="retryChannels">
      {{ t('channels.load.retry') }}
    </v-btn>
  </v-card>

  <ChannelOrchestration
    v-else-if="channelStore.currentChannelsData.channels.length"
    :channels="channelStore.currentChannelsData.channels"
    :current-channel-index="channelStore.currentChannelsData.current"
    :channel-type="channelType"
    :dashboard-metrics="channelStore.currentDashboardMetrics"
    :dashboard-stats="channelStore.currentDashboardStats"
    :dashboard-recent-activity="channelStore.currentDashboardRecentActivity"
    class="mb-6"
    v-bind="$attrs"
  >
    <template v-if="supportsSubagentRouting" #leading>
      <RoutingModeToggle :model-value="routingMode" @update:model-value="changeMode" />
    </template>
  </ChannelOrchestration>

  <v-alert v-if="showRefreshFailure" type="warning" variant="tonal" density="compact" class="mb-4" role="status">
    {{ t('channels.load.refreshFailed') }}
  </v-alert>

  <v-card
    v-if="!isSubagentTab && channelStore.currentLoadState === 'empty'"
    elevation="2"
    class="text-center pa-12"
    rounded="lg"
  >
    <v-avatar size="120" color="primary" class="mb-6">
      <v-icon size="60" color="white">mdi-rocket-launch</v-icon>
    </v-avatar>
    <div class="text-h4 mb-4 font-weight-bold">{{ t('channels.empty.title') }}</div>
    <div class="text-subtitle-1 text-medium-emphasis mb-8">
      {{ t('channels.empty.description') }}
    </div>
    <v-btn color="primary" size="x-large" prepend-icon="mdi-plus" variant="elevated" @click="emitAddChannel">
      {{ t('channels.empty.button') }}
    </v-btn>
  </v-card>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useChannelStore } from '@/stores/channel'
import { useDialogStore } from '@/stores/dialog'
import ChannelOrchestration from '@/components/ChannelOrchestration.vue'
import SubagentRoutingPanel from '@/components/SubagentRoutingPanel.vue'
import RoutingModeToggle, { type RoutingMode } from '@/components/RoutingModeToggle.vue'
import { channelKindFromRoute, type TextChannelKind } from '@/services/api'
import { useI18n } from '@/i18n'

const props = defineProps<{ type: string }>()
const channelType = computed(() => channelKindFromRoute(props.type))
const supportsSubagentRouting = computed(() => ['messages', 'chat', 'responses', 'gemini'].includes(props.type))
const route = useRoute()
const router = useRouter()
const isSubagentTab = computed(() => supportsSubagentRouting.value && route.query.tab === 'subagent')
const routingMode = computed<RoutingMode>(() => (isSubagentTab.value ? 'subagent' : 'regular'))
const changeMode = (value: RoutingMode) => {
  const query = { ...route.query }
  if (value === 'subagent') query.tab = 'subagent'
  else delete query.tab
  void router.replace({ query })
}

const channelStore = useChannelStore()
const dialogStore = useDialogStore()
const { t } = useI18n()
const showRefreshFailure = computed(
  () =>
    !isSubagentTab.value &&
    ['ready', 'empty'].includes(channelStore.currentLoadState) &&
    !channelStore.lastRefreshSuccess
)
const retryChannels = async () => {
  try {
    await channelStore.refreshChannels()
  } catch {
    // 初次加载的错误由列表错误态展示，重试按钮只负责发起读取。
  }
}
const emitAddChannel = () => dialogStore.openAddChannelModal()
</script>
