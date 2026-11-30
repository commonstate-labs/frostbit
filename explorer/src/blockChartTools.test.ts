import { describe, expect, it, vi } from 'vitest'
import { createBlockTimeFormatter, filterXAxisTicks, localTimeZoneLabel, measureLabels } from './blockChartTools'

describe('block chart ruler', () => {
  it('uses height distance across missing buckets and the first endpoint as the price basis', () => {
    const a = { timestamp: 101, dataIndex: 12, value: 20 }
    const b = { timestamp: 241, dataIndex: 13, value: 25 }
    expect(measureLabels(a, b, 8, true)).toEqual(['Δ +5  (+25.00%)', '140 块'])
    expect(measureLabels(b, a, 8, false)).toEqual(['Δ −5  (−20.00%)', '140 blocks'])
  })

  it('handles a zero price basis and a point outside known height history', () => {
    expect(measureLabels({ timestamp: 1, value: 0 }, { timestamp: 2, value: 0.000001 }, 8, false))
      .toEqual(['Δ +0.000001  (—)', '1 block'])
    expect(measureLabels({ dataIndex: 0, value: 2 }, { dataIndex: 5, value: 2 }, 8, true))
      .toEqual(['Δ 0  (0%)'])
  })
})

describe('block chart time axis formatting and overlap guard', () => {
  const sampleMs = Date.UTC(2026, 10, 23, 8, 30, 5)                           
  const sameYearNow = Date.UTC(2026, 10, 23, 10, 0, 0)
  const nextYearNow = Date.UTC(2027, 0, 5, 0, 0, 0)

  it('formats block height with date/time in the selected user timezone', () => {
    const shanghai = createBlockTimeFormatter('Asia/Shanghai')
    const newYork = createBlockTimeFormatter('America/New_York')
    const utc = createBlockTimeFormatter('UTC')
    expect(shanghai(12345, sampleMs, 'axis', sameYearNow)).toBe('#12345 11-23 16:30')
    expect(shanghai(12345, sampleMs, 'axis', nextYearNow)).toBe('#12345 26-11-23 16:30')
    expect(shanghai(12345, sampleMs, 'detail', sameYearNow)).toBe('#12345 · 2026-11-23 16:30:05')
    expect(newYork(12345, sampleMs, 'axis', sameYearNow)).toBe('#12345 11-23 03:30')
    expect(newYork(12345, sampleMs, 'detail', sameYearNow)).toBe('#12345 · 2026-11-23 03:30:05')
    expect(utc(12345, sampleMs, 'axis', sameYearNow)).toBe('#12345 11-23 08:30')
    expect(localTimeZoneLabel('Asia/Shanghai', sampleMs)).toBe('UTC+8')
    expect(localTimeZoneLabel('America/New_York', sampleMs)).toBe('UTC-5')
    expect(localTimeZoneLabel('UTC', sampleMs)).toBe('UTC')
    for (const zeroOffset of ['GMT', 'GMT+0', 'GMT-0', 'GMT+00:00']) {
      const spy = vi.spyOn(Intl, 'DateTimeFormat').mockImplementationOnce(function () {
        return { formatToParts: () => [{ type: 'timeZoneName', value: zeroOffset }] }
      } as unknown as typeof Intl.DateTimeFormat)
      expect(localTimeZoneLabel('UTC', sampleMs)).toBe('UTC')
      spy.mockRestore()
    }
  })

  it('degrades strictly to block height when timestamp is missing or invalid', () => {
    const fmt = createBlockTimeFormatter('Asia/Shanghai')
    for (const invalid of [undefined, 0, -1000, Number.NaN, 1.5]) {
      expect(fmt(77, invalid, 'axis', sameYearNow)).toBe('#77')
      expect(fmt(77, invalid, 'detail', sameYearNow)).toBe('#77')
    }
  })

  it('filters dense X-axis ticks so long block+date labels never overlap or clip', () => {
    const measure = (text: string) => text.length * 7
    const dense = Array.from({ length: 8 }, (_, i) => ({
      coord: 20 + i * 40, value: 123450 + i, text: `#${123450 + i} 11-23 16:3${i}`,
    }))
    const kept = filterXAxisTicks(dense, 320, measure, 14)
    expect(kept.length).toBeGreaterThan(0)
    expect(kept.length).toBeLessThan(dense.length)
    for (let i = 0; i < kept.length; i++) {
      const half = measure(kept[i].text) / 2
      expect(kept[i].coord - half).toBeGreaterThanOrEqual(2)
      expect(kept[i].coord + half).toBeLessThanOrEqual(318)
      if (i > 0) {
        const prevHalf = measure(kept[i - 1].text) / 2
        expect(kept[i].coord - half).toBeGreaterThanOrEqual(kept[i - 1].coord + prevHalf + 14)
      }
    }
                                                                    
    const narrow = filterXAxisTicks(dense, 80, measure, 14)
    expect(narrow).toHaveLength(1)
    expect(narrow[0].coord).toBe(20)
  })
})
