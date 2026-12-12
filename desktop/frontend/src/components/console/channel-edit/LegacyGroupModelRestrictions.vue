<script setup lang="ts">
import { computed, ref } from 'vue'
import { Button } from '@/components/ui/button'
import { Loader2, RotateCcw } from 'lucide-vue-next'
import { useLanguage } from '@/composables/useLanguage'
import { useAdminApi } from '@/composables/useAdminApi'
import { maskApiKey } from '@/utils/api-key-mask'
import type { DisabledGroupModelInfo } from '@/services/admin-api'
import type { ManagedChannelType } from '@/utils/channel-type-api'
import { groupModelPolicyKey } from '@/utils/group-model-policy'

const props = defineProps<{
  records: DisabledGroupModelInfo[]
  channelKind: ManagedChannelType
  channelId?: number
}>()

const { t } = useLanguage()
const adminApi = useAdminApi()
const busy = ref('')
const error = ref('')
const localRestored = ref(new Set<string>())

const visible = computed(() => props.records.filter(record => !localRestored.value.has(groupModelPolicyKey(record))))

async function restore(record: DisabledGroupModelInfo) {
  const policyKey = groupModelPolicyKey(record)
  if (busy.value || props.channelId === undefined) return
  busy.value = policyKey
  error.value = ''
  try {
    await adminApi.post(`/api/${props.channelKind}/channels/${props.channelId}/keys/group-model/restore`, {
      apiKey: record.key || undefined,
      quotaGroup: record.quotaGroup || undefined,
      model: record.model
    })
    localRestored.value = new Set([...localRestored.value, policyKey])
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : String(cause)
  } finally {
    busy.value = ''
  }
}
</script>

<template>
  <!-- 旧版分组模型限制：界面不再新建，禁用模型改用"支持的模型"的 ! 排除规则；遗留记录仅展示并可恢复。 -->
  <div v-if="visible.length" class="mt-4 space-y-2 rounded-xl border border-amber-500/30 bg-amber-500/5 p-4">
    <div class="text-[10px] font-medium text-amber-700 dark:text-amber-300">
      {{ t('channelCard.disabledGroupModels') }} ({{ visible.length }})
    </div>
    <div
      v-for="record in visible"
      :key="groupModelPolicyKey(record)"
      class="flex items-center justify-between gap-2 text-xs"
    >
      <div class="flex min-w-0 items-center gap-1.5">
        <span class="rounded bg-secondary px-1.5 py-0.5">{{
          record.quotaGroup || t('channelCard.independentKey')
        }}</span>
        <code v-if="!record.quotaGroup && record.key" class="text-muted-foreground">{{ maskApiKey(record.key) }}</code>
        <span class="font-medium">{{ record.model }}</span>
      </div>
      <Button type="button" size="sm" variant="outline" :disabled="!!busy" @click="restore(record)">
        <Loader2 v-if="busy === groupModelPolicyKey(record)" class="h-3 w-3 animate-spin" />
        <RotateCcw v-else class="h-3 w-3" />
        {{ t('channelCard.restoreKey') }}
      </Button>
    </div>
    <p v-if="error" class="text-[10px] text-destructive">{{ error }}</p>
  </div>
</template>
