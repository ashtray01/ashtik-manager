<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { init, use, type EChartsCoreOption } from 'echarts/core'
import { LineChart } from 'echarts/charts'
import { GridComponent, LegendComponent, TooltipComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import { formatBitrate, formatBytes, formatChartTimestamp, formatNumber, formatPercent, formatTime } from '@/lib/format'

use([LineChart, GridComponent, TooltipComponent, LegendComponent, CanvasRenderer])

export interface ChartSeries {
  name: string
  data: Array<[number, number | null]>
  color?: string
  area?: boolean
}

export type ChartUnit = 'percent' | 'bytes' | 'bitrate' | 'number' | 'ms' | 'celsius'

const props = withDefaults(
  defineProps<{
    series: ChartSeries[]
    unit?: ChartUnit
    height?: number
    yMax?: number
    xMin?: number
    xMax?: number
    showLegend?: boolean
    smooth?: boolean
  }>(),
  { unit: 'number', height: 180, yMax: 0, xMin: 0, xMax: 0, showLegend: true, smooth: false },
)

const el = ref<HTMLDivElement | null>(null)
let chart: ReturnType<typeof init> | null = null
let resize: ResizeObserver | null = null
let themeObserver: MutationObserver | null = null

const reducedMotion = window.matchMedia('(prefers-reduced-motion: reduce)').matches

function cssVar(name: string): string {
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim()
}

function formatValue(value: number | null, unit: ChartUnit): string {
  if (value === null || value === undefined || Number.isNaN(value)) return '—'
  switch (unit) {
    case 'percent':
      return formatPercent(value, 1)
    case 'bytes':
      return formatBytes(value)
    case 'bitrate':
      return formatBitrate(value)
    case 'ms':
      return `${formatNumber(value, 1)} ms`
    case 'celsius':
      return `${formatNumber(value, 1)} °C`
    default:
      return formatNumber(value, 1)
  }
}

function escapeHTML(value: string): string {
  return value.replace(/[&<>"']/g, (ch) => {
    switch (ch) {
      case '&':
        return '&amp;'
      case '<':
        return '&lt;'
      case '>':
        return '&gt;'
      case '"':
        return '&quot;'
      default:
        return '&#39;'
    }
  })
}

interface TooltipParam {
  seriesName: string
  color: string
  value: [number, number | null]
}

function buildOption(): EChartsCoreOption {
  const text3 = cssVar('--text-3')
  const border = cssVar('--border')
  const panel = cssVar('--panel')
  const text = cssVar('--text')
  const palette = [cssVar('--accent'), cssVar('--success'), cssVar('--warning'), cssVar('--danger')]

  return {
    animation: !reducedMotion,
    animationDuration: 180,
    color: palette,
    textStyle: { color: text3, fontSize: 10 },
    grid: {
      left: 54,
      right: 14,
      top: props.showLegend && props.series.length > 1 ? 26 : 10,
      bottom: 22,
    },
    legend: {
      show: props.showLegend && props.series.length > 1,
      top: 0,
      right: 0,
      icon: 'roundRect',
      itemWidth: 8,
      itemHeight: 8,
      textStyle: { color: text3, fontSize: 10 },
    },
    tooltip: {
      trigger: 'axis',
      backgroundColor: panel,
      borderColor: border,
      textStyle: { color: text, fontSize: 11 },
      formatter: (raw: unknown) => {
        const params = raw as TooltipParam[]
        if (!params || params.length === 0) return ''
        const x = params[0].value?.[0]
        const head = typeof x === 'number' ? formatChartTimestamp(x) : ''
        const rows = params
          .map((p) => {
            const val = p.value?.[1]
            return `<div style="display:flex;gap:10px;justify-content:space-between;min-width:150px">
              <span><span style="display:inline-block;width:7px;height:7px;border-radius:2px;background:${p.color};margin-right:5px"></span>${escapeHTML(p.seriesName)}</span>
              <strong>${formatValue(val, props.unit)}</strong></div>`
          })
          .join('')
        return `<div style="margin-bottom:3px;color:${text3}">${head}</div>${rows}`
      },
    },
    xAxis: {
      type: 'time',
      min: props.xMin > 0 ? props.xMin : undefined,
      max: props.xMax > 0 ? props.xMax : undefined,
      axisLine: { lineStyle: { color: border } },
      axisTick: { show: false },
      axisLabel: { color: text3, fontSize: 10, hideOverlap: true, formatter: (value: number) => formatTime(Math.floor(value / 1000)) },
      splitLine: { show: false },
    },
    yAxis: {
      type: 'value',
      min: 0,
      max: props.yMax > 0 ? props.yMax : undefined,
      axisLabel: { color: text3, fontSize: 10, formatter: (value: number) => formatValue(value, props.unit) },
      splitLine: { lineStyle: { color: border, type: 'dashed' } },
      axisLine: { show: false },
      axisTick: { show: false },
    },
    series: props.series.map((s, index) => ({
      name: s.name,
      type: 'line',
      showSymbol: false,
      smooth: props.smooth,
      connectNulls: false,
      sampling: 'lttb',
      lineStyle: { width: 1.6, color: s.color ?? palette[index % palette.length] },
      itemStyle: { color: s.color ?? palette[index % palette.length] },
      areaStyle: s.area
        ? { color: s.color ?? palette[index % palette.length], opacity: 0.1 }
        : undefined,
      data: s.data,
      emphasis: { focus: 'series' },
    })),
  }
}

let seriesCount = -1

function render() {
  if (!chart) return
  // Merge updates: a periodic reload must extend the line, not rebuild the
  // chart from scratch and replay the whole animation, which looked like the
  // line was drawn in jerks. A different series count still replaces.
  chart.setOption(buildOption(), { notMerge: props.series.length !== seriesCount, lazyUpdate: true })
  seriesCount = props.series.length
}

onMounted(() => {
  if (!el.value) return
  chart = init(el.value, undefined, { renderer: 'canvas' })
  render()
  resize = new ResizeObserver(() => chart?.resize())
  resize.observe(el.value)
  themeObserver = new MutationObserver(() => render())
  themeObserver.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] })
})

onBeforeUnmount(() => {
  resize?.disconnect()
  themeObserver?.disconnect()
  chart?.dispose()
  chart = null
})

watch(() => [props.series, props.unit, props.yMax, props.xMin, props.xMax, props.smooth], render, { deep: true })
</script>

<template>
  <div ref="el" class="chart" :style="{ height: `${height}px` }" />
</template>

<style scoped>
.spin {
  animation: spin 0.8s linear infinite;
}
</style>
