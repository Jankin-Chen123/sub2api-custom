import { describe, expect, it, vi, afterEach } from 'vitest'
import { mount } from '@vue/test-utils'
import { defineComponent, ref } from 'vue'
import { useDistributionMotion } from '../distribution'
import { playButtonFeedback, useMotionFeedback, useMotionNumber, vMotionTrack } from '..'

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('journal motion', () => {
  it('replays a rapid click on user controls and respects reduced motion', async () => {
    const wrapper = mount(defineComponent({
      setup: () => ({ playButtonFeedback }),
      template: '<div class="journal-user" @click.capture="playButtonFeedback"><button class="btn"><span>Go</span></button></div>'
    }))
    const button = wrapper.get('button').element
    const animate = vi.fn()
    Object.assign(button, { animate, getAnimations: () => [] })
    vi.stubGlobal('matchMedia', () => ({ matches: false }))
    await wrapper.get('span').trigger('click')
    expect(animate).toHaveBeenCalledOnce()
    vi.stubGlobal('matchMedia', () => ({ matches: true }))
    await wrapper.get('span').trigger('click')
    expect(animate).toHaveBeenCalledOnce()
    wrapper.unmount()
  })

  it('shows the final count immediately when motion is reduced', async () => {
    vi.stubGlobal('matchMedia', () => ({ matches: true, addEventListener: vi.fn(), removeEventListener: vi.fn() }))
    const source = ref(576)
    const wrapper = mount(defineComponent({
      setup: () => ({ value: useMotionNumber(source, true) }),
      template: '<span>{{ value }}</span>'
    }))
    expect(wrapper.text()).toBe('576')
    source.value = 128
    await wrapper.vm.$nextTick()
    expect(wrapper.text()).toBe('128')
    wrapper.unmount()
  })

  it('links rows to shares and clears the selection after data changes', async () => {
    const values = ref([30, 90])
    const wrapper = mount(defineComponent({
      setup: () => useDistributionMotion(() => values.value, () => true),
      template: '<span @mouseenter="focusRow(1)">{{ share }}</span>'
    }))
    await wrapper.trigger('mouseenter')
    expect(wrapper.text()).toBe('75.0%')
    values.value = [0, 0]
    await wrapper.vm.$nextTick()
    expect(wrapper.text()).toBe('')
    await wrapper.trigger('mouseenter')
    expect(wrapper.text()).toBe('')
    wrapper.unmount()
  })

  it('restarts feedback when another action succeeds and clears on timeout', () => {
    vi.useFakeTimers()
    const wrapper = mount(defineComponent({
      setup: () => useMotionFeedback<number>(800),
      template: '<span>{{ active }}</span>'
    }))
    wrapper.vm.flash(1)
    vi.advanceTimersByTime(700)
    wrapper.vm.flash(2)
    vi.advanceTimersByTime(100)
    expect(wrapper.vm.active).toBe(2)
    vi.advanceTimersByTime(700)
    expect(wrapper.vm.active).toBeNull()
    wrapper.unmount()
  })

  it('moves only the active highlight and skips motion when requested', async () => {
    vi.stubGlobal('matchMedia', () => ({ matches: false }))
    const wrapper = mount(defineComponent({
      directives: { motionTrack: vMotionTrack },
      setup: () => ({ current: ref(1) }),
      template: `<div v-motion-track="current">
        <button v-for="i in 2" :key="i" :class="{ 'tab-active': current === i }"
          @click="current = i">{{ i }}</button>
      </div>`
    }))
    const [one, two] = wrapper.findAll('button')
    for (const [index, button] of [one, two].entries()) {
      vi.spyOn(button.element, 'getBoundingClientRect').mockReturnValue(new DOMRect(index * 90, 0, 80, 30))
    }
    await two.trigger('click')
    expect(two.element.style.getPropertyValue('--motion-x')).toBe('-90px')
    expect(two.element.style.transform).toBe('')
    vi.stubGlobal('matchMedia', () => ({ matches: true }))
    await one.trigger('click')
    expect(one.element.style.getPropertyValue('--motion-x')).toBe('')
    wrapper.unmount()
  })
})
