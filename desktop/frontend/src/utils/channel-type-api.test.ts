import { beforeEach, describe, expect, it, vi } from 'vitest'
import { getChannelTypeApi } from './channel-type-api'

const adminApi = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  put: vi.fn(),
  patch: vi.fn(),
  del: vi.fn()
}))

const channelTypes = ['messages', 'chat', 'responses', 'gemini', 'images', 'vectors'] as const

vi.mock('@/composables/useAdminApi', () => ({
  useAdminApi: () => adminApi
}))

describe('getChannelTypeApi', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('sends apiKey when adding a channel key', async () => {
    await getChannelTypeApi('vectors').addApiKey(2, 'sk-test')

    expect(adminApi.post).toHaveBeenCalledWith('/api/vectors/channels/2/keys', {
      apiKey: 'sk-test'
    })
  })

  it('keeps api keys encoded in path operations', async () => {
    await getChannelTypeApi('vectors').removeApiKey(2, 'sk/a+b')
    await getChannelTypeApi('vectors').moveApiKeyToTop(2, 'sk/a+b')
    await getChannelTypeApi('vectors').moveApiKeyToBottom(2, 'sk/a+b')

    expect(adminApi.del).toHaveBeenCalledWith('/api/vectors/channels/2/keys/sk%2Fa%2Bb')
    expect(adminApi.post).toHaveBeenCalledWith('/api/vectors/channels/2/keys/sk%2Fa%2Bb/top')
    expect(adminApi.post).toHaveBeenCalledWith('/api/vectors/channels/2/keys/sk%2Fa%2Bb/bottom')
  })

  it.each(channelTypes)('%s keeps channel CRUD and key operations on its protocol route', async channelType => {
    const api = getChannelTypeApi(channelType)
    const channel = { name: 'created', serviceType: 'openai', baseUrl: 'https://example.test' }
    const update = { name: 'updated' }
    const key = 'sk/a+b'
    const uid = 'uid /?&='

    await api.getChannels()
    await api.addChannel(channel)
    await api.updateChannel(4, update)
    await api.deleteChannel(4, uid)
    await api.addApiKey(4, key)
    await api.removeApiKey(4, key)
    await api.restoreApiKey(4, key)
    await api.moveApiKeyToTop(4, key)
    await api.moveApiKeyToBottom(4, key)

    expect(adminApi.get).toHaveBeenCalledWith(`/api/${channelType}/channels`)
    expect(adminApi.post).toHaveBeenNthCalledWith(1, `/api/${channelType}/channels`, channel)
    expect(adminApi.put).toHaveBeenCalledWith(`/api/${channelType}/channels/4`, update)
    expect(adminApi.del).toHaveBeenNthCalledWith(
      1,
      `/api/${channelType}/channels/4?expectedChannelUid=uid+%2F%3F%26%3D`
    )
    expect(adminApi.post).toHaveBeenNthCalledWith(2, `/api/${channelType}/channels/4/keys`, { apiKey: key })
    expect(adminApi.del).toHaveBeenNthCalledWith(2, `/api/${channelType}/channels/4/keys/sk%2Fa%2Bb`)
    expect(adminApi.post).toHaveBeenNthCalledWith(3, `/api/${channelType}/channels/4/keys/restore`, { apiKey: key })
    expect(adminApi.post).toHaveBeenNthCalledWith(4, `/api/${channelType}/channels/4/keys/sk%2Fa%2Bb/top`)
    expect(adminApi.post).toHaveBeenNthCalledWith(5, `/api/${channelType}/channels/4/keys/sk%2Fa%2Bb/bottom`)
  })

  it.each(channelTypes)('%s always sends the UID guard, including an empty legacy UID', async channelType => {
    await getChannelTypeApi(channelType).deleteChannel(4, '')

    expect(adminApi.del).toHaveBeenCalledWith(`/api/${channelType}/channels/4?expectedChannelUid=`)
  })

  it('趋势/历史请求带浏览器时区', async () => {
    const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
    const query = `duration=24h&timezone=${encodeURIComponent(timezone)}`
    const api = getChannelTypeApi('chat')

    await api.getGlobalStats('24h')
    await api.getMetricsHistory(undefined, '24h')
    await api.getKeyMetricsHistory(3, '24h')

    expect(adminApi.get).toHaveBeenNthCalledWith(1, `/api/chat/global/stats/history?${query}`)
    expect(adminApi.get).toHaveBeenNthCalledWith(2, `/api/chat/channels/metrics/history?${query}`)
    expect(adminApi.get).toHaveBeenNthCalledWith(3, `/api/chat/channels/3/keys/metrics/history?${query}`)
  })

  it('运行环境给不出时区时回退 UTC', async () => {
    const { historyQuery } = await import('./history-query')
    const spy = vi
      .spyOn(Intl.DateTimeFormat.prototype, 'resolvedOptions')
      .mockReturnValue({ timeZone: '' } as Intl.ResolvedDateTimeFormatOptions)
    try {
      expect(historyQuery('6h', '5m')).toBe('duration=6h&interval=5m&timezone=UTC')
    } finally {
      spy.mockRestore()
    }
  })
})
