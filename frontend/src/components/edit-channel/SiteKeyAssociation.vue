<template>
  <div class="site-key-association d-flex flex-wrap align-center ga-1 text-caption text-medium-emphasis mt-1">
    <template v-if="accountUid">
      <template v-if="account">
        <span>{{ account.baseUrl }} · {{ formatSiteAccountIdentity(account, t) }}</span>
        <span v-if="group">· {{ group }}</span>
        <span v-if="config?.sourceRemoteTokenId">· #{{ config.sourceRemoteTokenId }}</span>
        <span v-else>
          ·
          {{ t(account.credentialMode === 'key' ? 'siteOnboarding.inferenceKey' : 'siteOnboarding.remoteKeyUnknown') }}
        </span>
        <v-btn size="x-small" variant="text" color="primary" @click="emit('view', account.uid)">
          {{ t('siteOnboarding.viewAccount') }}
        </v-btn>
      </template>
      <span v-else-if="loading">{{ t('siteOnboarding.loadingAssociation') }}</span>
      <span v-else-if="loadError" class="text-warning">{{ t('siteOnboarding.associationUnavailable') }}</span>
      <span v-else class="text-warning"
        >{{ t('siteOnboarding.accountMissing') }} · {{ accountUid
        }}<template v-if="group"> · {{ group }}</template></span
      >
    </template>
    <span v-else>{{ t('siteOnboarding.keyUnbound') }}</span>
    <v-btn v-if="canBind" size="x-small" variant="text" color="primary" @click="emit('bind')">
      {{ t(accountUid ? 'channelEditor.accountBinding.manage' : 'channelEditor.accountBinding.keyAction') }}
    </v-btn>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from '../../i18n'
import type { APIKeyConfig, SiteAccount } from '../../services/api-types'
import { formatSiteAccountIdentity, sourceAccountUid } from '../../utils/siteAccess'

const props = defineProps<{
  config?: APIKeyConfig
  account?: SiteAccount
  primaryAccountUid?: string
  channelGroup?: string
  canBind?: boolean
  loading?: boolean
  loadError?: boolean
}>()
const emit = defineEmits<{ bind: []; view: [string] }>()
const { t } = useI18n()
const accountUid = computed(() => sourceAccountUid(props.config, props.primaryAccountUid))
const group = computed(() => {
  const source = accountUid.value
  if (!source) return ''
  const prefix = `${source}/`
  return props.config?.quotaGroup?.startsWith(prefix)
    ? props.config.quotaGroup.slice(prefix.length)
    : source === props.primaryAccountUid
      ? props.channelGroup
      : ''
})
</script>

<style scoped>
.site-key-association {
  white-space: normal;
  overflow-wrap: anywhere;
}
</style>
