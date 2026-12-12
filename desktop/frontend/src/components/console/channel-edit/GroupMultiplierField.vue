<script setup lang="ts">
import { ref, watch } from 'vue'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useAdminApi } from '@/composables/useAdminApi'
import { useLanguage } from '@/composables/useLanguage'
import type { SiteAccount } from '../../../../../../frontend/src/services/api-types'

// 与后端 config.DefaultUSDToCNYRate 保持一致：未设置充值汇率时的折算汇率。
const DEFAULT_RECHARGE_RATE = 6.8

const props = defineProps<{
  groupMultiplier?: number | null
  rechargeRate?: number | null
  managedMultiplier?: boolean
  siteGroup?: string
  siteAccountUid?: string
  error?: string
  rechargeRateError?: string
}>()

const emit = defineEmits<{
  'update:groupMultiplier': [number | null]
  'update:rechargeRate': [number | null]
}>()

const { t } = useLanguage()
const api = useAdminApi()

// 站点公示充值价格只作参考：展示并提供一键采用，不自动写入渠道。
const siteRechargePrice = ref<number | null>(null)
watch(
  () => props.siteAccountUid,
  async uid => {
    siteRechargePrice.value = null
    if (!uid) return
    try {
      const { accounts } = await api.get<{ accounts: SiteAccount[] }>('/api/siteaccess/accounts')
      if (props.siteAccountUid !== uid) return
      siteRechargePrice.value = accounts.find(account => account.uid === uid)?.siteRechargePrice ?? null
    } catch {
      // 参考值读取失败不影响渠道编辑。
    }
  },
  { immediate: true }
)

function toOptionalNumber(value: string | number | undefined) {
  return value == null || value === '' ? null : Number(value)
}
</script>

<template>
  <!-- 渠道级分组倍率：一个渠道对应一个分组和倍率，不同分组拆分为独立渠道。 -->
  <div class="space-y-1.5">
    <div class="flex items-center gap-2">
      <Label class="text-xs font-semibold text-muted-foreground">{{ t('channelEditor.auth.groupMultiplier') }}</Label>
      <span
        v-if="siteGroup"
        class="rounded-full border border-border bg-secondary/60 px-2 py-0.5 text-[10px] font-semibold"
      >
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
      @update:model-value="emit('update:groupMultiplier', toOptionalNumber($event))"
    />
    <p v-if="error" class="text-[10px] text-destructive">{{ error }}</p>
    <p class="text-[10px] leading-4 text-muted-foreground">
      {{ managedMultiplier ? t('channelEditor.group.managedHint') : t('channelEditor.auth.groupMultiplierHint') }}
      {{ t('channelEditor.group.splitHint') }}
    </p>

    <Label class="block pt-1 text-xs font-semibold text-muted-foreground">{{
      t('channelEditor.auth.rechargeRate')
    }}</Label>
    <Input
      :model-value="rechargeRate ?? ''"
      :placeholder="String(DEFAULT_RECHARGE_RATE)"
      type="number"
      min="0"
      step="any"
      class="h-9 max-w-40"
      :class="{ 'border-destructive': rechargeRateError }"
      @update:model-value="emit('update:rechargeRate', toOptionalNumber($event))"
    />
    <p v-if="rechargeRateError" class="text-[10px] text-destructive">{{ rechargeRateError }}</p>
    <p class="text-[10px] leading-4 text-muted-foreground">
      {{ t('channelEditor.auth.rechargeRateHint', { rate: String(DEFAULT_RECHARGE_RATE) }) }}
    </p>
    <div v-if="siteRechargePrice" class="flex items-center gap-2 text-[10px] leading-4 text-muted-foreground">
      <span>{{ t('channelEditor.group.siteRechargePrice', { price: String(siteRechargePrice) }) }}</span>
      <Button
        v-if="rechargeRate !== siteRechargePrice"
        size="sm"
        variant="outline"
        class="h-6 px-2 text-[10px]"
        @click="emit('update:rechargeRate', siteRechargePrice)"
      >
        {{ t('channelEditor.group.useSiteRechargePrice') }}
      </Button>
    </div>
  </div>
</template>
