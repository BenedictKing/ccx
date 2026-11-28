import { isValidUrl } from './quick-input-parser'
import { buildExpectedRequestUrl, type ServiceType } from './base-url-semantics'

import { expectedChannelEndpoint, type ChannelKind } from '../../../../shared/channel-endpoint'

export interface ExpectedRequestUrlItem {
  baseUrl: string
  expectedUrl: string
}

export function buildExpectedRequestUrls(
  channelType: ChannelKind,
  serviceType: ServiceType,
  baseUrl?: string,
  baseUrls?: string[]
): ExpectedRequestUrlItem[] {
  if (!serviceType) return []

  const urls: string[] = []
  if (baseUrls && baseUrls.length > 0) {
    urls.push(...baseUrls)
  } else if (baseUrl) {
    urls.push(baseUrl)
  }

  if (urls.length === 0) return []

  const endpoint = expectedChannelEndpoint(channelType, serviceType)
  if (!endpoint) return []

  return urls
    .filter(url => url && isValidUrl(url.replace(/#$/, '')))
    .map(rawUrl => ({
      baseUrl: rawUrl,
      expectedUrl: buildExpectedRequestUrl(serviceType, endpoint, rawUrl)
    }))
}
