import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import { beforeEach, describe, expect, it, onTestFinished as cleanup, vi } from 'vitest'
import type { AccountHealthItem } from '@/api/admin/channelMonitor'
import zh from '@/i18n/locales/zh/admin/channels'
import RouteStatusWorkspace from '../RouteStatusWorkspace.vue'

const mocks = vi.hoisted(() => ({ list: vi.fn(), listAccountHealth: vi.fn(), status: vi.fn() }))
vi.mock('@/api/admin/channelMonitor', () => ({ channelMonitorAPI: mocks }))
vi.mock('@/api/admin/adaptiveScheduler', () => ({ adaptiveSchedulerAPI: mocks }))
const path = '/admin/channels/routes'
const scoped = path + '?view=health&monitor='
const traffic = { account_id: 17, model: 'gpt-4o', semantic_ttft_ms: 1234, tps: 45.67, attempts: 8, completed: 7, last_seen: '2026-08-26T10:00:00Z' }
const account = { id: 17, name: 'upstream-a', domain: 'stellar.example', models: [{ name: 'gpt-4o-mini', upstream: 'gpt-4o' }] }
function makeItem(overrides: Partial<AccountHealthItem> = {}): AccountHealthItem {
  return {
    account_id: 17,
    account_name: 'upstream-a',
    group_id: 9,
    provider: 'openai',
    model: 'gpt-4o-mini',
    score: 82.5,
    health_state: 'healthy',
    ewma_success_rate: 0.95,
    ewma_latency_ms: 180,
    sample_count: 8,
    consecutive_successes: 7,
    consecutive_failures: 0,
    last_status: 'operational',
    last_probe_at: '2026-08-26T10:00:00Z',
    updated_at: '2026-08-26T10:00:00Z',
    expires_at: '2026-08-26T10:15:00Z',
    stale: false,
    ...overrides,
  }
}

async function render(url: string, onFinish: (cb: () => void) => void, mode: 'v1' | 'v2' | 'off' = 'v1') {
  const router = createRouter({ history: createMemoryHistory(), routes: [
    { path, name: 'AdminChannelRoutes', component: RouteStatusWorkspace }
  ] })
  await router.push(url)
  const wrapper = mount(RouteStatusWorkspace, { props: { monitorMode: mode }, global: { plugins: [router, createI18n({
    legacy: false, locale: 'zh', messages: { zh: { admin: zh, common: { loading: '加载中' } } }
  })] } })
  onFinish(() => wrapper.unmount())
  await flushPromises()
  return { wrapper, router }
}

describe('账号健康与性能', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    mocks.list.mockResolvedValue({ items: [{ id: 1, name: 'A' }, { id: 42, name: 'C' }], pages: 1 })
    mocks.listAccountHealth.mockResolvedValue({ items: [makeItem()] })
    mocks.status.mockResolvedValue({ accounts: [account], recent_models: [traffic] })
  })

  it.each(['performance', 'health'])('旧链接 %s 进入同一列表，模型映射、多分组不会重复统计流量', async view => {
    mocks.listAccountHealth.mockResolvedValue({ items: [makeItem(), makeItem({ group_id: 10, stale: true })] })
    const { wrapper } = await render(path + '?view=' + view, cleanup)
    expect(wrapper.findAll('nav a')).toHaveLength(2)
    expect(wrapper.text()).toContain('账号健康与性能')
    expect(wrapper.findAll('[data-test="metrics-row"]')).toHaveLength(1)
    expect(wrapper.findAll('[data-test="probe"]')).toHaveLength(2)
    expect(wrapper.text().match(/45.7 TPS/g)).toHaveLength(1)
    for (const value of ['82.5', '已过期', '未知', '1,234 ms', '87.5%', '180 ms', 'gpt-4o-mini']) expect(wrapper.text()).toContain(value)
    expect(mocks.listAccountHealth.mock.calls[0][0]).toBeUndefined()
    await wrapper.get('[data-test="filter-unknown"]').trigger('click')
    expect(wrapper.findAll('[data-test="probe"]')).toHaveLength(1)
    expect(wrapper.text()).toContain('已过期')
    expect(wrapper.text()).not.toContain('82.5')
    await wrapper.get('[data-test="filter-unknown"]').trigger('click')
    expect(wrapper.findAll('[data-test="probe"]')).toHaveLength(2)
  })

  it('保留单侧数据，筛选模型、搜索账号，刷新后维持筛选', async ({ onTestFinished }) => {
    mocks.listAccountHealth.mockResolvedValue({ items: [makeItem({ account_id: 18, account_name: 'other', model: 'probe-only' })] })
    const { wrapper } = await render(path + '?view=health', onTestFinished)
    expect(wrapper.findAll('[data-test="metrics-row"]')).toHaveLength(2)
    expect(wrapper.text()).toContain('暂无探测数据')
    expect(wrapper.text()).toContain('暂无近期真实请求数据')
    await wrapper.get('input').setValue('stellar')
    expect(wrapper.text()).not.toContain('other')
    await wrapper.get('input').setValue('')
    await wrapper.get('[data-test="model"]').setValue('probe-only')
    await wrapper.get('[data-test="refresh"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('other')
    expect(wrapper.text()).not.toContain('45.7 TPS')
    expect(mocks.listAccountHealth).toHaveBeenCalledTimes(2)
  })

  it('深链接按监控项定位，忽略过时请求，失效链接不展示其他账号', async ({ onTestFinished }) => {
    mocks.list.mockResolvedValueOnce({ items: [{ id: 1, name: 'A' }, { id: 2, name: 'B', check_mode: 'quota' }], pages: 2 })
      .mockResolvedValueOnce({ items: [{ id: 42, name: 'C' }], pages: 2 })
    let resolveFirst!: (value: unknown) => void
    mocks.listAccountHealth.mockReturnValueOnce(new Promise(resolve => { resolveFirst = resolve }))
    const { wrapper, router } = await render(scoped + '42', onTestFinished)
    expect(mocks.listAccountHealth.mock.calls[0][0]).toBe(42)
    expect(wrapper.get('[data-test="monitor"]').text()).not.toContain('B')
    await wrapper.get('[data-test="monitor"]').setValue('1')
    await flushPromises()
    expect(router.currentRoute.value.query.monitor).toBe('1')
    expect(mocks.listAccountHealth.mock.calls[1][0]).toBe(1)
    resolveFirst({ items: [makeItem({ account_id: 18, account_name: 'old' })] })
    await flushPromises()
    expect(wrapper.text()).not.toContain('old')
    expect(wrapper.text()).toContain('45.7 TPS')
    await router.push(scoped + '999')
    await flushPromises()
    expect(wrapper.text()).toContain('未找到指定')
    expect(wrapper.text()).not.toContain('45.7 TPS')
    expect(mocks.listAccountHealth).toHaveBeenCalledTimes(2)
  })

  it('关闭监控时不调用受限接口，V2 标明历史探测，探测失败仍可查看真实流量', async ({ onTestFinished }) => {
    const { wrapper } = await render(path + '?view=health', onTestFinished, 'off')
    expect(wrapper.text()).toContain('渠道监控已关闭')
    expect(mocks.listAccountHealth).not.toHaveBeenCalled()
    expect(mocks.list).not.toHaveBeenCalled()
    mocks.listAccountHealth.mockRejectedValueOnce(new Error('private'))
    await wrapper.setProps({ monitorMode: 'v2' })
    await flushPromises()
    expect(wrapper.text()).toContain('当前使用 V2 被动监控')
    expect(wrapper.text()).toContain('加载账号健康数据失败')
    expect(wrapper.text()).not.toContain('private')
    expect(wrapper.text()).toContain('45.7 TPS')
  })
})
