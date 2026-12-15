<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Button } from '@/components/ui/button'
import { useAdminApi } from '@/composables/useAdminApi'
import { useLanguage } from '@/composables/useLanguage'
import SiteAccountSync from './SiteAccountSync.vue'
import SiteUsageAuditSummary from './SiteUsageAuditSummary.vue'
import type { SiteAccountSyncResult } from '@/composables/useSiteAccounts'
import type { SiteAccount, SiteBalance, SiteBalanceResponse } from '../../../../../frontend/src/services/api-types'

const props = defineProps<{
  account: SiteAccount
  syncing?: boolean
  disabled?: boolean
  syncResult?: SiteAccountSyncResult
}>()
const emit = defineEmits<{ sync: [uid: string] }>()
const { t, tf } = useLanguage()
const api = useAdminApi()
const freshBalance = ref<SiteBalance>()
const balanceError = ref('')
const readingBalance = ref(false)
watch(
  () => props.account.uid,
  () => {
    freshBalance.value = undefined
    balanceError.value = ''
  }
)

// 与 Web 端 formatSiteBalance 保持一致：按站点自身展示口径输出。
const balance = computed(() => {
  const value = freshBalance.value ?? props.account.lastBalance
  if (!value) return ''
  const amount =
    value.currency === 'TOKENS' || value.currency === 'quota'
      ? t(value.currency === 'TOKENS' ? 'siteOnboarding.balanceTokens' : 'siteOnboarding.balanceRawQuota', {
          amount: value.amount.toLocaleString(undefined, { maximumFractionDigits: 0 })
        })
      : `${value.symbol ?? ''}${value.amount.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 4 })}`
  return t('siteOnboarding.balanceSnapshot', { amount, time: new Date(value.fetchedAt).toLocaleString() })
})

async function readBalance() {
  if (readingBalance.value) return
  const uid = props.account.uid
  readingBalance.value = true
  balanceError.value = ''
  try {
    const response = await api.get<SiteBalanceResponse>(`/api/siteaccess/accounts/${encodeURIComponent(uid)}/balance`)
    if (props.account.uid !== uid) return
    if (response.identified && response.balance) {
      freshBalance.value = response.balance
    } else {
      balanceError.value = response.error || t('siteOnboarding.balanceUnavailable')
    }
  } catch (error) {
    if (props.account.uid === uid) balanceError.value = error instanceof Error ? error.message : String(error)
  } finally {
    readingBalance.value = false
  }
}
</script>

<template>
  <div class="space-y-3 text-sm">
    <div class="flex flex-wrap items-center gap-x-3 gap-y-2 text-xs">
      <span class="rounded-md bg-muted px-2 py-1">
        {{
          t(account.credentialMode === 'key' ? 'siteOnboarding.inferenceKey' : 'siteOnboarding.managementCredential')
        }}
      </span>
      <span v-if="account.siteRechargePrice != null" class="text-muted-foreground">
        {{ t('channelEditor.group.siteRechargePrice', { price: String(account.siteRechargePrice) }) }}
      </span>
      <template v-if="account.credentialMode !== 'key'">
        <Button size="sm" variant="outline" type="button" :disabled="disabled || readingBalance" @click="readBalance">
          {{ t(readingBalance ? 'siteOnboarding.readingBalance' : 'siteOnboarding.balance') }}
        </Button>
        <span v-if="balance" role="status">{{ balance }}</span>
        <span v-if="balanceError" role="alert" class="break-words text-destructive">{{ balanceError }}</span>
      </template>
    </div>
    <SiteAccountSync
      :account="account"
      :syncing="syncing"
      :disabled="disabled"
      :result="syncResult"
      @sync="emit('sync', $event)"
    />
    <SiteUsageAuditSummary
      v-if="account.credentialMode !== 'key' && account.siteType !== 'sub2api'"
      :account="account"
      :disabled="disabled"
    />
    <div class="space-y-2">
      <h5 class="text-sm font-medium">{{ t('siteOnboarding.linkedChannels') }}</h5>
      <p v-if="!account.linkedChannels?.length" class="text-xs text-muted-foreground">
        {{ t('siteOnboarding.noLinkedChannels') }}
      </p>
      <ul v-else class="divide-y divide-border rounded-md border border-border">
        <li
          v-for="channel in account.linkedChannels"
          :key="`${channel.protocol}-${channel.uid}`"
          class="space-y-2 px-3 py-2"
        >
          <div class="flex flex-wrap items-baseline gap-x-2 gap-y-1 break-all">
            <span class="font-medium">{{ channel.name }}</span>
            <span class="text-xs text-muted-foreground"
              >{{ channel.protocol }}<template v-if="channel.group"> · {{ channel.group }}</template></span
            >
            <span class="rounded bg-muted px-1.5 py-0.5 text-xs">
              {{ t(channel.primary ? 'siteOnboarding.primaryAccount' : 'siteOnboarding.keyAccount') }}
            </span>
            <span v-if="channel.multiplierManaged && channel.primary" class="text-xs text-muted-foreground">
              {{
                t('siteOnboarding.managedChannelMultiplier', {
                  multiplier:
                    channel.groupMultiplier == null
                      ? t('siteOnboarding.multiplierUnset')
                      : `${channel.groupMultiplier}×`
                })
              }}
            </span>
          </div>
          <ul class="space-y-1 text-xs text-muted-foreground">
            <li
              v-for="(key, index) in channel.keys"
              :key="`${key.remoteTokenId}-${index}`"
              class="flex flex-wrap gap-x-2 break-all"
            >
              <span v-if="key.name">{{ key.name }}</span>
              <code>{{ key.maskedKey }}</code>
              <span v-if="key.group && key.group !== channel.group">{{ key.group }}</span>
              <span v-if="key.remoteTokenId != null">#{{ key.remoteTokenId }}</span>
              <span v-else-if="account.credentialMode !== 'key'">{{ t('siteOnboarding.unknownRemoteKey') }}</span>
              <span v-if="key.status">{{ tf(`siteOnboarding.remoteStatus.${key.status}`, key.status) }}</span>
              <span v-if="key.disabled" class="text-destructive">{{ t('siteOnboarding.localKeyDisabled') }}</span>
            </li>
          </ul>
          <p v-if="!channel.keys.length" class="text-xs text-muted-foreground">
            {{ t('siteOnboarding.noLinkedKeys') }}
          </p>
        </li>
      </ul>
    </div>
    <details v-if="account.evidence?.length" class="text-xs text-muted-foreground">
      <summary class="cursor-pointer">{{ t('siteOnboarding.evidence') }}</summary>
      <ul class="mt-2 space-y-1">
        <li v-for="item in account.evidence" :key="`${item.protocol}-${item.group}`" class="break-words">
          {{ item.protocol }} · {{ item.group }} · {{ t(`siteOnboarding.evidenceLevel.${item.level || 'configured'}`) }}
          <span v-if="item.lastDiagnostic" class="text-destructive"> · {{ item.lastDiagnostic }}</span>
        </li>
      </ul>
    </details>
  </div>
</template>
