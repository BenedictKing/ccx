<template>
  <div class="usage-audit text-body-2">
    <div class="d-flex flex-wrap align-center ga-2">
      <span class="font-weight-medium">{{ t('siteOnboarding.audit.title') }}</span>
      <span v-if="report" class="text-medium-emphasis">
        {{
          t('siteOnboarding.audit.window', { hours: windowHours, time: new Date(report.generatedAt).toLocaleString() })
        }}
      </span>
    </div>
    <div v-if="error" class="text-warning mt-1">{{ t('siteOnboarding.audit.failed', { error }) }}</div>
    <template v-if="report">
      <div class="text-medium-emphasis mt-1">
        {{
          t('siteOnboarding.audit.summary', {
            logs: report.siteLogs,
            matched: report.matched,
            attempts: report.ccxAttempts
          })
        }}
        <span v-if="report.beforeCapture">{{
          t('siteOnboarding.audit.beforeCapture', { count: report.beforeCapture })
        }}</span>
      </div>
      <div v-if="report.siteCostUSD || report.ccxCostUSD" class="mt-1">
        {{
          t('siteOnboarding.audit.cost', {
            site: formatUSD(report.siteCostUSD),
            ccx: formatUSD(report.ccxCostUSD),
            deviation: deviationText
          })
        }}
      </div>
      <div v-if="!report.complete" class="text-warning mt-1">{{ t('siteOnboarding.audit.incomplete') }}</div>
      <div v-if="counts.length" class="d-flex flex-wrap ga-1 mt-2">
        <v-chip
          v-for="item in counts"
          :key="item.category"
          size="x-small"
          variant="tonal"
          :color="item.category === 'unverified_billing' || item.category === 'ccx_only' ? undefined : 'warning'"
        >
          {{ t(`siteOnboarding.audit.category.${item.category}`) }} {{ item.count }}
        </v-chip>
      </div>
      <div v-else class="text-success mt-1">{{ t('siteOnboarding.audit.clean') }}</div>
      <details v-if="report.issues.length" class="mt-2">
        <summary>{{ t('siteOnboarding.audit.issues', { count: report.issues.length }) }}</summary>
        <ul class="audit-issues mt-1">
          <li v-for="(issue, index) in report.issues" :key="index" class="text-caption py-1">
            <div class="d-flex flex-wrap ga-2 text-medium-emphasis">
              <span>{{ new Date(issue.time).toLocaleString() }}</span>
              <span>{{ t(`siteOnboarding.audit.category.${issue.category}`) }}</span>
              <span v-if="issue.model">{{ issue.model }}</span>
              <span v-if="issue.channel">{{ issue.channel }}</span>
              <code v-if="issue.keyMask">{{ issue.keyMask }}</code>
              <code v-if="issue.requestId">{{ issue.requestId }}</code>
            </div>
            <div>{{ issue.detail }}</div>
          </li>
        </ul>
      </details>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from '../i18n'
import type { SiteUsageAuditReport } from '../services/api-types'
import { usageAuditCategoryCounts, usageAuditDeviationPercent } from '../utils/siteAccess'

const { report, error } = defineProps<{ report?: SiteUsageAuditReport; error?: string }>()
const { t } = useI18n()

const counts = computed(() => (report ? usageAuditCategoryCounts(report) : []))
const windowHours = computed(() =>
  report ? Math.round((Date.parse(report.windowEnd) - Date.parse(report.windowStart)) / 3_600_000) : 0
)
const deviationText = computed(() => {
  const deviation = report ? usageAuditDeviationPercent(report) : null
  return deviation == null ? '-' : `${deviation >= 0 ? '+' : ''}${deviation.toFixed(1)}%`
})

function formatUSD(value: number) {
  return `$${value.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 4 })}`
}
</script>

<style scoped>
.audit-issues {
  list-style: none;
  padding: 0;
}
.audit-issues > li + li {
  border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
summary {
  cursor: pointer;
}
</style>
