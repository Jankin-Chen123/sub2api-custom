import { describe, expect, it } from 'vitest'

import {
  CANGYUAN_BASE_URL,
  isLegacyCangyuanPreset,
  applyAccountPurpose,
  applyCreatedAccountPurpose,
  resolveAccountPurpose
} from '../accountPurpose'

describe('accountPurpose', () => {
  it('defaults legacy and unknown values to general', () => {
    expect(resolveAccountPurpose()).toBe('general')
    expect(resolveAccountPurpose({})).toBe('general')
    expect(resolveAccountPurpose({ account_purpose: 'unknown' })).toBe('general')
  })

  it('recognizes image-only accounts', () => {
    expect(resolveAccountPurpose({ account_purpose: 'image_only' })).toBe('image_only')
  })

  it('writes image-only and removes the default general value', () => {
    expect(applyAccountPurpose({ quota_limit: 10 }, 'image_only')).toEqual({
      quota_limit: 10,
      account_purpose: 'image_only'
    })
    expect(applyAccountPurpose({ account_purpose: 'image_only' }, 'general')).toBeUndefined()
  })

  it('recognizes only the complete historical preset', () => {
    expect(CANGYUAN_BASE_URL).toBe('https://ai.cangyuansuanli.cn/v1')
    const preset: Record<string, string> = {}
    for (const model of ['gpt-image-2', 'gpt-image-2.5-flare', 'gpt-image-2.5-sunburst']) {
      for (const tier of ['1k', '2k', '4k']) preset[model + '-' + tier] = model + '-' + tier
    }
    expect(isLegacyCangyuanPreset(preset)).toBe(true)
    delete preset['gpt-image-2-1k']
    expect(isLegacyCangyuanPreset(preset)).toBe(false)
    expect(isLegacyCangyuanPreset({ 'gpt-image-2': 'gpt-image-2' })).toBe(false)
  })

  it('only writes image-only purpose for OpenAI API-key creation', () => {
    expect(applyCreatedAccountPurpose({}, 'openai', 'image_only')).toEqual({
      account_purpose: 'image_only'
    })
    expect(applyCreatedAccountPurpose({}, 'gemini', 'image_only')).toBeUndefined()
  })
})
