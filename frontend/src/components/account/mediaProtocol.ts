export interface MediaProtocolRule { model: string; protocol: string }

export function readMediaProtocolRules(credentials?: Record<string, unknown>): MediaProtocolRule[] {
  const raw = credentials?.media_protocols
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return []
  return Object.entries(raw as Record<string, unknown>)
    .filter((entry): entry is [string, string] => typeof entry[1] === 'string')
    .map(([model, protocol]) => ({ model, protocol }))
}

export function applyMediaProtocolRules(credentials: Record<string, unknown>, rules: MediaProtocolRule[], maxTokens: number | null) {
  const mapping: Record<string, string> = {}
  for (const rule of rules) {
    const model = rule.model.trim()
    if (model && rule.protocol) mapping[model] = rule.protocol
  }
  if (Object.keys(mapping).length) credentials.media_protocols = mapping
  else delete credentials.media_protocols
  if (maxTokens && Number.isInteger(maxTokens) && maxTokens > 0) credentials.media_video_max_output_tokens = maxTokens
  else delete credentials.media_video_max_output_tokens
}
