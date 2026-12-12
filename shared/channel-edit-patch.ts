export function stableStringify(value: unknown): string {
  if (Array.isArray(value)) return `[${value.map(stableStringify).join(',')}]`
  if (value && typeof value === 'object') {
    const record = value as Record<string, unknown>
    return `{${Object.keys(record)
      .sort()
      .filter(key => record[key] !== undefined)
      .map(key => `${JSON.stringify(key)}:${stableStringify(record[key])}`)
      .join(',')}}`
  }
  return JSON.stringify(value) ?? 'null'
}

type Draft = {
  baseUrl?: string
  baseUrls?: readonly string[]
  apiKeys?: readonly string[]
  baseApiKeys?: readonly string[]
  apiKeyConfigs?: readonly { key: string }[]
}

export function channelEditPatch<T extends Draft>(
  draft: T,
  opened: T
): Partial<T> & { baseApiKeyConfigs?: Draft['apiKeyConfigs'] } {
  const patch: Partial<T> & { baseApiKeyConfigs?: Draft['apiKeyConfigs'] } = {}
  for (const key of Object.keys(draft) as (keyof T)[]) {
    if (draft[key] !== undefined && stableStringify(draft[key]) !== stableStringify(opened[key])) {
      patch[key] = draft[key]
    }
  }
  // Sending baseUrl alone is the existing API operation for clearing old alternate URLs.
  if (opened.baseUrls?.length && !draft.baseUrls?.length) patch.baseUrl = draft.baseUrl
  if (patch.apiKeys !== undefined) patch.baseApiKeys = draft.baseApiKeys
  if (patch.apiKeyConfigs !== undefined) patch.baseApiKeyConfigs = opened.apiKeyConfigs ?? []
  return patch
}
