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
    <div v-if="managedMultiplier" class="site-sync mt-3 text-body-2">
      <template v-if="account">
        <div class="font-weight-medium">
          {{
            t('siteOnboarding.multiplierSource', {
              site: account.baseUrl,
              account: formatSiteAccountIdentity(account, t),
              group: siteGroup || '—'
            })
          }}
        </div>
        <div class="text-medium-emphasis">{{ siteSyncCadence(account, t) }} · {{ siteLastSync(account, t) }}</div>
        <div v-if="account.lastSyncError" class="text-error mt-1">{{ account.lastSyncError }}</div>
        <div v-if="lastChange" class="text-medium-emphasis mt-1">{{ formatSiteSyncAction(lastChange, t) }}</div>
        <v-btn
          v-if="account.syncIntervalSeconds"
          size="small"
          variant="tonal"
          color="primary"
          class="mt-2"
          :loading="syncing"
          @click="emit('sync')"
          >{{ t('siteOnboarding.reconcile') }}</v-btn
        >
      </template>
      <div v-else class="text-medium-emphasis">
        {{
          t(
            accountLoading
              ? 'siteOnboarding.loadingAssociation'
              : accountLoadError
                ? 'siteOnboarding.associationUnavailable'
                : 'siteOnboarding.accountMissing'
          )
        }}
      </div>
      <v-alert v-if="syncResult" :type="syncResult.type" variant="tonal" density="compact" class="mt-3">
        <div class="site-sync-result">{{ syncResult.text }}</div>
      </v-alert>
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
import { computed } from 'vue'
import { useI18n } from '../../i18n'
import type { SiteAccount } from '../../services/api-types'
import { formatSiteAccountIdentity, formatSiteSyncAction, siteLastSync, siteSyncCadence } from '../../utils/siteAccess'

// 与后端 config.DefaultUSDToCNYRate 保持一致：未设置充值汇率时的折算汇率。
const DEFAULT_RECHARGE_RATE = 6.8

const props = defineProps<{
  groupMultiplier?: number | null
  rechargeRate?: number | null
  managedMultiplier?: boolean
  siteGroup?: string
  channelUid?: string
  account?: SiteAccount
  accountLoading?: boolean
  accountLoadError?: boolean
  syncing?: boolean
  syncResult?: { text: string; type: 'success' | 'warning' | 'error' } | null
  canCopyGroup?: boolean
}>()

const emit = defineEmits<{
  'update:groupMultiplier': [number | null]
  'update:rechargeRate': [number | null]
  'copy-group': []
  sync: []
}>()

const { t } = useI18n()

// 站点公示充值价格只作参考：展示并提供一键采用，不自动写入渠道。
const siteRechargePrice = computed(() => props.account?.siteRechargePrice)
const lastChange = computed(() =>
  props.account?.lastMultiplierChanges?.find(action => action.channelUid === props.channelUid)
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
.site-sync {
  overflow-wrap: anywhere;
}
.site-sync-result {
  white-space: pre-line;
}
.multiplier-input {
  max-width: 280px;
  min-width: 200px;
}
</style>
