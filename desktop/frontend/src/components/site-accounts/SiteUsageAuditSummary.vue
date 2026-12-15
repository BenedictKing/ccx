<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Button } from '@/components/ui/button'
import { useAdminApi } from '@/composables/useAdminApi'
import { useLanguage } from '@/composables/useLanguage'
import type { SiteAccount, SiteUsageAuditReport } from '../../../../../frontend/src/services/api-types'

// 类别顺序与 Web 端 USAGE_AUDIT_CATEGORIES 保持一致。
const CATEGORIES = [
  'site_only',
  'charged_failure',
  'charged_cancel',
  'charged_retry',
  'token_mismatch',
  'formula_mismatch',
  'group_ratio_mismatch',
  'model_ratio_mismatch',
  'cache_not_discounted',
  'model_mapped',
  'ccx_only',
  'unverified_billing'
]

const props = defineProps<{ account: SiteAccount; disabled?: boolean }>()
const { t } = useLanguage()
const api = useAdminApi()
const freshReport = ref<SiteUsageAuditReport>()
const runError = ref('')
const running = ref(false)
watch(
  () => props.account.uid,
  () => {
    freshReport.value = undefined
    runError.value = ''
  }
)

const report = computed(() => freshReport.value ?? props.account.lastUsageAudit)
const error = computed(() => runError.value || (freshReport.value ? '' : props.account.lastUsageAuditError || ''))
const counts = computed(() =>
  report.value ? CATEGORIES.filter(category => (report.value?.counts?.[category] ?? 0) > 0) : []
)
const windowHours = computed(() =>
  report.value
    ? String(Math.round((Date.parse(report.value.windowEnd) - Date.parse(report.value.windowStart)) / 3_600_000))
    : ''
)
const deviation = computed(() => {
  const value = report.value
  if (!value?.siteCostUSD) return '-'
  const percent = ((value.ccxCostUSD - value.siteCostUSD) / value.siteCostUSD) * 100
  return `${percent >= 0 ? '+' : ''}${percent.toFixed(1)}%`
})

function usd(value: number) {
  return `$${value.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 4 })}`
}

async function runAudit() {
  if (running.value) return
  const uid = props.account.uid
  running.value = true
  runError.value = ''
  try {
    const response = await api.post<{ report?: SiteUsageAuditReport; error?: string }>(
      `/api/siteaccess/accounts/${encodeURIComponent(uid)}/usage-audit?hours=24`
    )
    if (props.account.uid !== uid) return
    if (response.report) freshReport.value = response.report
    else runError.value = response.error || t('siteOnboarding.audit.unavailable')
  } catch (err) {
    if (props.account.uid === uid) runError.value = err instanceof Error ? err.message : String(err)
  } finally {
    running.value = false
  }
}
</script>

<template>
  <div class="space-y-2 text-xs">
    <div class="flex flex-wrap items-center gap-x-3 gap-y-2">
      <h5 class="text-sm font-medium">{{ t('siteOnboarding.audit.title') }}</h5>
      <span v-if="report" class="text-muted-foreground">
        {{
          t('siteOnboarding.audit.window', { hours: windowHours, time: new Date(report.generatedAt).toLocaleString() })
        }}
      </span>
      <Button size="sm" variant="outline" type="button" :disabled="disabled || running" @click="runAudit">
        {{ t('siteOnboarding.audit.run') }}
      </Button>
    </div>
    <p v-if="error" role="alert" class="break-words text-destructive">
      {{ t('siteOnboarding.audit.failed', { error }) }}
    </p>
    <template v-if="report">
      <p class="text-muted-foreground">
        {{
          t('siteOnboarding.audit.summary', {
            logs: String(report.siteLogs),
            matched: String(report.matched),
            attempts: String(report.ccxAttempts)
          })
        }}
        <span v-if="report.beforeCapture">{{
          t('siteOnboarding.audit.beforeCapture', { count: String(report.beforeCapture) })
        }}</span>
      </p>
      <p v-if="report.siteCostUSD || report.ccxCostUSD">
        {{ t('siteOnboarding.audit.cost', { site: usd(report.siteCostUSD), ccx: usd(report.ccxCostUSD), deviation }) }}
      </p>
      <p v-if="!report.complete" class="text-amber-600">{{ t('siteOnboarding.audit.incomplete') }}</p>
      <div v-if="counts.length" class="flex flex-wrap gap-1">
        <span v-for="category in counts" :key="category" class="rounded-md bg-muted px-2 py-0.5">
          {{ t(`siteOnboarding.audit.category.${category}`) }} {{ report.counts[category] }}
        </span>
      </div>
      <p v-else class="text-emerald-600">{{ t('siteOnboarding.audit.clean') }}</p>
      <details v-if="report.issues.length">
        <summary class="cursor-pointer">
          {{ t('siteOnboarding.audit.issues', { count: String(report.issues.length) }) }}
        </summary>
        <ul class="mt-1 divide-y divide-border rounded-md border border-border">
          <li v-for="(issue, index) in report.issues" :key="index" class="space-y-0.5 px-3 py-1.5">
            <div class="flex flex-wrap gap-2 text-muted-foreground">
              <span>{{ new Date(issue.time).toLocaleString() }}</span>
              <span>{{ t(`siteOnboarding.audit.category.${issue.category}`) }}</span>
              <span v-if="issue.model">{{ issue.model }}</span>
              <span v-if="issue.channel">{{ issue.channel }}</span>
              <code v-if="issue.keyMask">{{ issue.keyMask }}</code>
              <code v-if="issue.requestId">{{ issue.requestId }}</code>
            </div>
            <div class="break-words">{{ issue.detail }}</div>
          </li>
        </ul>
      </details>
    </template>
  </div>
</template>
