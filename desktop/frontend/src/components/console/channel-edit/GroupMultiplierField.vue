<script setup lang="ts">
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useLanguage } from '@/composables/useLanguage'

defineProps<{
  groupMultiplier?: number | null
  managedMultiplier?: boolean
  siteGroup?: string
  error?: string
}>()

const emit = defineEmits<{
  'update:groupMultiplier': [number | null]
}>()

const { t } = useLanguage()

function updateMultiplier(value: string | number | undefined) {
  emit('update:groupMultiplier', value == null || value === '' ? null : Number(value))
}
</script>

<template>
  <!-- 渠道级分组倍率：一个渠道对应一个分组和倍率，不同分组拆分为独立渠道。 -->
  <div class="space-y-1.5">
    <div class="flex items-center gap-2">
      <Label class="text-xs font-semibold text-muted-foreground">{{ t('channelEditor.auth.groupMultiplier') }}</Label>
      <span v-if="siteGroup" class="rounded-full border border-border bg-secondary/60 px-2 py-0.5 text-[10px] font-semibold">
        {{ t('channelEditor.group.siteGroup') }}: {{ siteGroup }}
      </span>
    </div>
    <Input
      :model-value="groupMultiplier ?? ''"
      :readonly="managedMultiplier"
      type="number"
      min="0"
      step="any"
      class="h-9 max-w-40"
      :class="{ 'border-destructive': error }"
      @update:model-value="updateMultiplier"
    />
    <p v-if="error" class="text-[10px] text-destructive">{{ error }}</p>
    <p class="text-[10px] leading-4 text-muted-foreground">
      {{ managedMultiplier ? t('channelEditor.group.managedHint') : t('channelEditor.auth.groupMultiplierHint') }}
      {{ t('channelEditor.group.splitHint') }}
    </p>
  </div>
</template>
