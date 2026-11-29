<script setup lang="ts">
import { Input } from '@/components/ui/input'
import { useLanguage } from '@/composables/useLanguage'
import type { APIKeyConfig, DisabledGroupModelInfo } from '@/services/admin-api'
import type { ManagedChannelType } from '@/utils/channel-type-api'
import GroupModelPolicy from './GroupModelPolicy.vue'

withDefaults(defineProps<{
  groupMultiplier?: number | null
  managedMultiplier?: boolean
  siteGroup?: string
  error?: string
  channelKind: ManagedChannelType
  channelId?: number
  apiKeys?: string[]
  apiKeyConfigs?: APIKeyConfig[]
  disabledGroupModels?: DisabledGroupModelInfo[]
}>(), {
  apiKeys: () => [],
  disabledGroupModels: () => [],
})

const emit = defineEmits<{
  'update:groupMultiplier': [number | null]
}>()

const { t } = useLanguage()

function updateMultiplier(value: string | number | undefined) {
  emit('update:groupMultiplier', value == null || value === '' ? null : Number(value))
}
</script>

<template>
  <section class="space-y-3 rounded-xl border bg-card/40 p-5 shadow-xs" :class="error ? 'border-destructive/40' : 'border-border/60'">
    <div class="flex items-center justify-between gap-3 border-b border-border/40 pb-2">
      <h4 class="text-xs font-bold uppercase tracking-wider text-primary">
        {{ t('channelEditor.group.title') }}
      </h4>
      <span v-if="siteGroup" class="rounded-full border border-border bg-secondary/60 px-2 py-0.5 text-[10px] font-semibold">
        {{ t('channelEditor.group.siteGroup') }}: {{ siteGroup }}
      </span>
    </div>

    <label class="block space-y-1 text-xs">
      <span>{{ t('channelEditor.auth.groupMultiplier') }}</span>
      <Input
        :model-value="groupMultiplier ?? ''"
        :readonly="managedMultiplier"
        type="number"
        min="0"
        step="any"
        class="max-w-40"
        @update:model-value="updateMultiplier"
      />
    </label>
    <p v-if="error" class="text-[10px] text-destructive">{{ error }}</p>
    <p class="text-xs text-muted-foreground">
      {{ managedMultiplier ? t('channelEditor.group.managedHint') : t('channelEditor.auth.groupMultiplierHint') }}
    </p>
    <p class="rounded-lg border border-primary/20 bg-primary/5 px-3 py-2 text-xs text-foreground/80">
      {{ t('channelEditor.group.splitHint') }}
    </p>
    <!-- 已有限制记录始终可恢复；新增限制需要已保存渠道和至少一个 Key。 -->
    <GroupModelPolicy
      v-if="channelId !== undefined && (apiKeys.length || disabledGroupModels.length)"
      :api-keys="apiKeys"
      :api-key-configs="apiKeyConfigs"
      :disabled-group-models="disabledGroupModels"
      :channel-kind="channelKind"
      :channel-id="channelId"
    />
  </section>
</template>
