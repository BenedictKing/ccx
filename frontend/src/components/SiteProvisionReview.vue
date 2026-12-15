<template>
  <section class="provision-review">
    <h3 class="text-h6">{{ t('siteOnboarding.reviewChanges') }}</h3>
    <p v-if="account" class="text-body-2 text-medium-emphasis mt-1">
      {{ account.baseUrl }} · {{ formatSiteAccountIdentity(account, t) }} · {{ preview.protocol }}
    </p>
    <v-alert
      v-if="!preview.groups.some(group => group.channelAction !== 'skip')"
      type="warning"
      variant="tonal"
      class="mt-3"
    >
      {{ t('siteOnboarding.noProvisionChanges') }}
    </v-alert>
    <ul class="review-list mt-3">
      <li v-for="group in preview.groups" :key="group.group" class="py-3">
        <div class="font-weight-medium">
          {{ group.group }}<template v-if="group.ratio != null"> · {{ formatGroupMultiplier(group.ratio) }}</template>
        </div>
        <p v-if="group.skipped" class="text-body-2 text-warning">{{ group.skipped }}</p>
        <template v-else>
          <p v-if="group.models?.length" class="text-body-2 mt-1">
            <span class="text-medium-emphasis">{{ t('siteOnboarding.targetModels') }}</span> ·
            <code>{{ group.models.join(', ') }}</code>
          </p>
          <div class="review-pair text-body-2 mt-2">
            <div>
              <div class="text-medium-emphasis">{{ t(`siteOnboarding.keyAction.${group.keyAction}`) }}</div>
              <code>{{ group.keyName }}</code>
              <span v-if="group.remoteTokenId" class="text-medium-emphasis"> · #{{ group.remoteTokenId }}</span>
            </div>
            <div>
              <div class="text-medium-emphasis">{{ t(`siteOnboarding.channelAction.${group.channelAction}`) }}</div>
              <span>{{ group.channelName }}</span>
              <div v-if="group.channelAction === 'bind'" class="text-caption text-medium-emphasis">
                {{ t('siteOnboarding.bindKeepsChannel') }}
              </div>
            </div>
          </div>
        </template>
      </li>
    </ul>
    <p v-if="preview.placement" class="text-body-2 text-medium-emphasis">
      {{ t(`siteOnboarding.placement.${preview.placement}`) }}
    </p>
    <div v-if="preview.routing" class="mt-4">
      <h4 class="text-subtitle-1 font-weight-medium">{{ t('siteOnboarding.routingChanges') }}</h4>
      <p class="text-body-2 text-medium-emphasis mt-1">
        {{ t('siteOnboarding.routingScope', { protocol: preview.routing.protocol }) }}
      </p>
      <div class="review-pair mt-3">
        <div v-for="side in ['before', 'after'] as const" :key="side">
          <h5 class="text-subtitle-2">{{ t(`siteOnboarding.routing.${side}`) }}</h5>
          <div v-if="!preview.routing[side].length" class="text-body-2 text-medium-emphasis pt-1">
            {{ t('siteOnboarding.routing.none') }}
          </div>
          <ul v-else class="review-list">
            <li v-for="rule in preview.routing[side]" :key="rule.requestModel" class="py-2 text-body-2">
              <div>
                <code>{{ rule.requestModel }}</code>
                <template v-if="rule.models[0] === rule.requestModel">
                  <span class="text-medium-emphasis"> · {{ t('siteOnboarding.routing.direct') }}</span>
                  <template v-if="rule.models.length > 1">
                    · {{ t('siteOnboarding.routing.fallback', { models: rule.models.slice(1).join(' → ') }) }}
                  </template>
                </template>
                <template v-else> → {{ rule.models.join(' → ') }}</template>
              </div>
              <div class="text-medium-emphasis">
                {{ t('siteOnboarding.routing.budget', { attempts: rule.maxAttempts, seconds: rule.maxWaitSeconds }) }}
                <template v-if="rule.agent"> · {{ rule.agent }}</template>
              </div>
            </li>
          </ul>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { useI18n } from '../i18n'
import type { SiteAccount, SiteProvisionPreview } from '../services/api-types'
import { formatGroupMultiplier } from '../utils/groupMultiplier'
import { formatSiteAccountIdentity } from '../utils/siteAccess'

defineProps<{ preview: SiteProvisionPreview; account: SiteAccount | null }>()
const { t } = useI18n()
</script>

<style scoped>
.provision-review {
  max-width: 880px;
  overflow-wrap: anywhere;
}
.review-list {
  list-style: none;
  padding: 0;
}
.review-list > li + li {
  border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
.review-pair {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 230px), 1fr));
  gap: 12px 24px;
}
</style>
