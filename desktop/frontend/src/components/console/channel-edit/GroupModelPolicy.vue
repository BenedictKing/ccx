<script setup lang="ts">
import { computed, ref } from 'vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Loader2, RotateCcw, X } from 'lucide-vue-next'
import { useLanguage } from '@/composables/useLanguage'
import { useAdminApi } from '@/composables/useAdminApi'
import { maskApiKey } from '@/utils/api-key-mask'
import type { DisabledGroupModelInfo } from '@/services/admin-api'
import type { ManagedChannelType } from '@/utils/channel-type-api'
import { excludedSupportedModels, parseSupportedModelInput, withExcludedSupportedModels } from '@/utils/channel-dialog-state'
import { groupModelPolicyKey } from '@/utils/group-model-policy'

const props = withDefaults(defineProps<{
  supportedModelsText: string
  error?: string
  legacyRecords?: DisabledGroupModelInfo[]
  channelKind: ManagedChannelType
  channelId?: number
}>(), {
  legacyRecords: () => [],
})

const emit = defineEmits<{
  'update:supportedModelsText': [value: string]
}>()

const { t } = useLanguage()
const adminApi = useAdminApi()
const draft = ref('')
const busy = ref('')
const restoreError = ref('')
const localRestored = ref(new Set<string>())

const rules = computed(() => parseSupportedModelInput(props.supportedModelsText))
const disabledModels = computed(() => excludedSupportedModels(rules.value))
const visibleLegacy = computed(() => props.legacyRecords.filter(record => !localRestored.value.has(groupModelPolicyKey(record))))

function setDisabledModels(models: string[]) {
  emit('update:supportedModelsText', withExcludedSupportedModels(rules.value, models).join('\n'))
}

function addDraft() {
  if (!draft.value.trim()) return
  setDisabledModels([...disabledModels.value, draft.value])
  draft.value = ''
}

async function restore(record: DisabledGroupModelInfo) {
  const policyKey = groupModelPolicyKey(record)
  if (busy.value || props.channelId === undefined) return
  busy.value = policyKey
  restoreError.value = ''
  try {
    await adminApi.post(`/api/${props.channelKind}/channels/${props.channelId}/keys/group-model/restore`, {
      apiKey: record.key || undefined,
      quotaGroup: record.quotaGroup || undefined,
      model: record.model,
    })
    localRestored.value = new Set([...localRestored.value, policyKey])
  } catch (cause) {
    restoreError.value = cause instanceof Error ? cause.message : String(cause)
  } finally {
    busy.value = ''
  }
}
</script>

<template>
  <!-- 渠道即分组：禁用模型写入 supportedModels 的 ! 排除规则，随渠道保存；遗留的分组限制记录仍可恢复。 -->
  <div class="space-y-3 rounded-lg border border-border/60 bg-background/40 p-3">
    <div class="text-[10px] font-bold uppercase tracking-wider text-muted-foreground">
      {{ t('channelCard.groupModelPolicy') }}
    </div>
    <div class="flex gap-2">
      <Input v-model="draft" :placeholder="t('channelCard.groupModelPlaceholder')" class="h-9 text-xs" @keydown.enter.prevent="addDraft" />
      <Button type="button" size="sm" variant="outline" :disabled="!draft.trim()" @click="addDraft">
        {{ t('channelCard.disableModel') }}
      </Button>
    </div>
    <div v-if="disabledModels.length" class="flex flex-wrap gap-1.5">
      <span
        v-for="model in disabledModels"
        :key="model"
        class="inline-flex items-center gap-1 rounded-full border border-amber-500/30 bg-amber-500/10 px-2 py-0.5 text-xs"
      >
        {{ model }}
        <button
          type="button"
          class="text-muted-foreground hover:text-foreground"
          :aria-label="t('channelCard.restoreKey')"
          @click="setDisabledModels(disabledModels.filter(item => item !== model))"
        >
          <X class="h-3 w-3" />
        </button>
      </span>
    </div>
    <p class="text-[10px] leading-4" :class="error ? 'text-destructive' : 'text-muted-foreground'">
      {{ error || t('channelCard.groupModelHint') }}
    </p>

    <div v-if="visibleLegacy.length" class="space-y-2 border-t border-border/50 pt-2">
      <div class="text-[10px] font-medium text-amber-700 dark:text-amber-300">
        {{ t('channelCard.disabledGroupModels') }} ({{ visibleLegacy.length }})
      </div>
      <div v-for="record in visibleLegacy" :key="groupModelPolicyKey(record)" class="flex items-center justify-between gap-2 text-xs">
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
      <p v-if="restoreError" class="text-[10px] text-destructive">{{ restoreError }}</p>
    </div>
  </div>
</template>
