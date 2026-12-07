import type { DisabledGroupModelInfo } from '../services/api-types'

export function groupModelPolicyKey(record: Pick<DisabledGroupModelInfo, 'quotaGroup' | 'key' | 'model'>): string {
  const group = record.quotaGroup?.trim() || ''
  return JSON.stringify([
    group ? 'group' : 'key',
    group || record.key?.trim() || '',
    record.model.trim().toLowerCase(),
  ])
}

export {
  availableChannelApiKeyCount,
  channelKeySchedulability,
  disabledChannelApiKeyCount,
  disabledKeyReasonLabelKey,
  disabledKeyRecoverMessage,
  isAutoRecoverableDisabledReason,
  keyIssueMessage,
  pausedChannelApiKeyCount,
  uniqueDisabledApiKeys,
  type KeyIssue,
  type KeyIssueKind,
  type KeySchedulability,
  type KeyStatusItem,
} from '../../../shared/channel-key-status'
