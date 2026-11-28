export type ChannelKind = 'messages' | 'chat' | 'responses' | 'gemini' | 'images' | 'vectors'
export type ChannelServiceType = 'openai' | 'gemini' | 'claude' | 'responses' | 'copilot' | ''

export function expectedChannelEndpoint(
  channelType: ChannelKind,
  serviceType: ChannelServiceType,
): string | undefined {
  if (!serviceType) return undefined
  if (channelType === 'vectors') return '/embeddings'
  if (channelType === 'images') return '/images/generations'

  if (channelType === 'responses') {
    if (serviceType === 'responses' || serviceType === 'copilot') return '/responses'
    if (serviceType === 'claude') return '/messages'
    if (serviceType === 'gemini') return '/models/{model}:generateContent'
    return '/chat/completions'
  }

  if (serviceType === 'claude') return '/messages'
  if (serviceType === 'gemini') return '/models/{model}:generateContent'
  if (serviceType === 'responses' || serviceType === 'copilot') return '/responses'
  return '/chat/completions'
}
