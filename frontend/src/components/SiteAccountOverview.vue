<template>
  <div class="account-overview">
    <div class="text-body-2">
      <div class="font-weight-medium">{{ t('siteOnboarding.syncStatus') }}</div>
      <div class="text-medium-emphasis">{{ siteSyncCadence(account, t) }}</div>
      <div v-if="account.syncIntervalSeconds" class="text-medium-emphasis">{{ siteLastSync(account, t) }}</div>
      <div v-if="account.syncIntervalSeconds && account.lastSyncError" class="text-error mt-1">
        {{ account.lastSyncError }}
      </div>
      <div v-if="account.lastBalance" class="mt-1">{{ siteBalanceSummary(account.lastBalance, t) }}</div>
      <div v-if="account.siteRechargePrice != null" class="text-medium-emphasis mt-1">
        {{ t('channelEditor.group.siteRechargePrice', { price: account.siteRechargePrice }) }}
      </div>
      <details v-if="account.lastMultiplierChanges?.length" class="mt-2">
        <summary>{{ t('siteOnboarding.lastMultiplierChanges') }}</summary>
        <div v-if="account.lastMultiplierChanges[0]?.changedAt" class="text-medium-emphasis">
          {{ new Date(account.lastMultiplierChanges[0].changedAt).toLocaleString() }}
        </div>
        <ul class="pl-4 mt-1">
          <li v-for="(action, index) in account.lastMultiplierChanges" :key="index">
            {{ formatSiteSyncAction(action, t) }}
          </li>
        </ul>
      </details>
    </div>
    <div>
      <h4 class="text-body-2 font-weight-medium">{{ t('siteOnboarding.linkedChannels') }}</h4>
      <p v-if="!account.linkedChannels?.length" class="text-body-2 text-medium-emphasis mt-1">
        {{ t('siteOnboarding.noLinkedChannels') }}
      </p>
      <ul v-else class="linked-channels">
        <li v-for="channel in account.linkedChannels" :key="channel.uid" class="py-2">
          <div class="d-flex flex-wrap align-center ga-2 text-body-2">
            <span class="font-weight-medium">{{ channel.name }}</span>
            <v-chip size="x-small" variant="tonal">{{ channel.protocol }}</v-chip>
          </div>
          <div class="text-caption text-medium-emphasis">
            {{
              [
                channel.group,
                channel.primary ? t('siteOnboarding.primaryAccount') : t('siteOnboarding.keyAccount'),
                channel.multiplierManaged
                  ? t('siteOnboarding.managedRatio', {
                      ratio: formatGroupMultiplier(channel.groupMultiplier) ?? t('siteOnboarding.multiplierUnset')
                    })
                  : '',
                evidenceLabel(channel)
              ]
                .filter(Boolean)
                .join(' · ')
            }}
          </div>
          <ul v-if="channel.keys.length" class="linked-keys mt-1">
            <li v-for="(key, index) in channel.keys" :key="index" class="text-caption d-flex flex-wrap ga-2">
              <code>{{ key.maskedKey }}</code>
              <span>{{ key.name || (key.remoteTokenId ? `#${key.remoteTokenId}` : '') }}</span>
              <span v-if="key.group && key.group !== channel.group" class="text-medium-emphasis">{{ key.group }}</span>
              <span v-if="key.status" class="text-warning">{{ remoteStatus(key.status) }}</span>
              <span v-if="key.disabled" class="text-warning">{{ t('siteOnboarding.localKeyDisabled') }}</span>
            </li>
          </ul>
        </li>
      </ul>
    </div>
    <SiteUsageAuditSummary
      v-if="account.lastUsageAudit || account.lastUsageAuditError"
      class="audit-row"
      :report="account.lastUsageAudit"
      :error="account.lastUsageAuditError"
    />
  </div>
</template>

<script setup lang="ts">
import { useI18n } from '../i18n'
import type { SiteAccount, SiteLinkedChannel } from '../services/api-types'
import { formatGroupMultiplier } from '../utils/groupMultiplier'
import SiteUsageAuditSummary from './SiteUsageAuditSummary.vue'
import { formatSiteSyncAction, siteBalanceSummary, siteLastSync, siteSyncCadence } from '../utils/siteAccess'

const { account } = defineProps<{ account: SiteAccount }>()
const { t } = useI18n()
const statusLabels: Record<string, string> = {
  disabled: 'remoteDisabled',
  group_changed: 'remoteGroupChanged',
  group_missing: 'remoteGroupMissing',
  expired: 'remoteExpired',
  quota_exhausted: 'remoteQuotaExhausted',
  deleted: 'remoteDeleted',
  remote_token_deleted: 'remoteDeleted'
}

function remoteStatus(status: string) {
  return statusLabels[status] ? t(`siteOnboarding.${statusLabels[status]}`) : status
}

function evidenceLabel(channel: SiteLinkedChannel) {
  const level = account.evidence?.find(
    item => item.protocol === channel.protocol && item.group === channel.group
  )?.level
  if (level === 'real_request') return t('siteOnboarding.realVerified')
  if (level === 'info_verified') return t('siteOnboarding.infoVerified')
  if (level === 'configured') return t('siteOnboarding.configured')
  return ''
}
</script>

<style scoped>
.account-overview {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 2fr);
  gap: 16px 32px;
  overflow-wrap: anywhere;
}
.linked-channels,
.linked-keys {
  list-style: none;
  padding: 0;
}
.linked-channels > li + li {
  border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
summary {
  cursor: pointer;
}
.audit-row {
  grid-column: 1 / -1;
}
@media (max-width: 599px) {
  .account-overview {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>
