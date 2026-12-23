import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import AdaptiveSchedulerSettings from '../AdaptiveSchedulerSettings.vue'
import zh from '@/i18n/locales/zh/admin/adaptiveScheduler'
import type { AdaptiveSchedulerState } from '@/api/admin/adaptiveScheduler'

const mocks = vi.hoisted(() => ({ status: vi.fn(), get: vi.fn(), update: vi.fn(), groups: vi.fn() }))
vi.mock('@/api/admin/adaptiveScheduler', () => ({ adaptiveSchedulerAPI: { status: mocks.status, get: mocks.get, update: mocks.update } }))
vi.mock('@/api/admin/groups', () => ({ getAll: mocks.groups }))
function fixture(): AdaptiveSchedulerState {
  return {
    policy: { mode: 'shadow', profile: 'balanced', rollout_percent: 0, max_cost_premium_percent: 20,
      group_overrides: { '99': { mode: 'off', profile: 'economy', rollout_percent: 0, max_cost_premium_percent: 0 } } },
    telemetry: { attempts: 12, completed: 8, failed: 1, incomplete: 2, canceled: 1, ignored: 0,
      decisions: 10, differences: 4, applied: 0, explorations: 1, tracked_series: 1,
      recent_models: [{ account_id: 1, platform: 'openai', model: 'fixture-model', attempts: 12, completed: 8,
        failed: 1, incomplete: 2, canceled: 1, ignored: 0, first_event_ms: 1000, last_seen: '2026-12-15T01:00:00+08:00' }]
    }
  }
}
function render(attachTo?: Element) {
  return mount(AdaptiveSchedulerSettings, { attachTo, global: { plugins: [createI18n({
    legacy: false, locale: 'zh', messages: { zh: { admin: zh, common: { loading: '加载中' } } }
  })] } })
}
describe('AdaptiveSchedulerSettings', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mocks.status.mockResolvedValue({ accounts: [] })
    mocks.get.mockResolvedValue(fixture())
    mocks.groups.mockResolvedValue([{ id: 7, name: '开发组' }])
    mocks.update.mockImplementation(async policy => ({ ...fixture(), policy }))
  })
  it('系统设置只显示策略，修改生效比例保留草稿，不会自动提交', async ({ onTestFinished }) => {
    const wrapper = render(document.body)
    onTestFinished(() => wrapper.unmount())
    await flushPromises()
    const editor = wrapper.get('[data-test="policy-editor"]')
    expect(editor.isVisible()).toBe(true)
    expect(wrapper.find('[data-test="show-stats"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('线路状态')
    expect(editor.text()).toContain('不改变用户实际使用的账号')
    expect(wrapper.find('[data-test="adaptive-global-rollout_percent"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="group-settings"]').attributes('open')).toBeUndefined()
    expect(wrapper.get('[data-test="route-settings"]').attributes('open')).toBeUndefined()
    await wrapper.get('[data-test="adaptive-global-mode-enforce"]').setValue(true)
    await wrapper.get('[data-test="adaptive-global-rollout_percent"]').setValue('25')
    await wrapper.get('[data-test="adaptive-global-max_cost_premium_percent"]').setValue('10')
    expect(editor.text()).toContain('1.10×')
    expect(editor.text()).toContain('25%')
    expect(wrapper.get<HTMLInputElement>('[data-test="adaptive-global-rollout_percent"]').element.value).toBe('25')
    expect(mocks.update).not.toHaveBeenCalled()
  })
  it('关闭时收起选号偏好，保留分组例外和单独的线路保护', async () => {
    const wrapper = render()
    await flushPromises()
    await wrapper.get('[data-test="adaptive-global-mode-off"]').setValue(true)
    expect(wrapper.find('[data-test="adaptive-global-profile-speed"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="group-settings"] summary').text()).toContain('1')
    expect(wrapper.find('[data-test="route-settings"]').exists()).toBe(true)
    await wrapper.get('[data-test="save"]').trigger('click')
    await flushPromises()
    expect(mocks.update.mock.calls[0][0]).toMatchObject({
      mode: 'off', profile: 'balanced', max_cost_premium_percent: 20,
      group_overrides: { '99': fixture().policy.group_overrides?.['99'] }
    })
    await wrapper.get('[data-test="adaptive-global-mode-shadow"]').setValue(true)
    expect(wrapper.text()).not.toContain('调度策略已保存')
    expect(wrapper.text()).toContain('有未保存的修改')
    await wrapper.get('[data-test="adaptive-global-mode-off"]').setValue(true)
    expect(wrapper.text()).not.toContain('有未保存的修改')
  })
  it('展示探测来源、兼容提示并移除旧的调度记录', async () => {
    const data = fixture()
    data.legacy_health_mode = 'enabled'
    mocks.get.mockResolvedValueOnce(data)
    const wrapper = render()
    await flushPromises()
    expect(wrapper.text()).toContain('旧版健康加权')
    expect(wrapper.text()).toContain('V1 主动探测')
    expect(wrapper.text()).not.toContain('同时参考了近期探测结果')
    expect(wrapper.text()).not.toContain('根据近期探测结果调整了账号排序')
    await wrapper.setProps({ activeProbes: false })
    expect(wrapper.text()).toContain('仅使用真实请求')
    expect(mocks.update).not.toHaveBeenCalled()
    await wrapper.get('[data-test="adaptive-global-mode-enforce"]').setValue(true)
    await wrapper.get('[data-test="adaptive-global-rollout_percent"]').setValue('25')
    await wrapper.get('[data-test="save"]').trigger('click')
    await flushPromises()
    expect(mocks.update).toHaveBeenCalledTimes(1)
    expect(mocks.update.mock.calls[0][0]).toMatchObject({ mode: 'enforce', rollout_percent: 25 })
    expect(wrapper.text()).not.toContain('旧版健康加权')
  })
  it('加载失败禁止保存且不显示服务端原始错误', async () => {
    mocks.get.mockRejectedValueOnce(new Error('SECRET_PROVIDER_MARKER'))
    const wrapper = render()
    await flushPromises()
    expect(wrapper.get('[data-test="save"]').attributes('disabled')).toBeDefined()
    expect(wrapper.get('[role="alert"]').text()).toContain('加载调度配置失败')
    expect(wrapper.text()).not.toContain('SECRET_PROVIDER_MARKER')
    expect(mocks.update).not.toHaveBeenCalled()
  })
  it('编辑策略不再请求线路状态或显示旧统计', async () => {
    const wrapper = render()
    await flushPromises()
    expect(mocks.status).not.toHaveBeenCalled()
    expect(wrapper.text()).not.toContain('按线路')
    expect(wrapper.find('[data-test="decision-history"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="performance-history"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('fixture-model')
  })
  it('说明四档输入规模、迁移条件和范围，显示即时示例，支持恢复默认但不自动保存', async () => {
    const w = render()
    await flushPromises()
    const panel = w.get('[data-test="performance-tuning"]')
    expect(panel.text()).toContain('32,000')
    expect(panel.text()).toContain('256,000')
    expect(panel.text()).toContain('5 次')
    expect(panel.text()).toContain('3 次')
    expect(panel.text()).toContain('7 秒')
    await panel.get('[data-test="min_gain_percent"]').setValue('50')
    expect(panel.text()).toContain('最多等 5 秒')
    await panel.findAll('input')[1].setValue('4')
    await w.get('[data-test="save"]').trigger('click')
    expect(panel.attributes('open')).toBeDefined()
    expect(panel.text()).toContain('不能低于')
    await panel.get('[data-test="reset-tuning"]').trigger('click')
    expect(mocks.update).not.toHaveBeenCalled()
    await w.get('[data-test="save"]').trigger('click')
    expect(mocks.update.mock.calls[0][0].tuning).toEqual({
      slow_seconds: [5, 10, 15, 30], min_gain_percent: 30, hold_minutes: 5, window_minutes: 30, exploration_percent: 5
    })
  })
  it('保存策略保留未知分组覆盖', async () => {
    const wrapper = render()
    await flushPromises()
    await wrapper.get('[data-test="adaptive-global-profile-speed"]').setValue(true)
    expect(wrapper.get<HTMLInputElement>('[data-test="adaptive-global-profile-speed"]').element.checked).toBe(true)
    await wrapper.get('[data-test="save"]').trigger('click')
    await flushPromises()
    expect(mocks.update.mock.calls[0][0]).toMatchObject({ profile: 'speed', group_overrides: { '99': fixture().policy.group_overrides?.['99'] } })
  })
  it('非法比例、空输入和成本超限不会提交', async () => {
    const wrapper = render()
    await flushPromises()
    await wrapper.get('[data-test="adaptive-global-mode-enforce"]').setValue(true)
    for (const value of ['-1', '101', '0.5', '']) {
      await wrapper.get('[data-test="adaptive-global-rollout_percent"]').setValue(value)
      await wrapper.get('[data-test="save"]').trigger('click')
      expect(mocks.update).not.toHaveBeenCalled()
    }
    await wrapper.get('[data-test="adaptive-global-rollout_percent"]').setValue('5')
    await wrapper.get('[data-test="adaptive-global-max_cost_premium_percent"]').setValue('101')
    await wrapper.get('[data-test="save"]').trigger('click')
    expect(mocks.update).not.toHaveBeenCalled()
  })
  it('添加分组策略独立于全局，移除覆盖以空映射明确提交', async () => {
    const wrapper = render()
    await flushPromises()
    await wrapper.get('[data-test="group-select"]').setValue('7')
    await wrapper.get('[data-test="add-group"]').trigger('click')
    await wrapper.get('[data-test="adaptive-group-7-mode-enforce"]').setValue(true)
    await wrapper.get('[data-test="adaptive-group-7-rollout_percent"]').setValue('10')
    await wrapper.get('[data-test="save"]').trigger('click')
    await flushPromises()
    expect(mocks.update.mock.calls[0][0]).toMatchObject({
      mode: 'shadow', rollout_percent: 0,
      group_overrides: { '7': { mode: 'enforce', rollout_percent: 10 } }
    })
    await wrapper.get('[data-test="remove-group-7"]').trigger('click')
    await wrapper.get('[data-test="remove-group-99"]').trigger('click')
    await wrapper.get('[data-test="save"]').trigger('click')
    await flushPromises()
    expect(mocks.update.mock.calls[1][0].group_overrides).toEqual({})
  })
  it('暂不可用配置禁止保存，无效配置允许纠正且展示提示', async () => {
    mocks.get.mockResolvedValueOnce({ ...fixture(), config_error: 'unavailable' })
    const wrapper = render()
    await flushPromises()
    expect(wrapper.get('[data-test="save"]').attributes('disabled')).toBeDefined()
    mocks.get.mockResolvedValueOnce({ ...fixture(), config_error: 'invalid_policy' })
    await wrapper.get('[data-test="retry"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-test="save"]').attributes('disabled')).toBeUndefined()
    expect(wrapper.text()).toContain('已保存的调度配置无效')
  })
  it('分组加载失败保留已有覆盖，保存失败保留草稿', async () => {
    mocks.groups.mockRejectedValueOnce(new Error('groups failed'))
    mocks.update.mockRejectedValueOnce(new Error('secret'))
    const wrapper = render()
    await flushPromises()
    expect(wrapper.text()).toContain('分组列表加载失败')
    await wrapper.get('[data-test="adaptive-global-profile-economy"]').setValue(true)
    await wrapper.get('[data-test="save"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('保存调度配置失败')
    expect(wrapper.get<HTMLInputElement>('[data-test="adaptive-global-profile-economy"]').element.checked).toBe(true)
    expect(wrapper.text()).toContain('分组 #99')
  })
  it('旧配置默认关闭线路保护且不污染分组覆盖', async () => {
    const wrapper = render()
    await flushPromises()
    expect((wrapper.get('[data-test="supplier-circuit-mode"]').element as HTMLSelectElement).value).toBe('off')
    await wrapper.get('[data-test="supplier-circuit-mode"]').setValue('shadow')
    await wrapper.get('[data-test="group-select"]').setValue('7')
    await wrapper.get('[data-test="add-group"]').trigger('click')
    await wrapper.get('[data-test="save"]').trigger('click')
    await flushPromises()
    expect(mocks.update.mock.calls[0][0].supplier_circuit).toEqual({ mode: 'shadow', rollout_percent: 0 })
    expect(mocks.update.mock.calls[0][0].group_overrides['7']).not.toHaveProperty('supplier_circuit')
  })
  it('线路保护保留有效草稿，非法灰度比例不提交', async () => {
    const data = fixture()
    data.policy.supplier_circuit = { mode: 'shadow', rollout_percent: 20 }
    data.telemetry.supplier_circuit = { tracked_routes: 3, open_routes: 1, half_open_routes: 0,
      opened: 2, would_avoid: 4, avoided: 0, half_open_attempts: 1, recovered: 1 }
    mocks.get.mockResolvedValue(data)
    const wrapper = render()
    await flushPromises()
    expect(wrapper.text()).not.toContain('确认恢复次数')
    await wrapper.get('[data-test="supplier-circuit-mode"]').setValue('enforce')
    await wrapper.get('[data-test="supplier-circuit-rollout"]').setValue('25')
    expect((wrapper.get('[data-test="supplier-circuit-rollout"]').element as HTMLInputElement).value).toBe('25')
    for (const value of ['101', '-1', '1.5', '']) {
      await wrapper.get('[data-test="supplier-circuit-rollout"]').setValue(value)
      await wrapper.get('[data-test="save"]').trigger('click')
      expect(mocks.update).not.toHaveBeenCalled()
    }
    await wrapper.get('[data-test="supplier-circuit-rollout"]').setValue('25')
    await wrapper.get('[data-test="save"]').trigger('click')
    await flushPromises()
    expect(mocks.update.mock.calls[0][0].supplier_circuit).toEqual({ mode: 'enforce', rollout_percent: 25 })
  })
})
