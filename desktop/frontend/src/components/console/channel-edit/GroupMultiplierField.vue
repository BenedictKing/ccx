<script setup lang="ts">
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import SiteAccountSync from '@/components/site-accounts/SiteAccountSync.vue'
import { useLanguage } from '@/composables/useLanguage'
import { siteAccountLabel, type SiteAccountSyncResult } from '@/composables/useSiteAccounts'
import type { SiteAccount } from '../../../../../../frontend/src/services/api-types'

// 与后端 config.DefaultUSDToCNYRate 保持一致：未设置充值汇率时的折算汇率。
const DEFAULT_RECHARGE_RATE = 6.8

defineProps<{
  groupMultiplier?: number | null
  rechargeRate?: number | null
  managedMultiplier?: boolean
  siteGroup?: string
  siteAccountUid?: string
  channelUid?: string
  account?: SiteAccount
  accountsLoading?: boolean
  accountsError?: string
  syncing?: boolean
  syncDisabled?: boolean
  syncResult?: SiteAccountSyncResult
  error?: string
  rechargeRateError?: string
}>()

const emit = defineEmits<{
  'update:groupMultiplier': [number | null]
  'update:rechargeRate': [number | null]
  sync: [uid: string]
  reloadAccounts: []
}>()

const { t } = useLanguage()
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

    <div v-if="siteAccountUid" class="space-y-2 rounded-md border border-border px-3 py-2">
      <template v-if="account && managedMultiplier">
        <p class="break-all text-xs">
          {{
            t('siteOnboarding.multiplierSource', {
              site: account.baseUrl,
              account: siteAccountLabel(account, t)
            })
          }}
        </p>
        <div v-if="accountsError" class="flex flex-wrap items-center gap-2">
          <p role="alert" class="text-xs text-destructive">{{ accountsError }}</p>
          <Button type="button" size="sm" variant="outline" @click="emit('reloadAccounts')">{{
            t('siteOnboarding.reloadAccounts')
          }}</Button>
        </div>
        <SiteAccountSync
          :account="account"
          :channel-uid="channelUid"
          :syncing="syncing"
          :disabled="syncDisabled"
          :result="syncResult"
          @sync="emit('sync', $event)"
        />
      </template>
      <p v-else-if="account" class="text-xs text-muted-foreground">
        {{
          t(
            account.credentialMode === 'key'
              ? 'siteOnboarding.inferenceKeyLimit'
              : 'siteOnboarding.multiplierNotManaged'
          )
        }}
      </p>
      <p v-else-if="accountsLoading" role="status" class="text-xs text-muted-foreground">
        {{ t('siteOnboarding.loadingAccounts') }}
      </p>
      <div v-else-if="accountsError" class="flex flex-wrap items-center gap-2">
        <p role="alert" class="text-xs text-destructive">{{ accountsError }}</p>
        <Button type="button" size="sm" variant="outline" @click="emit('reloadAccounts')">{{
          t('siteOnboarding.reloadAccounts')
        }}</Button>
      </div>
      <p v-else class="text-xs text-muted-foreground">{{ t('siteOnboarding.keyAccountMissing') }}</p>
    </div>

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
    <div v-if="account?.siteRechargePrice" class="flex items-center gap-2 text-[10px] leading-4 text-muted-foreground">
      <span>{{ t('channelEditor.group.siteRechargePrice', { price: String(account.siteRechargePrice) }) }}</span>
      <Button
        v-if="rechargeRate !== account.siteRechargePrice"
        size="sm"
        variant="outline"
        class="h-6 px-2 text-[10px]"
        @click="emit('update:rechargeRate', account.siteRechargePrice)"
      >
        {{ t('channelEditor.group.useSiteRechargePrice') }}
      </Button>
    </div>
  </div>
</template>
