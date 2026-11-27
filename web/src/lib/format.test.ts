import { describe, expect, it } from 'vitest'
import {
  bandLabel,
  formatBitrate,
  formatBytes,
  formatChartTimestamp,
  formatDuration,
  formatMs,
  formatNumber,
  formatPercent,
  formatSpeed,
  formatUptime,
  NA,
  ratio,
  setFormatContext,
} from '@/lib/format'

describe('format helpers', () => {
  it('shows N/A for missing values instead of a misleading zero', () => {
    expect(formatBytes(null)).toBe(NA)
    expect(formatBytes(undefined)).toBe(NA)
    expect(formatPercent(null)).toBe(NA)
    expect(formatUptime(null)).toBe(NA)
    expect(formatMs(null)).toBe(NA)
  })

  it('formats chart timestamps given in milliseconds', () => {
    const ms = Date.UTC(2026, 10, 27, 9, 30)
    const out = formatChartTimestamp(ms)
    expect(out).toContain('2026')
    expect(out).not.toContain('58875')
  })

  it('formats byte sizes with binary units', () => {
    expect(formatBytes(0)).toBe('0 B')
    expect(formatBytes(512)).toBe('512 B')
    expect(formatBytes(1024)).toBe('1 KiB')
    expect(formatBytes(1024 * 1024)).toBe('1 MiB')
    expect(formatBytes(1536 * 1024)).toBe('1.5 MiB')
  })

  it('formats bitrates from bits per second', () => {
    expect(formatBitrate(0)).toBe('0 bps')
    expect(formatBitrate(500)).toBe('500 bps')
    expect(formatBitrate(1500)).toBe('1.5 kbps')
    expect(formatBitrate(1_000_000)).toBe('1 Mbps')
    expect(formatBitrate(2_500_000_000)).toBe('2.5 Gbps')
  })

  it('formats link speed only when the hardware reports it', () => {
    expect(formatSpeed(0)).toBe(NA)
    expect(formatSpeed(null)).toBe(NA)
    expect(formatSpeed(100)).toBe('100 Mbps')
    expect(formatSpeed(1000)).toBe('1 Gbps')
  })

  it('formats uptime into days, hours and minutes', () => {
    expect(formatUptime(45)).toBe('45s')
    expect(formatUptime(90)).toBe('1m')
    expect(formatUptime(3660)).toBe('1h 1m')
    expect(formatUptime(90000)).toContain('1d')
  })

  it('formats durations, percentages and numbers', () => {
    expect(formatDuration(0)).toBe('0 s')
    expect(formatDuration(59)).toBe('59 s')
    expect(formatDuration(1800)).toBe('30 min')
    expect(formatDuration(7200)).toBe('2 h')
    expect(formatPercent(12.345, 1)).toBe('12.3%')
    expect(formatNumber(1234.5, 1)).toContain('1')
  })

  it('computes utilisation as a percentage and refuses to invent one', () => {
    expect(ratio(50, 100)).toBeCloseTo(50)
    expect(ratio(1, 0)).toBeNull()
    expect(ratio(null, 100)).toBeNull()
  })

  it('formats milliseconds with a unit', () => {
    expect(formatMs(12.34)).toBe('12 ms')
    expect(formatMs(4.56)).toBe('4.6 ms')
  })

  it('labels chart buckets in the configured timezone', () => {
    setFormatContext('en', 'UTC')
    const label = bandLabel(Date.UTC(2026, 0, 1, 12, 0, 0) / 1000, 60)
    expect(label).toContain('12')
  })
})
