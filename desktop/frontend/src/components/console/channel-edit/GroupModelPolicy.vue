<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Loader2, RotateCcw } from 'lucide-vue-next'
import { useLanguage } from '@/composables/useLanguage'
import { useAdminApi } from '@/composables/useAdminApi'
import { maskApiKey } from '@/utils/api-key-mask'
import type { APIKeyConfig, DisabledGroupModelInfo, GroupModelMutationResponse } from '@/services/admin-api'
import type { ManagedChannelType } from '@/utils/channel-type-api'
import { groupModelPolicyKey, groupModelTargets } from '@/utils/group-model-policy'

const props = defineProps<{
  apiKeys: string[]
  apiKeyConfigs?: APIKeyConfig[]
  disabledGroupModels: DisabledGroupModelInfo[]
  channelKind: ManagedChannelType
  channelId: number
}>()

const { t } = useLanguage()
const adminApi = useAdminApi()
const selectedKey = ref('')
const modelName = ref('')
const busy = ref('')
const error = ref('')
const localDisabled = ref<DisabledGroupModelInfo[]>([])
const localRestored = ref(new Set<string>())

const targets = computed(() => groupModelTargets(props.apiKeys, props.apiKeyConfigs))

watch(targets, items => {
  if (!items.some(item => item.key === selectedKey.value)) selectedKey.value = items[0]?.key || ''
}, { immediate: true })

const visibleDisabled = computed(() => {
  const records = new Map<string, DisabledGroupModelInfo>()
  for (const record of [...props.disabledGroupModels, ...localDisabled.value]) {
    records.set(groupModelPolicyKey(record), record)
  }
  return [...records.values()].filter(record => !localRestored.value.has(groupModelPolicyKey(record)))
})

async function disableSelected() {
  const apiKey = selectedKey.value
  const model = modelName.value.trim()
  if (!apiKey || !model || busy.value) return
  busy.value = 'disable'
  error.value = ''
  try {
    const result = await adminApi.post<GroupModelMutationResponse>(
      `/api/${props.channelKind}/channels/${props.channelId}/keys/group-model/disable`,
      { apiKey, model }
    )
    const record: DisabledGroupModelInfo = {
      quotaGroup: result.quotaGroup,
      key: result.quotaGroup ? undefined : apiKey,
      model: result.model,
      disabledAt: new Date().toISOString(),
    }
    const policyKey = groupModelPolicyKey(record)
    localDisabled.value = [...localDisabled.value.filter(item => groupModelPolicyKey(item) !== policyKey), record]
    localRestored.value.delete(policyKey)
    modelName.value = ''
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : String(cause)
  } finally {
    busy.value = ''
  }
}

async function restore(record: DisabledGroupModelInfo) {
  const policyKey = groupModelPolicyKey(record)
  if (busy.value) return
  busy.value = policyKey
  error.value = ''
  try {
    await adminApi.post(`/api/${props.channelKind}/channels/${props.channelId}/keys/group-model/restore`, {
      apiKey: record.key || undefined,
      quotaGroup: record.quotaGroup || undefined,
      model: record.model,
    })
    localRestored.value = new Set([...localRestored.value, policyKey])
    localDisabled.value = localDisabled.value.filter(item => groupModelPolicyKey(item) !== policyKey)
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : String(cause)
  } finally {
    busy.value = ''
  }
}
</script>

<template>
  <!-- 只按额度组设置限制；遗留的单 Key 限制记录仍可恢复。 -->
  <div v-if="targets.length || visibleDisabled.length" class="space-y-3 rounded-lg border border-border/60 bg-background/40 p-3">
    <div class="text-[10px] font-bold uppercase tracking-wider text-muted-foreground">
      {{ t('channelCard.groupModelPolicy') }}
    </div>
    <div v-if="targets.length" class="grid gap-2 sm:grid-cols-[1fr_1fr_auto]">
      <select v-model="selectedKey" :aria-label="t('channelCard.groupModelTarget')" class="h-9 rounded-md border border-input bg-background px-2 text-xs">
        <option v-for="target in targets" :key="target.key" :value="target.key">
          {{ t('channelCard.groupModelTargetGroup', { group: target.quotaGroup, count: String(target.keyCount) }) }}
        </option>
      </select>
      <Input v-model="modelName" :placeholder="t('channelCard.groupModelPlaceholder')" class="h-9 text-xs" @keydown.enter.prevent="disableSelected" />
      <Button type="button" size="sm" variant="outline" :disabled="!selectedKey || !modelName.trim() || !!busy" @click="disableSelected">
        <Loader2 v-if="busy === 'disable'" class="h-3.5 w-3.5 animate-spin" />
        {{ t('channelCard.disableModel') }}
      </Button>
    </div>
    <p v-if="error" class="text-[10px] text-destructive">{{ error }}</p>
    <div v-if="visibleDisabled.length" class="space-y-2" :class="{ 'border-t border-border/50 pt-2': targets.length }">
      <div class="text-[10px] font-medium text-amber-700 dark:text-amber-300">
        {{ t('channelCard.disabledGroupModels') }} ({{ visibleDisabled.length }})
      </div>
      <div v-for="record in visibleDisabled" :key="groupModelPolicyKey(record)" class="flex items-center justify-between gap-2 text-xs">
        <div class="flex min-w-0 items-center gap-1.5">
          <span class="rounded bg-secondary px-1.5 py-0.5">{{ record.quotaGroup || t('channelCard.independentKey') }}</span>
          <code v-if="!record.quotaGroup && record.key" class="text-muted-foreground">{{ maskApiKey(record.key) }}</code>
          <span class="font-medium">{{ record.model }}</span>
        </div>
        <Button type="button" size="sm" variant="outline" :disabled="!!busy" @click="restore(record)">
          <Loader2 v-if="busy === groupModelPolicyKey(record)" class="h-3 w-3 animate-spin" />
          <RotateCcw v-else class="h-3 w-3" />
          {{ t('channelCard.restoreKey') }}
        </Button>
      </div>
    </div>
  </div>
</template>
