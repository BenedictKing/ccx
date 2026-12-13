<script setup lang="ts">
import { computed } from 'vue'
import { Button } from '@/components/ui/button'
import { useLanguage } from '@/composables/useLanguage'
import type { SiteAccountSyncResult } from '@/composables/useSiteAccounts'
import type { SiteAccount, SiteReconcileAction } from '../../../../../frontend/src/services/api-types'

const props = defineProps<{
  account: SiteAccount
  channelUid?: string
  syncing?: boolean
  disabled?: boolean
  result?: SiteAccountSyncResult
}>()
const emit = defineEmits<{ sync: [uid: string] }>()
const { t } = useLanguage()
const interval = computed(() => {
  const seconds = props.account.syncIntervalSeconds
  if (!seconds) return ''
  if (seconds % 3600 === 0) return t('siteOnboarding.syncHours', { hours: String(seconds / 3600) })
  if (seconds % 60 === 0) return t('siteOnboarding.syncMinutes', { minutes: String(seconds / 60) })
  return t('siteOnboarding.syncSeconds', { seconds: String(seconds) })
})
const changes = computed(() => {
  const forChannel = (action: SiteReconcileAction) =>
    action.action === 'multiplier_updated' && (!props.channelUid || action.channelUid === props.channelUid)
  const current = props.result?.actions.filter(forChannel)
  return current?.length ? current : (props.account.lastMultiplierChanges?.filter(forChannel) ?? [])
})
const otherActions = computed(
  () =>
    props.result?.actions.filter(
      action =>
        action.action !== 'multiplier_updated' &&
        (!props.channelUid || !action.channelUid || action.channelUid === props.channelUid)
    ) ?? []
)
const syncErrorAlreadyShown = computed(
  () =>
    props.account.lastSyncError === props.result?.error ||
    otherActions.value.some(action => action.action === 'error' && action.detail === props.account.lastSyncError)
)
const formatDate = (date: string) => new Date(date).toLocaleString()
const lastSync = computed(() =>
  props.account.lastSyncAt
    ? t('siteOnboarding.lastSync', { time: formatDate(props.account.lastSyncAt) })
    : t('siteOnboarding.neverSynced')
)
</script>

<template>
  <div v-if="account.credentialMode !== 'key'" class="space-y-2 text-xs">
    <div class="flex flex-wrap items-center gap-x-3 gap-y-2">
      <span v-if="interval" class="text-muted-foreground">{{ interval }}</span>
      <span class="text-muted-foreground">{{ lastSync }}</span>
      <Button
        type="button"
        variant="outline"
        size="sm"
        :disabled="disabled || syncing"
        @click="emit('sync', account.uid)"
      >
        {{ t(syncing ? 'siteOnboarding.syncing' : 'siteOnboarding.syncNow') }}
      </Button>
    </div>
    <p v-if="account.plans?.some(plan => plan.autoSyncGroups)" class="text-muted-foreground">
      {{ t('siteOnboarding.syncAutoGroups') }}
    </p>
    <div v-if="result || account.lastSyncError || changes.length" aria-live="polite" class="space-y-1 break-words">
      <p v-if="result?.error" class="text-destructive">{{ result.error }}</p>
      <p v-if="account.lastSyncError && !syncErrorAlreadyShown" class="text-destructive">
        {{ t('siteOnboarding.lastSyncError', { error: account.lastSyncError }) }}
      </p>
      <p v-if="result && !result.error && !result.actions.length" class="text-muted-foreground">
        {{ t('siteOnboarding.syncNoChanges') }}
      </p>
      <ul v-if="otherActions.length" class="space-y-1">
        <li
          v-for="(action, index) in otherActions"
          :key="index"
          :class="action.action === 'error' ? 'text-destructive' : 'text-muted-foreground'"
        >
          {{ [action.channelName || action.group, action.detail].filter(Boolean).join(' · ') }}
        </li>
      </ul>
      <div v-if="changes.length" class="space-y-1">
        <p class="font-medium">{{ t('siteOnboarding.lastMultiplierChanges') }}</p>
        <ul class="space-y-1">
          <li v-for="(change, index) in changes" :key="`${change.channelUid}-${change.changedAt}-${index}`">
            {{
              t('siteOnboarding.multiplierChange', {
                channel: change.channelName,
                before:
                  change.previousMultiplier == null
                    ? t('siteOnboarding.multiplierUnset')
                    : `${change.previousMultiplier}×`,
                after: `${change.groupMultiplier}×`
              })
            }}
            <span v-if="change.changedAt" class="text-muted-foreground"> · {{ formatDate(change.changedAt) }}</span>
          </li>
        </ul>
      </div>
    </div>
  </div>
  <p v-else class="text-xs text-muted-foreground">{{ t('siteOnboarding.inferenceKeyLimit') }}</p>
</template>
