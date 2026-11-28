import { describe, expect, it } from 'vitest'
import { expectedChannelEndpoint } from '../../../shared/channel-endpoint'

describe('渠道请求端点策略', () => {
  it.each([
    ['messages', 'openai', '/chat/completions'],
    ['messages', 'claude', '/messages'],
    ['messages', 'gemini', '/models/{model}:generateContent'],
    ['messages', 'responses', '/responses'],
    ['chat', 'copilot', '/responses'],
    ['responses', 'claude', '/messages'],
    ['responses', 'gemini', '/models/{model}:generateContent'],
    ['responses', 'openai', '/chat/completions'],
    ['images', 'gemini', '/images/generations'],
    ['vectors', 'claude', '/embeddings'],
  ] as const)('%s / %s 使用唯一约定的端点', (channel, service, expected) => {
    expect(expectedChannelEndpoint(channel, service)).toBe(expected)
  })

  it('空服务类型不显示未定义请求', () => {
    expect(expectedChannelEndpoint('messages', '')).toBeUndefined()
  })
})
