<template>
  <div class="site-onboarding-view">
    <v-card v-if="wizardOpen" ref="wizardCard" class="mb-4">
      <div class="section-header">
        <div>
          <h2 class="text-h6">{{ t('siteOnboarding.title') }}</h2>
          <p class="text-body-2 text-medium-emphasis">{{ t('siteOnboarding.subtitle') }}</p>
        </div>
      </div>
      <v-card-text class="wizard-body">
        <SiteOnboardingWizard
          :accounts="accounts"
          :initial-account-uid="wizardAccountUid"
          @changed="refresh()"
          @provisioned="finishWizard"
          @cancel="wizardOpen = false"
        />
      </v-card-text>
    </v-card>

    <v-card>
      <div class="section-header">
        <div>
          <h2 class="text-h6">{{ t('siteOnboarding.accounts') }}</h2>
          <p v-if="accounts.length" class="text-body-2 text-medium-emphasis">
            {{ t('siteOnboarding.accountsSummary', { sites: sites.length, accounts: accounts.length }) }}
          </p>
        </div>
        <v-btn
          v-if="!wizardOpen && accounts.length"
          color="primary"
          variant="tonal"
          prepend-icon="mdi-plus"
          @click="openWizard()"
        >
          {{ t('siteOnboarding.title') }}
        </v-btn>
      </div>
      <v-card-text>
        <v-progress-linear v-if="loading" indeterminate :aria-label="t('siteOnboarding.accounts')" />
        <v-alert v-if="loadError" type="error" variant="tonal" class="mb-3">
          {{ loadError }}
          <v-btn size="small" variant="text" :disabled="loading" @click="refresh()">{{
            t('siteOnboarding.reload')
          }}</v-btn>
        </v-alert>
        <div v-if="!loading && !loadError && !accounts.length" class="accounts-empty">
          <v-icon size="40" color="primary">mdi-server-network</v-icon>
          <h3 class="text-subtitle-1 font-weight-medium">{{ t('siteOnboarding.noAccounts') }}</h3>
          <p class="text-body-2 text-medium-emphasis">{{ t('siteOnboarding.noAccountsHint') }}</p>
          <v-btn
            v-if="!wizardOpen"
            class="mt-5"
            color="primary"
            variant="flat"
            prepend-icon="mdi-plus"
            @click="openWizard()"
          >
            {{ t('siteOnboarding.title') }}
          </v-btn>
        </div>
        <section v-for="[url, siteAccounts] in sites" :key="url" class="site-group">
          <h3 class="text-subtitle-1 font-weight-bold site-address">{{ url }}</h3>
          <article v-for="account in siteAccounts" :key="account.uid" class="site-account py-4">
            <div class="d-flex flex-wrap align-center justify-space-between ga-2 mb-2">
              <div class="d-flex flex-wrap align-center ga-2">
                <h4 class="text-subtitle-2 font-weight-bold">{{ formatSiteAccountIdentity(account, t) }}</h4>
                <v-chip size="small" variant="tonal">
                  {{
                    t(
                      account.credentialMode === 'key'
                        ? 'siteOnboarding.inferenceKey'
                        : 'siteOnboarding.managementCredential'
                    )
                  }}
                </v-chip>
                <code v-if="account.userId && account.maskedAccessToken" class="text-caption text-medium-emphasis">
                  {{ account.maskedAccessToken }}
                </code>
              </div>
              <div class="d-flex flex-wrap align-center ga-1">
                <v-btn v-if="!wizardOpen" size="small" variant="text" @click="openWizard(account.uid)">
                  {{ t('siteOnboarding.useAccount') }}
                </v-btn>
                <template v-if="account.credentialMode !== 'key'">
                  <v-btn
                    size="small"
                    variant="tonal"
                    color="primary"
                    :loading="active[account.uid] === 'sync'"
                    :disabled="!!active[account.uid]"
                    @click="syncAccount(account)"
                    >{{ t('siteOnboarding.reconcile') }}</v-btn
                  >
                  <v-btn
                    size="small"
                    variant="text"
                    :loading="active[account.uid] === 'balance'"
                    :disabled="!!active[account.uid]"
                    @click="showBalance(account)"
                    >{{ t('siteOnboarding.balance') }}</v-btn
                  >
                  <v-btn
                    v-if="account.siteType !== 'sub2api'"
                    size="small"
                    variant="text"
                    :loading="active[account.uid] === 'audit'"
                    :disabled="!!active[account.uid]"
                    @click="runUsageAudit(account)"
                    >{{ t('siteOnboarding.audit.run') }}</v-btn
                  >
                  <v-btn
                    size="small"
                    variant="text"
                    :loading="active[account.uid] === 'verify'"
                    :disabled="!!active[account.uid]"
                    @click="verify(account)"
                    >{{ t('siteOnboarding.verify') }}</v-btn
                  >
                </template>
                <v-btn
                  size="small"
                  variant="text"
                  color="error"
                  :disabled="!!active[account.uid]"
                  @click="accountToDelete = account"
                  >{{ t('siteOnboarding.delete') }}</v-btn
                >
              </div>
            </div>
            <SiteAccountOverview :account="account" />
            <v-alert
              v-if="messages[account.uid]"
              :type="messages[account.uid].type"
              variant="tonal"
              density="compact"
              class="mt-3"
            >
              <div class="site-result">{{ messages[account.uid].text }}</div>
            </v-alert>
          </article>
        </section>
      </v-card-text>
    </v-card>

    <v-dialog
      :model-value="!!accountToDelete"
      max-width="480"
      :persistent="deleting"
      @update:model-value="!$event && (accountToDelete = null)"
    >
      <v-card>
        <v-card-title>{{ t('siteOnboarding.deleteAccountTitle') }}</v-card-title>
        <v-card-text>
          <p v-if="accountToDelete" class="site-address font-weight-medium mb-2">
            {{ accountToDelete.baseUrl }} · {{ formatSiteAccountIdentity(accountToDelete, t) }}
          </p>
          {{ t('siteOnboarding.deleteAccountHint') }}
          <v-alert v-if="deleteError" type="error" variant="tonal" density="compact" class="mt-3">{{
            deleteError
          }}</v-alert>
        </v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn :disabled="deleting" @click="accountToDelete = null">{{ t('app.actions.cancel') }}</v-btn>
          <v-btn color="error" :loading="deleting" @click="remove">{{ t('siteOnboarding.delete') }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from '../i18n'
import api from '../services/api'
import type { SiteAccount } from '../services/api-types'
import { useAuthStore } from '../stores/auth'
import {
  formatSiteAccountIdentity,
  formatSiteSyncResult,
  siteBalanceSummary,
  usageAuditIssueTotal,
  siteErrorMessage,
  siteSyncError
} from '../utils/siteAccess'
import SiteAccountOverview from '../components/SiteAccountOverview.vue'
import SiteOnboardingWizard from '../components/SiteOnboardingWizard.vue'

const { t } = useI18n()
const auth = useAuthStore()
const accounts = ref<SiteAccount[]>([])
const sites = computed(() => {
  const grouped = new Map<string, SiteAccount[]>()
  for (const account of accounts.value) {
    const siteAccounts = grouped.get(account.baseUrl)
    if (siteAccounts) siteAccounts.push(account)
    else grouped.set(account.baseUrl, [account])
  }
  return [...grouped].sort(([a], [b]) => a.localeCompare(b))
})
const loading = ref(true)
const loadError = ref('')
const wizardOpen = ref(false)
const wizardAccountUid = ref<string>()
const wizardCard = useTemplateRef('wizardCard')
const active = ref<Record<string, string>>({})
type Result = { type: 'success' | 'warning' | 'error'; text: string }
const messages = ref<Record<string, Result>>({})
const accountToDelete = ref<SiteAccount | null>(null)
const deleting = ref(false)
const deleteError = ref('')
watch(accountToDelete, () => {
  deleteError.value = ''
})

let latestLoad = 0
async function refresh() {
  if (!auth.isAuthenticated || !auth.isInitialized) return
  const request = ++latestLoad
  loading.value = true
  loadError.value = ''
  try {
    const { accounts: list } = await api.listSiteAccounts()
    if (request === latestLoad) accounts.value = list
  } catch (error) {
    if (request === latestLoad) loadError.value = siteErrorMessage(error)
  } finally {
    if (request === latestLoad) loading.value = false
  }
}

async function openWizard(uid?: string) {
  wizardAccountUid.value = uid
  wizardOpen.value = true
  await nextTick()
  wizardCard.value?.$el.scrollIntoView({ block: 'start' })
}

function finishWizard() {
  wizardOpen.value = false
  void refresh()
}

async function runAction(
  account: SiteAccount,
  action: 'verify' | 'sync' | 'balance' | 'audit',
  run: () => Promise<Result>
) {
  if (active.value[account.uid]) return
  active.value[account.uid] = action
  delete messages.value[account.uid]
  try {
    messages.value[account.uid] = await run()
  } catch (error) {
    if (auth.isAuthenticated) {
      messages.value[account.uid] = {
        type: 'error',
        text: action === 'sync' ? siteSyncError(error, t) : siteErrorMessage(error)
      }
    }
  } finally {
    await refresh()
    delete active.value[account.uid]
  }
}

function verify(account: SiteAccount) {
  return runAction(account, 'verify', async () => {
    const result = await api.verifySiteAccount(account.uid)
    return result.verified
      ? { type: 'success', text: t('siteOnboarding.verifyOk', { url: account.baseUrl }) }
      : { type: 'warning', text: result.error || t('siteOnboarding.inspectionNotVerified') }
  })
}

function showBalance(account: SiteAccount) {
  return runAction(account, 'balance', async () => {
    const result = await api.getSiteAccountBalance(account.uid)
    return result.identified && result.balance
      ? { type: 'success', text: siteBalanceSummary(result.balance, t) }
      : { type: 'warning', text: result.error || t('siteOnboarding.balanceUnavailable') }
  })
}

function runUsageAudit(account: SiteAccount) {
  return runAction(account, 'audit', async () => {
    const result = await api.runSiteUsageAudit(account.uid)
    if (!result.report) return { type: 'warning', text: result.error || t('siteOnboarding.audit.unavailable') }
    const issues = usageAuditIssueTotal(result.report)
    return issues
      ? { type: 'warning', text: t('siteOnboarding.audit.doneWithIssues', { count: issues }) }
      : { type: 'success', text: t('siteOnboarding.audit.doneClean') }
  })
}

function syncAccount(account: SiteAccount) {
  return runAction(account, 'sync', async () => {
    const { actions } = await api.reconcileSiteAccount(account.uid)
    const incomplete = actions.some(action => action.action === 'error' || action.action === 'pricing_unavailable')
    return { type: incomplete ? 'warning' : 'success', text: formatSiteSyncResult(actions, t) }
  })
}

async function remove() {
  if (!accountToDelete.value || deleting.value) return
  deleting.value = true
  deleteError.value = ''
  try {
    await api.deleteSiteAccount(accountToDelete.value.uid)
    accountToDelete.value = null
    await refresh()
  } catch (error) {
    deleteError.value = siteErrorMessage(error)
  } finally {
    deleting.value = false
  }
}

watch(
  [() => auth.isInitialized, () => auth.isAuthenticated, () => auth.sessionVersion],
  ([initialized, loggedIn]) => {
    if (initialized && loggedIn) {
      void refresh()
    } else {
      latestLoad++
      accounts.value = []
      messages.value = {}
      loadError.value = ''
      wizardOpen.value = false
      accountToDelete.value = null
      loading.value = false
    }
  },
  { immediate: true }
)
</script>

<style scoped>
.section-header {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px 16px;
  padding: 16px 16px 4px;
}
.section-header h2,
.section-header p {
  margin-block: 0;
}
.accounts-empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  padding: 40px 16px;
  border: 1px dashed rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 8px;
}
.accounts-empty h3 {
  margin: 12px 0 0;
}
.accounts-empty p {
  max-width: 480px;
  margin: 8px 0 0;
}
.site-group + .site-group {
  margin-top: 20px;
}
.site-address,
.site-result {
  overflow-wrap: anywhere;
}
.site-result {
  white-space: pre-line;
}
.site-account + .site-account {
  border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
}
@media (max-width: 599px) {
  .wizard-body {
    padding-inline: 8px;
  }
}
</style>
