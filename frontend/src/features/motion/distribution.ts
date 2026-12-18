import { computed, shallowRef, watch } from 'vue'
import type { ActiveElement, ChartEvent } from 'chart.js'
import type { ChartComponentRef } from 'vue-chartjs'
import { useChartMotion } from './index'

export function useDistributionMotion(values: () => number[] | undefined, enabled: () => boolean) {
  const chartRef = shallowRef<ChartComponentRef<'doughnut'> | null>(null)
  const activeSlice = shallowRef(-1)
  const fromRow = shallowRef(false)
  const animation = useChartMotion()
  const share = computed(() => {
    const data = values()
    const index = activeSlice.value
    // The canvas tooltip already includes the share when hovering over a slice.
    if (!fromRow.value || !data || index < 0 || index >= data.length) return ''
    const total = data.reduce((sum, value) => sum + value, 0)
    return total > 0 ? (100 * data[index] / total).toFixed(1) + '%' : ''
  })

  function focusRow(index: number) {
    if (!enabled()) return
    fromRow.value = index >= 0
    if (activeSlice.value === index) return
    activeSlice.value = index
    const chart = chartRef.value?.chart
    if (!chart) return
    chart.setActiveElements(index < 0 ? [] : [{ datasetIndex: 0, index }])
    chart.render()
  }

  watch(values, () => focusRow(-1))
  const interaction = computed(() => enabled() ? {
    animation: animation.value,
    transitions: { active: { animation: { duration: animation.value.duration ? 200 : 0 } } },
    layout: { padding: 5 },
    cutout: '59%',
    onHover: (_event: ChartEvent, elements: ActiveElement[]) => {
      fromRow.value = false
      activeSlice.value = elements[0]?.index ?? -1
    }
  } : {})
  return { chartRef, activeSlice, share, focusRow, interaction }
}
