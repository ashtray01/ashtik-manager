let currentLocale = 'en'
let currentTimezone: string | undefined

export function setFormatContext(locale: string, timezone?: string) {
  currentLocale = locale === 'ru' ? 'ru' : 'en'
  currentTimezone = timezone || undefined
}

export function localeTag(): string {
  return currentLocale === 'ru' ? 'ru-RU' : 'en-US'
}

const NA = 'N/A'

export function formatNumber(value?: number | null, digits = 0): string {
  if (value === null || value === undefined || Number.isNaN(value)) return NA
  return new Intl.NumberFormat(localeTag(), {
    maximumFractionDigits: digits,
    minimumFractionDigits: 0,
  }).format(value)
}

export function formatBytes(value?: number | null): string {
  if (value === null || value === undefined || Number.isNaN(value)) return NA
  if (value < 1024) return `${formatNumber(value, 0)} B`
  const units = ['KiB', 'MiB', 'GiB', 'TiB', 'PiB']
  let v = value
  let i = -1
  do {
    v /= 1024
    i++
  } while (v >= 1024 && i < units.length - 1)
  return `${formatNumber(v, v >= 100 ? 0 : 1)} ${units[i]}`
}

export function formatBitrate(bps?: number | null): string {
  if (bps === null || bps === undefined || Number.isNaN(bps)) return NA
  if (bps < 1000) return `${formatNumber(bps, 0)} bps`
  if (bps < 1e6) return `${formatNumber(bps / 1e3, 1)} kbps`
  if (bps < 1e9) return `${formatNumber(bps / 1e6, 2)} Mbps`
  return `${formatNumber(bps / 1e9, 2)} Gbps`
}

export function formatPercent(value?: number | null, digits = 0): string {
  if (value === null || value === undefined || Number.isNaN(value)) return NA
  return `${formatNumber(value, digits)}%`
}

export function formatMs(value?: number | null): string {
  if (value === null || value === undefined || Number.isNaN(value)) return NA
  return `${formatNumber(value, value < 10 ? 1 : 0)} ms`
}

export function formatSpeed(mbps?: number | null): string {
  if (!mbps) return NA
  if (mbps >= 1000) return `${formatNumber(mbps / 1000, 0)} Gbps`
  return `${formatNumber(mbps, 0)} Mbps`
}

export function formatUptime(seconds?: number | null): string {
  if (seconds === null || seconds === undefined || seconds <= 0) return NA
  const units =
    currentLocale === 'ru'
      ? { d: 'д', h: 'ч', m: 'м', s: 'с' }
      : { d: 'd', h: 'h', m: 'm', s: 's' }
  const days = Math.floor(seconds / 86400)
  const hours = Math.floor((seconds % 86400) / 3600)
  const minutes = Math.floor((seconds % 3600) / 60)
  if (days > 0) return `${days}${units.d} ${hours}${units.h} ${minutes}${units.m}`
  if (hours > 0) return `${hours}${units.h} ${minutes}${units.m}`
  if (minutes > 0) return `${minutes}${units.m}`
  return `${Math.floor(seconds)}${units.s}`
}

export function formatDate(unix?: number | null): string {
  if (!unix) return NA
  return new Intl.DateTimeFormat(localeTag(), {
    dateStyle: 'medium',
    timeStyle: 'short',
    timeZone: currentTimezone,
  }).format(new Date(unix * 1000))
}

export function formatDateOnly(unix?: number | null): string {
  if (!unix) return NA
  return new Intl.DateTimeFormat(localeTag(), {
    dateStyle: 'medium',
    timeZone: currentTimezone,
  }).format(new Date(unix * 1000))
}

export function formatTime(unix?: number | null): string {
  if (!unix) return NA
  return new Intl.DateTimeFormat(localeTag(), {
    timeStyle: 'medium',
    timeZone: currentTimezone,
  }).format(new Date(unix * 1000))
}

// formatChartTimestamp takes the value of an ECharts time axis, which is in
// milliseconds since the epoch, while formatDate/formatTime and the API work in
// Unix seconds. Passing milliseconds straight through showed years like 58875.
export function formatChartTimestamp(ms?: number | null): string {
  if (!ms) return NA
  const seconds = ms / 1000
  return `${formatDate(seconds)} ${formatTime(seconds)}`
}

export function formatRelative(unix?: number | null): string {
  if (!unix) return NA
  const delta = Math.round((unix * 1000 - Date.now()) / 1000)
  const abs = Math.abs(delta)
  const rtf = new Intl.RelativeTimeFormat(localeTag(), { numeric: 'auto' })
  if (abs < 60) return rtf.format(Math.round(delta), 'second')
  if (abs < 3600) return rtf.format(Math.round(delta / 60), 'minute')
  if (abs < 86400) return rtf.format(Math.round(delta / 3600), 'hour')
  return rtf.format(Math.round(delta / 86400), 'day')
}

export function formatDuration(seconds?: number | null): string {
  if (seconds === null || seconds === undefined) return NA
  if (seconds < 60) return `${formatNumber(seconds, 0)} s`
  if (seconds < 3600) return `${formatNumber(seconds / 60, 0)} min`
  if (seconds < 86400) return `${formatNumber(seconds / 3600, 1)} h`
  return `${formatNumber(seconds / 86400, 1)} d`
}

export function ratio(used?: number | null, total?: number | null): number | null {
  if (used === null || used === undefined || !total) return null
  return (used / total) * 100
}

export function bandLabel(ts: number, step: number): string {
  void step
  return formatDate(ts)
}

export { NA }
