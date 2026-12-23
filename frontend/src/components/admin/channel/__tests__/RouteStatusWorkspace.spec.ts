import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import { describe, expect, it, vi } from 'vitest'
import zh from '@/i18n/locales/zh/admin/channels'
import RouteStatusWorkspace from '../RouteStatusWorkspace.vue'

const mocks = vi.hoisted(() => ({ list: vi.fn(), listAccountHealth: vi.fn(), status: vi.fn() }))
vi.mock('@/api/admin/channelMonitor', () => ({ channelMonitorAPI: mocks }))
vi.mock('@/api/admin/adaptiveScheduler', () => ({ adaptiveSchedulerAPI: mocks }))

describe('监控项与线路状态联动', () => {
  it('深链接精确选择监控项，切换时同步地址，失效链接不会显示其他监控的数据', async ({ onTestFinished }) => {
    const router = createRouter({ history: createMemoryHistory(), routes: [
      { path: '/admin/channels/routes', name: 'AdminChannelRoutes', component: RouteStatusWorkspace }
    ] })
    const path = '/admin/channels/routes?view=health&monitor='
    await router.push(path + '42')
    const row = { primary_model: 'gpt-5', extra_models: [], check_mode: 'probe' }
    mocks.list.mockResolvedValueOnce({ items: [{ ...row, id: 1, name: 'A' }, { ...row, id: 2, name: 'B', check_mode: 'quota' }], pages: 2 })
      .mockResolvedValueOnce({ items: [{ ...row, id: 42, name: 'C' }], pages: 2 })
    mocks.listAccountHealth.mockResolvedValue({ items: [] })
    mocks.status.mockResolvedValue({ accounts: [], recent_models: [] })
    const wrapper = mount(RouteStatusWorkspace, { props: { monitorMode: 'v2' }, global: { plugins: [router, createI18n({
      legacy: false, locale: 'zh', messages: { zh: { admin: zh, common: { loading: '加载中' } } }
    })] } })
    onTestFinished(() => wrapper.unmount())
    await flushPromises()
    expect(wrapper.text()).toContain('当前使用 V2 被动监控')
    await wrapper.setProps({ monitorMode: 'v1' })
    expect(wrapper.text()).toContain('当前使用 V1 主动探测')
    await wrapper.setProps({ monitorMode: 'off' })
    expect(wrapper.text()).toContain('渠道监控已关闭')
    expect(mocks.listAccountHealth).toHaveBeenCalledWith(42)
    expect(mocks.status).not.toHaveBeenCalled()
    expect(wrapper.get('select').text()).not.toContain('B')
    await wrapper.findAll('select')[1].setValue('gpt-5')
    mocks.list.mockResolvedValueOnce({ items: [{ ...row, id: 1, name: 'A' }, { ...row, id: 42, name: 'C' }], pages: 1 })
    await wrapper.get('button').trigger('click')
    await flushPromises()
    expect(mocks.listAccountHealth).toHaveBeenCalledTimes(2)
    expect(wrapper.findAll('select')[1].element.value).toBe('gpt-5')
    await wrapper.get('select').setValue('1')
    await flushPromises()
    expect(router.currentRoute.value.query.monitor).toBe('1')
    expect(mocks.listAccountHealth).toHaveBeenLastCalledWith(1)
    await router.push(path + '999')
    await flushPromises()
    expect(wrapper.text()).toContain('未找到指定')
    expect(mocks.listAccountHealth).toHaveBeenCalledTimes(3)
    await wrapper.findAll('nav a')[1].trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('暂无近期性能数据')
    expect(mocks.status).toHaveBeenCalledOnce()
  })
})
