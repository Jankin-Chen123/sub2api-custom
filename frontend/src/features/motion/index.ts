import { computed, onMounted, shallowRef, type ObjectDirective, type Ref } from 'vue'
import { usePreferredReducedMotion, useTimeoutFn, useTransition } from '@vueuse/core'

// Keep presentation values separate from data used for billing and submission.
export function useMotionNumber(source: Ref<number>, countOnMount = false) {
  const preference = usePreferredReducedMotion()
  const ready = shallowRef(!countOnMount)
  onMounted(() => { ready.value = true })
  const target = computed(() => ready.value || preference.value === 'reduce' ? source.value : 0)
  return useTransition(target, {
    duration: countOnMount ? 640 : 360,
    transition: [0.2, 0.72, 0.22, 1],
    disabled: computed(() => preference.value === 'reduce')
  })
}

export function useChartMotion() {
  const preference = usePreferredReducedMotion()
  return computed(() => ({
    duration: preference.value === 'reduce' ? 0 : 480,
    easing: 'easeOutCubic' as const
  }))
}

export function useMotionFeedback<T extends string | number>(duration = 1500) {
  const active = shallowRef<T | null>(null)
  const { start } = useTimeoutFn(() => { active.value = null }, duration, { immediate: false })
  function flash(key: T) {
    active.value = key
    start()
  }
  return { active, flash }
}

// A fast click may finish between two frames, before CSS :active becomes visible.
export function playButtonFeedback(event: MouseEvent) {
  if (!(event.target instanceof Element)) return
  const button = event.target.closest<HTMLButtonElement>('button:enabled')
  if (!button?.animate || !button.matches('.journal-user :is(.btn, .quick-pill, .motion-choice, .btn-icon, .select-trigger, .date-picker-trigger, .journal-header button)')) return
  if (window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) return
  button.getAnimations().find(a => a.id === 'motion-click')?.cancel()
  button.animate([{ scale: '.945' }, { scale: '1.025', offset: .56 }, { scale: '1' }], {
    id: 'motion-click', duration: 300, easing: 'cubic-bezier(.2,.72,.22,1)'
  })
}

// Keep the spotlight on the surface, without clipping tooltips or moving the hit area.
function followPointer(event: PointerEvent) {
  const card = event.currentTarget as HTMLElement
  if (event.pointerType === 'touch' || !card.matches('.journal-user *')) return
  const rect = card.getBoundingClientRect()
  card.style.setProperty('--spot-x', Math.round(event.clientX - rect.left) + 'px')
  card.style.setProperty('--spot-y', Math.round(event.clientY - rect.top) + 'px')
}

export const vMotionSpot: ObjectDirective<HTMLElement> = {
  mounted(card) {
    card.classList.add('motion-spot')
    card.addEventListener('pointermove', followPointer, { passive: true })
  },
  beforeUnmount(card) {
    card.removeEventListener('pointermove', followPointer)
  }
}

// A v-if dialog stays in the top layer until Vue finishes its leave transition.
export const vMotionDialog: ObjectDirective<HTMLDialogElement> = {
  mounted(dialog) {
    dialog.showModal?.()
  }
}

// Capture the trigger before an async action can change the layout.
export function dialogOrigin(event: MouseEvent) {
  const trigger = event.currentTarget
  if (!(trigger instanceof HTMLElement)) return undefined
  const rect = trigger.getBoundingClientRect()
  const x = rect.left + rect.width / 2 - document.documentElement.clientWidth / 2
  const y = rect.top + rect.height / 2 - window.innerHeight / 2
  return `translate(${x}px, ${y}px) scale(.84)`
}

// AppLayout remounts on navigation. Keep only the old href, scoped to this router.
const previousLink = new WeakMap<object, string>()
const currentItem = new WeakMap<HTMLElement, HTMLElement>()
const activeSelector = '.sidebar-directory .sidebar-link-active, .tab-active'

function moveHighlight(group: HTMLElement, previous?: HTMLElement) {
  const active = group.querySelector<HTMLElement>(activeSelector)
  if (!active) {
    currentItem.delete(group)
    return
  }
  currentItem.set(group, active)
  if (!previous || previous === active || !group.contains(previous)) return
  if (window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) return

  const from = previous.getBoundingClientRect()
  const to = active.getBoundingClientRect()
  if (!from.width || !to.width || !to.height) return
  const dy = from.top - to.top
  // For distant links, use a short approach instead of sweeping across the page.
  active.style.setProperty('--motion-x', (from.left - to.left) + 'px')
  active.style.setProperty('--motion-y', Math.max(-96, Math.min(96, dy)) + 'px')
  active.style.setProperty('--motion-width', String(from.width / to.width))
  active.classList.add('motion-sliding')
}

export const vMotionTrack: ObjectDirective<HTMLElement> = {
  mounted(group, { arg, value }) {
    const href = arg === 'sidebar' && previousLink.get(value)
    const previous = href ? Array.from(group.querySelectorAll('a')).find(link => link.href === href) : undefined
    if (arg === 'sidebar') previousLink.delete(value)
    moveHighlight(group, previous)
  },
  updated(group, { arg, value, oldValue }) {
    // Custom pages can change the route parameter without replacing AppLayout.
    if (arg === 'sidebar' || value !== oldValue) moveHighlight(group, currentItem.get(group))
  },
  beforeUnmount(group, { arg, value }) {
    const current = currentItem.get(group)
    if (arg === 'sidebar' && current instanceof HTMLAnchorElement) previousLink.set(value, current.href)
  }
}
