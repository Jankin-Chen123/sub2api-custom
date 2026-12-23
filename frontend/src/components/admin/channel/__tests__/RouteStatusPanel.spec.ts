import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh/admin/channels'
import RouteStatusPanel from '../RouteStatusPanel.vue'
import fixture from './fixtures/route-status.json'

const status = vi.hoisted(() => vi.fn())
vi.mock('@/api/admin/adaptiveScheduler', () => ({ adaptiveSchedulerAPI: { status } }))
function render() {
  status.mockResolvedValue(fixture)
  return mount(RouteStatusPanel, { global: { plugins: [
    createI18n({ legacy: false, locale: 'zh', messages: { zh: { admin: zh, common: { loading: '加载中' } } } })
  ] } })
}
afterEach(() => { vi.useRealTimers(); status.mockReset() })

describe('线路状态', () => {
  it('按站点聚合，展开受影响的具体范围，可搜索别名及切换视角', async ({ onTestFinished }) => {
    const w = render()
    onTestFinished(() => w.unmount())
    await flushPromises()
    expect(w.findAll('[data-test="route-group"]')).toHaveLength(4)
    expect(w.text()).toContain('部分异常')
    expect(w.text()).toContain('暂无数据')
    expect(w.text()).toContain('已停用')
    await w.findAll('[data-test="route-model"]').find(button => button.text().includes('gpt-5.3') && button.text().includes('部分异常'))!.trigger('click')
    expect(w.text()).toContain('Codex 专用组')
    expect(w.text()).toContain('/v1/responses')
    await w.get('input[type=search]').setValue('GPT-5.3-CODEX')
    expect(w.findAll('[data-test="route-group"]')).toHaveLength(1)
    expect(w.text()).not.toContain('gpt-5.4')
    await w.get('[data-test="view-model"]').trigger('click')
    expect(w.text()).toContain('gpt-5.3')
    expect(w.text()).toContain('星河 · 高速')
    await w.get('[data-test="view-account"]').trigger('click')
    expect(w.text()).toContain('星河 · 标准')
    expect(w.text()).not.toContain('新接入账号')
    expect(status).toHaveBeenCalledOnce()
  })
  it('仅看异常，定时刷新保留搜索和展开状态，离开页面时停止轮询', async () => {
    vi.useFakeTimers()
    const w = render()
    await flushPromises()
    await w.get('input[type=checkbox]').setValue(true)
    expect(w.text()).not.toContain('远山')
    expect(w.text()).not.toContain('新接入账号')
    await w.get('input[type=search]').setValue('stellar')
    await w.findAll('[data-test="route-model"]').find(button => button.text().includes('gpt-5.3') && button.text().includes('部分异常'))!.trigger('click')
    await vi.advanceTimersByTimeAsync(30000)
    expect(status).toHaveBeenCalledTimes(2)
    expect(w.text()).toContain('Codex 专用组')
    expect(w.text()).not.toContain('云帆')
    w.unmount()
    expect(status.mock.calls[1][0].aborted).toBe(true)
    await vi.advanceTimersByTimeAsync(60000)
    expect(status).toHaveBeenCalledTimes(2)
  })
  it('按上游模型展示跨分组的真实表现，缺少 TPS 时不显示零值', async ({ onTestFinished }) => {
    status.mockResolvedValueOnce({ ...fixture, recent_models: [
      { account_id: 1, model: 'gpt-5.3-codex', semantic_ttft_ms: 1234, tps: 45.67, attempts: 8, completed: 7 },
      { account_id: 2, model: 'gpt-5.4', attempts: 0, completed: 0 }
    ] })
    const w = render()
    onTestFinished(() => w.unmount())
    await flushPromises()
    await w.findAll('[data-test="route-model"]').find(b => b.text().includes('gpt-5.3') && b.text().includes('部分异常'))!.trigger('click')
    expect(w.get('[data-test="route-details"]').text()).toContain('45.7')
    await w.setProps({ performanceOnly: true })
    expect(w.text()).toContain('星河 · 标准')
    expect(w.text()).toContain('1,234 ms')
    expect(w.text()).toContain('87.5%')
    expect(w.text()).toContain('—')
    await w.get('input[type=search]').setValue('gpt-5.4')
    expect(w.text()).not.toContain('45.7')
  })
  it('刷新失败时保留上次结果，不透传原始报错', async ({ onTestFinished }) => {
    const w = render()
    onTestFinished(() => w.unmount())
    await flushPromises()
    status.mockRejectedValueOnce(new Error('secret'))
    await w.get('[data-test="refresh"]').trigger('click')
    await flushPromises()
    expect(w.text()).toContain('上次成功')
    expect(w.text()).toContain('星河')
    expect(w.text()).not.toContain('secret')
  })
})
