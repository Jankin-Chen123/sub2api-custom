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
      recent_decisions: [{ at: '2026-12-15T01:00:00+08:00', request_id: 'fixture-request-id', group_id: 7, platform: 'openai', model: 'fixture-model',
        protocol: 'responses', mode: 'shadow', profile: 'balanced', candidate_count: 2,
        baseline_account_id: 1, proposed_account_id: 2, selected_account_id: 1, applied: false,
        exploration: false, reason: 'ranked' }],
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
  it('默认只显示策略，切换到线路状态再返回保留草稿，不会提交', async ({ onTestFinished }) => {
    const wrapper = render(document.body)
    onTestFinished(() => wrapper.unmount())
    await flushPromises()
    const editor = wrapper.get('[data-test="policy-editor"]')
    const stats = wrapper.get('[data-test="scheduler-stats"]')
    expect(editor.isVisible()).toBe(true)
    expect(stats.isVisible()).toBe(false)
    expect(editor.text()).toContain('不改变用户实际使用的账号')
    expect(wrapper.find('[data-test="adaptive-global-rollout_percent"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="group-settings"]').attributes('open')).toBeUndefined()
    expect(wrapper.get('[data-test="route-settings"]').attributes('open')).toBeUndefined()
    await wrapper.get('[data-test="adaptive-global-mode-enforce"]').setValue(true)
    await wrapper.get('[data-test="adaptive-global-rollout_percent"]').setValue('25')
    await wrapper.get('[data-test="adaptive-global-max_cost_premium_percent"]').setValue('10')
    expect(editor.text()).toContain('1.10×')
    expect(editor.text()).toContain('25%')
    await wrapper.get('[data-test="show-stats"]').trigger('click')
    expect(stats.isVisible()).toBe(true)
    expect(editor.isVisible()).toBe(false)
    await wrapper.get('[data-test="show-policy"]').trigger('click')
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
    data.telemetry.recent_decisions[0].probe_health_used = true
    data.telemetry.recent_decisions[0].reason = 'probe_health'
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
  it('线路状态按需加载，不显示旧统计或请求编号', async () => {
    const wrapper = render()
    await flushPromises()
    expect(mocks.status).not.toHaveBeenCalled()
    await wrapper.get('[data-test="show-stats"]').trigger('click')
    await flushPromises()
    expect(mocks.status).toHaveBeenCalledOnce()
    expect(wrapper.text()).toContain('按线路')
    expect(wrapper.text()).not.toContain('首次输出')
    expect(wrapper.text()).not.toContain('fixture-request-id')
    expect(mocks.update).not.toHaveBeenCalled()
    wrapper.unmount()
  })
  it('刷新观测数据保留未保存编辑与未知分组覆盖', async () => {
    const wrapper = render()
    await flushPromises()
    await wrapper.get('[data-test="adaptive-global-profile-speed"]').setValue(true)
    await wrapper.get('[data-test="show-stats"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-test="refresh"]').trigger('click')
    await wrapper.get('[data-test="show-policy"]').trigger('click')
    await flushPromises()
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
  it('线路保护的草稿在刷新时保留，非法灰度比例不提交', async () => {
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
    await wrapper.get('[data-test="show-stats"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-test="refresh"]').trigger('click')
    await wrapper.get('[data-test="show-policy"]').trigger('click')
    await flushPromises()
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
