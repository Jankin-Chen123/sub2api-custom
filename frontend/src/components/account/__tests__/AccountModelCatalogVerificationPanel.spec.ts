import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import type { AccountModelCatalogVerification } from '@/types'
import en from '@/i18n/locales/en/admin/accountModelCatalogVerification'
import zh from '@/i18n/locales/zh/admin/accountModelCatalogVerification'
import AccountModelCatalogVerificationPanel from '../AccountModelCatalogVerificationPanel.vue'

const { verifyUpstreamModelCatalog } = vi.hoisted(() => ({
  verifyUpstreamModelCatalog: vi.fn()
}))

vi.mock('@/api/admin', () => ({
  adminAPI: { accounts: { verifyUpstreamModelCatalog } }
}))

const notChecked: AccountModelCatalogVerification = {
  state: 'not_checked',
  mappings: [],
  model_cooldowns: [],
  recovered_models: []
}

const checked: AccountModelCatalogVerification = {
  state: 'verified',
  checked_at: '2026-12-15T04:00:00Z',
  mappings: [
    { requested_model: 'friendly-model', upstream_model: 'listed-model', status: 'listed' },
    { requested_model: 'missing-model', upstream_model: 'uncatalogued-model', status: 'not_listed' },
    { requested_model: 'family-*', status: 'unverifiable' }
  ],
  model_cooldowns: [],
  recovered_models: []
}

function mountPanel(verification = notChecked, locale = 'zh') {
  return mount(AccountModelCatalogVerificationPanel, {
    props: { accountId: 12, verification },
    global: {
      plugins: [
        createI18n({
          legacy: false,
          locale,
          messages: {
            en: { admin: { accounts: { modelCatalogVerification: en } } },
            zh: { admin: { accounts: { modelCatalogVerification: zh } } }
          }
        })
      ]
    }
  })
}

describe('AccountModelCatalogVerificationPanel', () => {
  beforeEach(() => verifyUpstreamModelCatalog.mockReset())
  afterEach(() => vi.useRealTimers())

  it('shows a saved comparison with neutral labels and check time', () => {
    const wrapper = mountPanel(checked)
    expect(wrapper.get('[role="status"]').text()).toContain('目录已核对')
    expect(wrapper.get('time').attributes('datetime')).toBe(checked.checked_at)
    expect(wrapper.text()).toContain('friendly-model')
    expect(wrapper.text()).toContain('listed-model')
    expect(wrapper.text()).toContain('目录已列出')
    expect(wrapper.text()).toContain('目录未列出')
    expect(wrapper.text()).toContain('无法核对')
    expect(wrapper.text()).toContain('实际可用性以推理请求为准')
    expect(verifyUpstreamModelCatalog).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it.each([
    ['not_checked', '尚未核验'],
    ['unavailable', '暂未取得目录'],
    ['unsupported', '该账号不支持目录核验'],
    ['stale', '核验结果已过期']
  ] as const)('presents %s without presenting mapping rows as current', (state, label) => {
    const wrapper = mountPanel({ ...checked, state })
    expect(wrapper.get('[role="status"]').text()).toContain(label)
    expect(wrapper.text()).not.toContain('listed-model')
    wrapper.unmount()
  })

  it('shows loading, prevents a duplicate request, and displays the controlled result', async () => {
    let resolveVerification!: (value: AccountModelCatalogVerification) => void
    verifyUpstreamModelCatalog.mockReturnValueOnce(new Promise<AccountModelCatalogVerification>(resolve => {
      resolveVerification = resolve
    }))
    const wrapper = mountPanel()
    const button = wrapper.get<HTMLButtonElement>('button')
    expect(button.element.type).toBe('button')

    await button.trigger('click')
    expect(button.element.disabled).toBe(true)
    expect(button.text()).toBe('核验中')
    await button.trigger('click')
    expect(verifyUpstreamModelCatalog).toHaveBeenCalledOnce()
    expect(verifyUpstreamModelCatalog.mock.calls[0][0]).toBe(12)

    const verification = {
      ...checked,
      recovered_models: ['recovered-model'],
      base_url: 'https://private.example',
      api_key: 'private-key',
      error: 'private upstream error'
    }
    resolveVerification(verification)
    await flushPromises()
    expect(button.element.disabled).toBe(false)
    expect(wrapper.text()).toContain('本次核验解除的冷却')
    expect(wrapper.text()).toContain('recovered-model')
    expect(wrapper.text()).not.toMatch(/private|https:/)
    wrapper.unmount()
  })

  it('keeps the previous summary and renders localized copy for a request failure', async () => {
    verifyUpstreamModelCatalog.mockRejectedValueOnce(new Error('secret from the upstream'))
    const wrapper = mountPanel(checked, 'en')
    await wrapper.get('button').trigger('click')
    await flushPromises()

    expect(wrapper.get('[role="alert"]').text()).toBe('Verification could not be completed. Try again in a moment.')
    expect(wrapper.text()).toContain('Catalog checked')
    expect(wrapper.text()).not.toContain('secret')
    wrapper.unmount()
  })

  it('removes expired cooldowns while the panel is open', async () => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-12-15T04:00:00Z'))
    const expiresAt = '2026-12-15T04:00:01Z'
    const wrapper = mountPanel({
      ...notChecked,
      model_cooldowns: [
        { upstream_model: 'cooled-model', expires_at: expiresAt },
        { upstream_model: 'expired-model', expires_at: '2026-12-15T03:59:59Z' }
      ]
    })

    expect(wrapper.text()).toContain('cooled-model')
    expect(wrapper.get('time').attributes('datetime')).toBe(expiresAt)
    expect(wrapper.text()).not.toContain('expired-model')
    await vi.advanceTimersByTimeAsync(1000)
    expect(wrapper.text()).toContain('当前没有模型处于冷却中')
    expect(wrapper.text()).not.toContain('cooled-model')
    wrapper.unmount()
  })

  it('aborts an in-flight check when the editor closes', async () => {
    verifyUpstreamModelCatalog.mockReturnValueOnce(new Promise(() => {}))
    const wrapper = mountPanel()
    await wrapper.get('button').trigger('click')
    const signal = verifyUpstreamModelCatalog.mock.calls[0][1] as AbortSignal
    expect(signal.aborted).toBe(false)
    wrapper.unmount()
    expect(signal.aborted).toBe(true)
  })
})
