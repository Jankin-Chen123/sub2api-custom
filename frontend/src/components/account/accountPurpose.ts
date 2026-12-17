import type { AccountPurpose } from '@/types'

export const CANGYUAN_BASE_URL = 'https://ai.cangyuansuanli.cn/v1'

export function syncedImageModels(mapping?: Record<string, unknown>): string[] {
  return Object.entries(mapping ?? {}).filter(([name, target]) =>
    name === target && /^gpt-image-[2-9][a-z0-9.-]*$|^gpt-image-[1-9]\d+[a-z0-9.-]*$/.test(name) && !/-[124]k$/.test(name)
  ).map(([name]) => name)
}

export function resolveAccountPurpose(extra?: Record<string, unknown> | null): AccountPurpose {
  return extra?.account_purpose === 'image_only' ? 'image_only' : 'general'
}

export function applyAccountPurpose(
  extra: Record<string, unknown> | undefined,
  purpose: AccountPurpose
): Record<string, unknown> | undefined {
  const next = { ...(extra || {}) }
  if (purpose === 'image_only') {
    next.account_purpose = 'image_only'
  } else {
    delete next.account_purpose
  }
  return Object.keys(next).length > 0 ? next : undefined
}

export function applyCreatedAccountPurpose(
  extra: Record<string, unknown> | undefined,
  platform: string,
  purpose: AccountPurpose
): Record<string, unknown> | undefined {
  return applyAccountPurpose(extra, platform === 'openai' ? purpose : 'general')
}
