<template>
  <v-dialog :model-value="show" max-width="760" persistent @update:model-value="$emit('update:show', $event)">
    <v-card rounded="lg">
      <v-card-title class="d-flex align-center ga-2">
        <v-icon color="primary">{{ mode === 'bind' ? 'mdi-account-switch' : 'mdi-source-branch' }}</v-icon>
        {{ t(mode === 'bind' ? 'channelEditor.accountBinding.title' : 'channelEditor.accountBinding.copyTitle') }}
      </v-card-title>
      <v-card-subtitle class="text-wrap">{{
        t(mode === 'bind' ? 'channelEditor.accountBinding.subtitle' : 'channelEditor.accountBinding.copySubtitle')
      }}</v-card-subtitle>
      <v-card-text>
        <v-alert v-if="mode === 'bind'" type="info" variant="tonal" density="compact" class="mb-4">
          {{ t('channelEditor.accountBinding.currentKey') }}: <code>{{ maskApiKey(apiKey) }}</code>
        </v-alert>
        <v-alert variant="text" density="compact" class="px-0 mb-2">
          {{ t(mode === 'bind' ? 'channelEditor.accountBinding.bindHint' : 'channelEditor.accountBinding.copyHint') }}
        </v-alert>

        <v-select
          v-model="selectedAccountUid"
          :items="accountOptions"
          :label="t('channelEditor.accountBinding.account')"
          :loading="loadingAccounts"
          :disabled="loadingAccounts || saving"
          variant="outlined"
          density="compact"
        />
        <template v-if="needsCredential">
          <v-row dense>
            <v-col cols="12" md="6">
              <v-select
                v-model="siteType"
                :items="['newapi', 'sub2api']"
                :label="t('siteOnboarding.siteType')"
                :disabled="saving"
                variant="outlined"
                density="compact"
              />
            </v-col>
            <v-col cols="12" md="6">
              <v-select
                v-model="authTokenMode"
                :items="authModes"
                :label="t('siteOnboarding.authMode')"
                :disabled="saving"
                variant="outlined"
                density="compact"
              />
            </v-col>
          </v-row>
          <v-text-field
            v-model="accessToken"
            :label="t('siteOnboarding.accessToken')"
            :disabled="saving"
            type="password"
            variant="outlined"
            density="compact"
            :hint="t('siteOnboarding.accessTokenHint')"
            persistent-hint
          />
          <v-text-field
            v-model="userId"
            :label="t('siteOnboarding.userId')"
            :disabled="saving"
            :hint="t('siteOnboarding.userIdHint')"
            variant="outlined"
            density="compact"
          />
          <p class="text-body-2 text-medium-emphasis mb-2">{{ t('siteOnboarding.draftHint') }}</p>
        </template>

        <div class="d-flex justify-end mb-3">
          <v-btn
            color="primary"
            variant="tonal"
            :loading="loadingRemote"
            :disabled="!canLoadRemote"
            @click="loadRemote"
          >
            {{ t('channelEditor.accountBinding.loadRemote') }}
          </v-btn>
        </div>

        <template v-if="remoteLoaded">
          <v-select
            v-model="selectedGroup"
            :items="groupOptions"
            :label="t('channelEditor.accountBinding.group')"
            :disabled="saving"
            variant="outlined"
            density="compact"
          />
          <v-select
            v-model="remoteTokenId"
            :items="remoteKeyOptions"
            :label="t('channelEditor.accountBinding.remoteKey')"
            :disabled="!selectedGroup || saving"
            :hint="
              t(
                mode === 'bind'
                  ? 'channelEditor.accountBinding.remoteBindHint'
                  : 'channelEditor.accountBinding.remoteCopyHint'
              )
            "
            persistent-hint
            variant="outlined"
            density="compact"
          />
        </template>
        <v-alert v-if="message" :type="messageType" variant="tonal" density="compact" class="mt-3">{{
          message
        }}</v-alert>
      </v-card-text>
      <v-card-actions class="flex-wrap">
        <v-btn
          v-if="mode === 'bind' && currentBinding"
          color="warning"
          variant="text"
          :loading="saving"
          @click="unbind"
        >
          {{ t('channelEditor.accountBinding.unbindKey') }}
        </v-btn>
        <v-spacer />
        <v-btn variant="text" :disabled="saving" @click="$emit('update:show', false)">{{
          t('app.actions.cancel')
        }}</v-btn>
        <v-btn color="primary" :loading="saving" :disabled="!canSubmit" @click="submit">
          {{
            t(mode === 'bind' ? 'channelEditor.accountBinding.confirmBind' : 'channelEditor.accountBinding.createCopy')
          }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from '../../i18n'
import api, { isChannelIdentityConflict } from '../../services/api'
import type {
  Channel,
  SiteAccount,
  SiteAccountUpsertRequest,
  SiteGroupPreview,
  SiteRemoteKey
} from '../../services/api-types'
import { maskApiKey } from '../../utils/apiKeyMask'
import { formatSiteGroupLabel } from '../../utils/groupMultiplier'
import { formatSiteAccountIdentity, siteErrorMessage, sortSiteGroups, sourceAccountUid } from '../../utils/siteAccess'

const NEW_ACCOUNT = '__new__'
// bind：Key 行绑定站点账号；copy：渠道“分组与倍率”区块按其他分组创建渠道副本，apiKey 仅作为附加配置模板。
const props = withDefaults(
  defineProps<{ show: boolean; channel: Channel; channelType: string; apiKey: string; mode?: 'bind' | 'copy' }>(),
  { mode: 'bind' }
)
const emit = defineEmits<{ 'update:show': [boolean]; updated: [] }>()
const { t } = useI18n()

const accounts = ref<SiteAccount[]>([])
const loadingAccounts = ref(false)
const loadingRemote = ref(false)
const saving = ref(false)
const selectedAccountUid = ref(NEW_ACCOUNT)
const siteType = ref('newapi')
const authTokenMode = ref('bearer')
const accessToken = ref('')
const userId = ref('')
const groups = ref<SiteGroupPreview[]>([])
const remoteKeys = ref<SiteRemoteKey[]>([])
const remoteLoaded = ref(false)
const loadedAccount = ref<SiteAccount | null>(null)
const pendingCredential = ref<SiteAccountUpsertRequest | null>(null)
const selectedGroup = ref('')
const remoteTokenId = ref(0)
const message = ref('')
const messageType = ref<'success' | 'error'>('success')
const authModes = [
  { title: 'Bearer', value: 'bearer' },
  { title: 'Raw (fork)', value: 'raw_auth' }
]

const currentConfig = computed(() => props.channel.apiKeyConfigs?.find(config => config.key === props.apiKey))
const currentBinding = computed(() => sourceAccountUid(currentConfig.value, props.channel.siteAccountUid))
const selectedAccount = computed(() => accounts.value.find(account => account.uid === selectedAccountUid.value))
const needsCredential = computed(() => selectedAccountUid.value === NEW_ACCOUNT)
const accountOptions = computed(() => [
  { title: t('channelEditor.accountBinding.newAccount'), value: NEW_ACCOUNT },
  ...accounts.value
    .filter(account => account.credentialMode !== 'key')
    .map(account => ({
      title: `${account.baseUrl} · ${formatSiteAccountIdentity(account, t)}`,
      value: account.uid
    }))
])
const groupOptions = computed(() =>
  groups.value.map(group => ({
    title: formatSiteGroupLabel(group.displayName || group.name, group.ratio),
    value: group.name
  }))
)
const remoteKeyOptions = computed(() => {
  const items = remoteKeys.value
    .filter(key => key.group === selectedGroup.value && (key.status === 0 || key.status === 1))
    .map(key => ({ title: `${key.name} · #${key.id}`, value: key.id }))
  if (props.mode === 'copy') items.unshift({ title: t('channelEditor.accountBinding.createRemoteKey'), value: 0 })
  return items
})
const canLoadRemote = computed(
  () =>
    !loadingAccounts.value &&
    !saving.value &&
    (needsCredential.value ? !!accessToken.value.trim() : !!selectedAccount.value)
)
const canSubmit = computed(
  () =>
    !saving.value && remoteLoaded.value && !!selectedGroup.value && (props.mode === 'copy' || remoteTokenId.value > 0)
)

let remoteLoad = 0
watch(
  () => [props.show, props.apiKey, props.mode],
  ([show]) => {
    if (show) void initialize()
    else {
      accessToken.value = ''
      resetRemote()
    }
  },
  { immediate: true }
)
watch([selectedAccountUid, accessToken, userId, siteType, authTokenMode], resetRemote, { flush: 'sync' })
watch(selectedGroup, () => {
  const current = currentConfig.value
  remoteTokenId.value =
    current?.sourceAccountUid === loadedAccount.value?.uid &&
    current &&
    current.sourceRemoteTokenId &&
    remoteKeys.value.some(key => key.id === current.sourceRemoteTokenId && key.group === selectedGroup.value)
      ? current.sourceRemoteTokenId
      : props.mode === 'copy'
        ? 0
        : -1
})

async function initialize() {
  message.value = ''
  accessToken.value = ''
  resetRemote()
  loadingAccounts.value = true
  try {
    accounts.value = (await api.listSiteAccounts()).accounts || []
    if (!props.show) return
    const currentUid = currentBinding.value || props.channel.siteAccountUid
    const account = accounts.value.find(item => item.uid === currentUid && item.credentialMode !== 'key')
    selectedAccountUid.value = account?.uid ?? NEW_ACCOUNT
    siteType.value = account?.siteType || 'newapi'
    userId.value = account?.userId || ''
    authTokenMode.value = account?.authTokenMode || 'bearer'
  } catch (error) {
    showError(error)
  } finally {
    loadingAccounts.value = false
  }
}

function resetRemote() {
  remoteLoad++
  loadingRemote.value = false
  groups.value = []
  remoteKeys.value = []
  remoteLoaded.value = false
  loadedAccount.value = null
  pendingCredential.value = null
  selectedGroup.value = ''
  remoteTokenId.value = -1
}

async function loadRemote() {
  if (!canLoadRemote.value || loadingRemote.value) return
  resetRemote()
  const load = remoteLoad
  loadingRemote.value = true
  message.value = ''
  try {
    let account = selectedAccount.value
    let availableGroups: SiteGroupPreview[]
    let availableKeys: SiteRemoteKey[]
    if (account) {
      const [groupResponse, keyResponse] = await Promise.all([
        api.getSiteAccountGroups(account.uid),
        api.getSiteAccountKeys(account.uid)
      ])
      if (!groupResponse.identified)
        throw new Error(groupResponse.error || t('channelEditor.accountBinding.remoteLoadFailed'))
      availableGroups = groupResponse.groups ?? []
      availableKeys = keyResponse.keys ?? []
    } else {
      const draft: SiteAccountUpsertRequest = {
        siteType: siteType.value,
        credentialMode: 'management',
        baseUrl: props.channel.baseUrl,
        userId: userId.value.trim() || undefined,
        authTokenMode: authTokenMode.value,
        accessToken: accessToken.value.trim()
      }
      const inspected = await api.inspectSiteAccount(draft)
      if (load !== remoteLoad) return
      if (inspected.groupsError || (inspected.keysError && props.mode === 'bind')) {
        throw new Error(inspected.groupsError || inspected.keysError)
      }
      account = inspected.account
      availableGroups = inspected.groups
      availableKeys = inspected.keys
      pendingCredential.value = { ...draft, baseUrl: account.baseUrl, userId: account.userId }
    }
    if (load !== remoteLoad) return
    loadedAccount.value = account
    groups.value = sortSiteGroups(availableGroups)
    if (!groups.value.length) throw new Error(t('siteOnboarding.noGroups'))
    remoteKeys.value = availableKeys
    const currentGroup = currentConfig.value?.quotaGroup?.startsWith(account.uid + '/')
      ? currentConfig.value.quotaGroup.slice(account.uid.length + 1)
      : props.channel.siteGroup
    // 复制时默认选中与当前渠道不同的分组。
    const preferred =
      props.mode === 'copy'
        ? groups.value.find(group => group.name !== props.channel.siteGroup)?.name
        : groups.value.find(group => group.name === currentGroup)?.name
    selectedGroup.value = preferred || groups.value[0]?.name || ''
    remoteLoaded.value = true
  } catch (error) {
    if (load === remoteLoad) showError(error)
  } finally {
    if (load === remoteLoad) loadingRemote.value = false
  }
}

async function submit() {
  if (!canSubmit.value || !loadedAccount.value) return
  const { channel, channelType, apiKey, mode } = props
  const group = selectedGroup.value
  const tokenId = remoteTokenId.value
  saving.value = true
  message.value = ''
  let savedCredential = false
  try {
    let account = loadedAccount.value
    if (pendingCredential.value) {
      const response = await api.upsertSiteAccount(pendingCredential.value)
      account = response.account
      loadedAccount.value = account
      pendingCredential.value = null
      savedCredential = true
    }
    const request = { accountUid: account.uid, apiKey, group, remoteTokenId: tokenId }
    if (mode === 'bind') {
      await api.bindSiteKey(channelType, channel.index, request, channel.channelUid)
    } else {
      await api.copySiteChannelGroup(channelType, channel.index, request, channel.channelUid)
    }
    emit('updated')
    emit('update:show', false)
  } catch (error) {
    showError(error)
    if (savedCredential) message.value = `${t('siteOnboarding.credentialsSaved')} ${message.value}`
  } finally {
    saving.value = false
  }
}

async function unbind() {
  if (saving.value) return
  const { channel, channelType, apiKey } = props
  saving.value = true
  message.value = ''
  try {
    await api.unbindSiteKey(channelType, channel.index, apiKey, channel.channelUid)
    emit('updated')
    emit('update:show', false)
  } catch (error) {
    showError(error)
  } finally {
    saving.value = false
  }
}

function showError(error: unknown) {
  messageType.value = 'error'
  if (isChannelIdentityConflict(error)) {
    emit('updated')
    message.value = t('toast.channelListChanged')
    return
  }
  message.value = siteErrorMessage(error)
}
</script>
