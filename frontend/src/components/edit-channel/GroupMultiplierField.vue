<template>
  <!-- 渠道级分组倍率：一个渠道对应一个分组和倍率，不同分组拆分为独立渠道。 -->
  <div class="group-multiplier-field">
    <div class="d-flex align-start ga-3 flex-wrap">
      <v-text-field
        :model-value="groupMultiplier"
        :label="t('channelEditor.auth.groupMultiplier')"
        hide-details="auto"
        :clearable="!managedMultiplier"
        :readonly="managedMultiplier"
        type="number"
        min="0"
        step="any"
        suffix="x"
        variant="outlined"
        density="comfortable"
        class="multiplier-input"
        :rules="[validMultiplier]"
        @update:model-value="updateMultiplier"
      />
      <v-text-field
        :model-value="rechargeRate"
        :label="t('channelEditor.auth.rechargeRate')"
        :placeholder="String(DEFAULT_RECHARGE_RATE)"
        hide-details="auto"
        clearable
        type="number"
        min="0"
        step="any"
        prefix="¥"
        suffix="/ $"
        variant="outlined"
        density="comfortable"
        class="multiplier-input"
        :rules="[validRechargeRate]"
        @update:model-value="updateRechargeRate"
      />
      <v-chip v-if="siteGroup" color="secondary" variant="tonal" class="mt-3">
        {{ t('channelEditor.group.siteGroup') }}: {{ siteGroup }}
      </v-chip>
      <v-btn v-if="canCopyGroup" color="primary" variant="tonal" class="mt-2" @click="$emit('copy-group')">
        <v-icon start size="small">mdi-source-branch</v-icon>
        {{ t('channelEditor.group.copyToGroup') }}
      </v-btn>
    </div>
    <div class="text-caption text-medium-emphasis mt-1">
      {{ managedMultiplier ? t('channelEditor.group.managedHint') : t('channelEditor.auth.groupMultiplierHint') }}
      {{ t('channelEditor.group.splitHint') }}
    </div>
    <div class="text-caption text-medium-emphasis mt-1">
      {{ t('channelEditor.auth.rechargeRateHint', { rate: DEFAULT_RECHARGE_RATE }) }}
    </div>
    <div v-if="siteRechargePrice" class="d-flex align-center ga-2 text-caption text-medium-emphasis mt-1">
      <span>{{ t('channelEditor.group.siteRechargePrice', { price: siteRechargePrice }) }}</span>
      <v-btn
        v-if="rechargeRate !== siteRechargePrice"
        size="x-small"
        variant="tonal"
        color="primary"
        @click="emit('update:rechargeRate', siteRechargePrice)"
      >
        {{ t('channelEditor.group.useSiteRechargePrice') }}
      </v-btn>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from '../../i18n'
import api from '../../services/api'

// 与后端 config.DefaultUSDToCNYRate 保持一致：未设置充值汇率时的折算汇率。
const DEFAULT_RECHARGE_RATE = 6.8

const props = defineProps<{
  groupMultiplier?: number | null
  rechargeRate?: number | null
  managedMultiplier?: boolean
  siteGroup?: string
  siteAccountUid?: string
  canCopyGroup?: boolean
}>()

const emit = defineEmits<{
  'update:groupMultiplier': [number | null]
  'update:rechargeRate': [number | null]
  'copy-group': []
}>()

const { t } = useI18n()

// 站点公示充值价格只作参考：展示并提供一键采用，不自动写入渠道。
const siteRechargePrice = ref<number | null>(null)
watch(
  () => props.siteAccountUid,
  async uid => {
    siteRechargePrice.value = null
    if (!uid) return
    try {
      const { accounts } = await api.listSiteAccounts()
      if (props.siteAccountUid !== uid) return
      siteRechargePrice.value = accounts.find(account => account.uid === uid)?.siteRechargePrice ?? null
    } catch {
      // 参考值读取失败不影响渠道编辑。
    }
  },
  { immediate: true }
)

const validMultiplier = (value: unknown) =>
  value == null ||
  value === '' ||
  (Number.isFinite(Number(value)) && Number(value) >= 0) ||
  t('channelEditor.auth.multiplierInvalid')
const validRechargeRate = (value: unknown) =>
  value == null ||
  value === '' ||
  (Number.isFinite(Number(value)) && Number(value) > 0) ||
  t('channelEditor.auth.rechargeRateInvalid')
const updateMultiplier = (value: unknown) => {
  emit('update:groupMultiplier', value == null || value === '' ? null : Number(value))
}
const updateRechargeRate = (value: unknown) => {
  emit('update:rechargeRate', value == null || value === '' ? null : Number(value))
}
</script>

<style scoped>
.multiplier-input {
  max-width: 280px;
  min-width: 200px;
}
</style>
