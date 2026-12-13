<script setup lang="ts">
import { computed } from 'vue'
import { useLanguage } from '@/composables/useLanguage'
import { siteAccountLabel } from '@/composables/useSiteAccounts'
import type { APIKeyConfig } from '@/services/admin-api'
import type { SiteAccount } from '../../../../../../frontend/src/services/api-types'

const props = defineProps<{
  config?: APIKeyConfig
  channelAccountUid?: string
  channelGroup?: string
  accounts: SiteAccount[]
  loading?: boolean
  loadError?: string
}>()
const emit = defineEmits<{ view: [uid: string] }>()
const { t, tf } = useLanguage()
const accountUid = computed(() =>
  props.config?.siteDetached
    ? undefined
    : props.config?.sourceAccountUid || (props.config?.sourceRemoteTokenId ? props.channelAccountUid : undefined)
)
const group = computed(() => {
  if (!accountUid.value) return ''
  const prefix = `${accountUid.value}/`
  const quotaGroup = props.config?.quotaGroup
  return quotaGroup?.startsWith(prefix) ? quotaGroup.slice(prefix.length) : props.channelGroup
})
const account = computed(() => props.accounts.find(item => item.uid === accountUid.value))
</script>

<template>
  <div class="min-w-0 space-y-1 text-xs text-muted-foreground">
    <p v-if="!accountUid">{{ t('siteOnboarding.keyUnbound') }}</p>
    <p v-else-if="!account" class="break-all">
      {{
        t(
          loading
            ? 'siteOnboarding.loadingAccounts'
            : loadError
              ? 'siteOnboarding.accountLookupFailed'
              : 'siteOnboarding.keyAccountMissing'
        )
      }}
      · {{ accountUid }}<template v-if="group"> · {{ group }}</template>
    </p>
    <template v-else>
      <div class="flex flex-wrap items-baseline gap-x-2 gap-y-1 break-all">
        <span>{{ account.baseUrl }}</span>
        <button
          type="button"
          class="rounded-sm font-medium text-primary underline underline-offset-2 focus-visible:outline-2 focus-visible:outline-ring"
          @click="emit('view', account.uid)"
        >
          {{ siteAccountLabel(account, t) }}
          <span class="sr-only"> · {{ t('siteOnboarding.viewAccount') }}</span>
        </button>
        <span v-if="group">{{ t('siteOnboarding.group') }}: {{ group }}</span>
        <span v-if="config?.sourceRemoteTokenId">#{{ config.sourceRemoteTokenId }}</span>
        <span v-else>{{
          t(account.credentialMode === 'key' ? 'siteOnboarding.inferenceKey' : 'siteOnboarding.unknownRemoteKey')
        }}</span>
        <span v-if="config?.remoteStatus">{{
          tf(`siteOnboarding.remoteStatus.${config.remoteStatus}`, config.remoteStatus)
        }}</span>
      </div>
    </template>
  </div>
</template>
