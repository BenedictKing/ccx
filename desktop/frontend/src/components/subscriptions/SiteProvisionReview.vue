<script setup lang="ts">
import { Button } from '@/components/ui/button'
import { useLanguage } from '@/composables/useLanguage'
import type { SiteProvisionPreview } from '../../../../../frontend/src/services/api-types'
import { formatGroupMultiplier } from '../../../../../shared/group-multiplier'

const props = defineProps<{ preview: SiteProvisionPreview; busy: boolean; syncing?: boolean }>()
const emit = defineEmits<{ confirm: []; back: []; cancel: [] }>()
const { t } = useLanguage()
const canConfirm = () => props.preview.groups.some(group => group.channelAction !== 'skip')
</script>

<template>
  <div class="space-y-4">
    <p class="text-sm text-muted-foreground">{{ t('siteOnboarding.previewHint', { protocol: preview.protocol }) }}</p>
    <ul class="divide-y divide-border rounded-lg border border-border">
      <li v-for="group in preview.groups" :key="group.group" class="space-y-1 break-words px-3 py-2 text-sm">
        <p class="font-medium">
          {{ group.group }}<template v-if="group.ratio != null"> · {{ formatGroupMultiplier(group.ratio) }}</template>
        </p>
        <p v-if="group.skipped" class="text-muted-foreground">{{ group.skipped }}</p>
        <div v-else class="space-y-1">
          <p>
            {{ t(`siteOnboarding.previewKey.${group.keyAction}`)
            }}<template v-if="group.keyName"> · {{ group.keyName }}</template
            ><template v-if="group.remoteTokenId"> · #{{ group.remoteTokenId }}</template>
          </p>
          <p>
            {{ t(`siteOnboarding.previewChannel.${group.channelAction}`)
            }}<template v-if="group.channelName"> · {{ group.channelName }}</template>
          </p>
        </div>
      </li>
    </ul>
    <div v-if="preview.routing" class="space-y-2">
      <h5 class="text-sm font-semibold">
        {{ t('siteOnboarding.routingChanges', { agent: preview.routing.agent, protocol: preview.routing.protocol }) }}
      </h5>
      <p class="text-xs text-muted-foreground">{{ t('siteOnboarding.routingScope') }}</p>
      <div class="grid gap-3 md:grid-cols-2">
        <div
          v-for="side in ['before', 'after'] as const"
          :key="side"
          class="min-w-0 space-y-2 rounded-md border border-border p-3"
        >
          <p class="text-xs font-semibold">{{ t(`siteOnboarding.routing.${side}`) }}</p>
          <p v-if="!preview.routing[side]?.length" class="text-xs text-muted-foreground">
            {{ t('siteOnboarding.noRoutingRules') }}
          </p>
          <ul v-else class="space-y-2">
            <li v-for="(rule, index) in preview.routing[side]" :key="index" class="break-words text-xs">
              <p class="font-medium">
                {{ rule.requestModel }}
                <span class="font-normal text-muted-foreground"
                  >· {{ rule.agent || t('siteOnboarding.routingNoAgent') }}</span
                >
              </p>
              <p>{{ rule.models.join(' → ') }}</p>
              <p class="text-muted-foreground">
                {{
                  t('siteOnboarding.routingBudget', {
                    attempts: String(rule.maxAttempts),
                    seconds: String(rule.maxWaitSeconds)
                  })
                }}
              </p>
            </li>
          </ul>
        </div>
      </div>
    </div>
    <p v-if="!canConfirm()" class="text-sm text-muted-foreground">{{ t('siteOnboarding.nothingToConfirm') }}</p>
    <div class="flex flex-wrap gap-2">
      <Button type="button" :disabled="busy || syncing || !canConfirm()" @click="emit('confirm')">{{
        t(busy ? 'siteOnboarding.savingProvision' : 'siteOnboarding.confirmProvision')
      }}</Button>
      <Button type="button" variant="outline" :disabled="busy" @click="emit('back')">{{
        t('siteOnboarding.editPlan')
      }}</Button>
      <Button type="button" variant="ghost" :disabled="busy" @click="emit('cancel')">{{
        t('siteOnboarding.cancelDraft')
      }}</Button>
    </div>
  </div>
</template>
