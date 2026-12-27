// @vitest-environment happy-dom
import { afterEach, describe, expect, it } from 'vitest'
import { createApp, h, nextTick, ref, type App } from 'vue'
import { createI18n } from 'vue-i18n'
import MinerDistributionMap from './components/MinerDistributionMap.vue'
import type { MinerDistribution } from './minerLifecycle'

let app: App
const root = document.createElement('div')
function mount(initial: MinerDistribution | null) {
  const distribution = ref(initial)
  const i18n = createI18n({ legacy: false, locale: 'zh', messages: { en: {}, zh: {} } })
  app = createApp({ render: () => h(MinerDistributionMap, { distribution: distribution.value, loading: false }) })
  app.use(i18n)
  app.mount(root)
  return { distribution, locale: i18n.global.locale }
}
afterEach(() => app.unmount())

function expectPulse(marker: Element, largestCity: number) {
  expect(marker.getAttribute('r')).toBe('4.5')
  expect(marker.getAttribute('style') || '').not.toContain('--dot-r')
  const { animationDelay, animationDuration } = marker.parentElement!.style
  const [min, max] = largestCity === 1 ? [3600, 4400] : largestCity === 2 ? [2500, 3000] : [1800, 2200]
  expect(animationDuration).toMatch(/ms$/)
  expect(parseFloat(animationDuration)).toBeGreaterThanOrEqual(min)
  expect(parseFloat(animationDuration)).toBeLessThanOrEqual(max)
  expect(animationDelay).toMatch(/^-[\d.]+ms$/)
  expect(parseFloat(animationDelay)).toBeLessThan(0)
  return { animationDelay, animationDuration }
}

function timingByPosition() {
  return Object.fromEntries(Array.from(root.querySelectorAll('circle.city-dot'), marker => {
    const { animationDelay, animationDuration } = marker.parentElement!.style
    return [`${marker.getAttribute('cx')},${marker.getAttribute('cy')}`, [animationDelay, animationDuration]]
  }))
}

describe('miner distribution world map', () => {
  it('keeps regional counts on the map without a country sidebar when cities are unavailable', async () => {
    const { locale } = mount({ observed_height: '100', total: 15, unknown: 1, countries: { US: 8, GB: 3, HK: 2, FI: 1 } })
    const paths = root.querySelectorAll('path[data-region]')
    expect(paths.length).toBeGreaterThan(220)
    expect(new Set(Array.from(paths, p => p.getAttribute('data-region'))).size).toBe(paths.length)
    const path = (code: string) => root.querySelector(`path[data-region="${code}"]`)!
    expect(new Set(Array.from(paths, p => p.getAttribute('fill')))).toEqual(new Set(['#cdd6e3']))
    expect(root.querySelector('.geo-scale, .geo-ramp, .city-markers')).toBeNull()
    expect(root.querySelector('.geo-mode, .geo-list, .city-list, .geo-content button')).toBeNull()
    expect(root.textContent).toContain('暂无可定位的城市')
    expect(root.querySelector('.geo-heading')?.textContent).toContain('4 个国家和地区')
    const smallRegion = root.querySelector('.region-dot[data-region="HK"]')!
    expect(smallRegion.getAttribute('fill')).toBe('transparent')
    expect(root.querySelector('circle[data-region="SG"]')).toBeNull()
    expect(root.querySelector('footer')?.textContent).toContain('未定位 1')
    expect(root.querySelector('a')?.getAttribute('href')).toBe('https://db-ip.com/')
    smallRegion.dispatchEvent(new Event('pointerover', { bubbles: true }))
    await nextTick()
    expect(path('HK').getAttribute('fill')).toBe('#cdd6e3')
    expect(root.querySelector('[role="tooltip"]')?.textContent).toMatch(/香港.* · 2 名矿工/)
    locale.value = 'en'
    path('US').dispatchEvent(new Event('pointerover', { bubbles: true }))
    await nextTick()
    expect(root.querySelector('[role="tooltip"]')?.textContent).toContain('United States · 8 miners')
    expect(root.textContent).toContain('No city locations available')
  })

  it('projects cities onto the existing outlines and distinguishes nearby places in the city list', async () => {
    const { distribution, locale } = mount({
      observed_height: '101', total: 8, unknown: 0, countries: { US: 2, GB: 3, HK: 2, SE: 1 },
      cities: [
        { country_code: 'GB', city: 'London', lat: 51.5, lon: -0.1, count: 3 },
        { country_code: 'US', city: 'Los Angeles', lat: 34.1, lon: -118.2, count: 2 },
        { country_code: 'HK', city: 'San Po Kong', lat: 22.3, lon: 114.2, count: 1 },
        { country_code: 'HK', city: 'Kowloon Bay', lat: 22.3, lon: 114.2, count: 1 },
      ],
    })
    const dot = (index: number) => root.querySelector(`circle.city-dot[data-city="${index}"]`)!
    expect(root.querySelector('.geo-mode, .geo-list:not(.city-list), .geo-ranking i, .geo-ranking b, .geo-ranking small')).toBeNull()
    const list = root.querySelectorAll<HTMLButtonElement>('.city-list button')
    expect(list).toHaveLength(4)
    expect(Array.from(list, button => {
      expect(button.children).toHaveLength(2)
      return [button.querySelector(':scope > span')?.textContent, button.querySelector(':scope > strong')?.textContent]
    })).toEqual([['London', '3'], ['Los Angeles', '2'], ['Kowloon Bay', '1'], ['San Po Kong', '1']])
    expect(root.querySelectorAll('circle.city-dot')).toHaveLength(3)
    expect(root.querySelectorAll('g.city-markers')).toHaveLength(1)
    const group = root.querySelector('g.city-markers')!
    expect(group.querySelectorAll('g.city-phase > circle.city-dot')).toHaveLength(3)
    expectPulse(dot(0), 3)
    expectPulse(dot(1), 2)
    expectPulse(dot(2), 1)                                                           
    for (const [i, [x, y]] of [[499.12, 102.48], [181.83, 158.04], [813.63, 195.71]].entries()) {
      expect(Number(dot(i).getAttribute('cx'))).toBeCloseTo(x!, 1)
      expect(Number(dot(i).getAttribute('cy'))).toBeCloseTo(y!, 1)
      expect(dot(i).getAttribute('vector-effect')).toBe('non-scaling-stroke')
    }
    const tip = () => root.querySelector('[role="tooltip"]')?.textContent
    dot(0).dispatchEvent(new Event('pointerover', { bubbles: true }))
    await nextTick()
    expect(tip()).toMatch(/London.*英国.*3 名矿工/)
    dot(1).dispatchEvent(new Event('pointerover', { bubbles: true }))
    await nextTick()
    expect(tip()).toMatch(/Los Angeles.*美国.*2 名矿工/)
    dot(2).dispatchEvent(new Event('click', { bubbles: true }))
    await nextTick()
    expect(tip()).toMatch(/San Po Kong.*Kowloon Bay.*2 名矿工/)
    locale.value = 'en'
    await nextTick()
    list[2]!.click()
    await nextTick()
    expect(root.querySelector('.city-list .current')).toBe(list[2])
    expect(tip()).toMatch(/Kowloon Bay.*1 miner$/)
    expect(root.querySelector('.city-ring')?.parentElement).toBe(group.parentElement)
    expect(root.querySelector('g.city-markers')).toBe(group)
    list[2]!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await nextTick()
    expect(tip()).toBeUndefined()
    expect(root.querySelector('.city-list .current, .city-ring')).toBeNull()
    const original = timingByPosition()
    expect(new Set(Object.values(original).map(([delay]) => delay)).size).toBeGreaterThan(1)
    distribution.value = { ...distribution.value!, cities: [...distribution.value!.cities!].reverse() }
    await nextTick()
    expect(timingByPosition()).toEqual(original)
    dot(2).dispatchEvent(new Event('pointerover', { bubbles: true }))
    await nextTick()
    expect(tip()).toMatch(/London.*United Kingdom.*3 miners/)
    distribution.value = { observed_height: '110', total: 1, unknown: 0, countries: { GB: 1 } }
    await nextTick()
    expect(tip()).toBeUndefined()
    expect(root.querySelector('.city-markers, .city-dot, .city-ring')).toBeNull()
    expect(root.querySelector('.geo-mode, .geo-list, .city-list')).toBeNull()
    expect(root.textContent).toContain('No city locations available')
  })

  it('speeds up a fixed-size point by the largest city count and caps the rate at three miners', async () => {
    const first = { country_code: 'HK', city: 'San Po Kong', lat: 22.3, lon: 114.2, count: 1 }
    const second = { ...first, city: 'Kowloon Bay', count: 2 }
    const snapshot = (...cities: typeof first[]) => {
      const total = cities.reduce((sum, city) => sum + city.count, 0)
      return { observed_height: '102', total, unknown: 0, countries: { HK: total }, cities }
    }
    const { distribution } = mount(snapshot(first))
    const dot = () => root.querySelector('circle.city-dot')!
    const position = () => [dot().getAttribute('cx'), dot().getAttribute('cy')]
    const original = position()
    const timings = [expectPulse(dot(), 1)]
    for (const count of [2, 3, 3200]) {
      distribution.value = snapshot({ ...first, count })
      await nextTick()
      timings.push(expectPulse(dot(), count))
      expect(position()).toEqual(original)
    }
    expect(timings[3]).toEqual(timings[2])
    for (const cities of [[first, second], [second, first]]) {
      distribution.value = snapshot(...cities)
      await nextTick()
      expect(root.querySelectorAll('circle.city-dot')).toHaveLength(1)
      const sharedTiming = expectPulse(dot(), 2)
      expect(sharedTiming).toEqual(timings[1])
      expect(position()).toEqual(original)
      dot().dispatchEvent(new Event('pointerover', { bubbles: true }))
      await nextTick()
      expect(root.querySelector('[role="tooltip"]')?.textContent).toContain('3 名矿工')
      expect(Array.from(root.querySelectorAll('.city-list strong'), el => el.textContent)).toEqual(['2', '1'])
    }
  })

  it('preserves each speed range and staggered starts when sharing at most 32 groups across 96 cities', async () => {
    const cities = Array.from({ length: 96 }, (_, i) => ({
      country_code: 'US', city: `Place ${i}`, lat: 30 + 2 * Math.floor(i / 16), lon: -120 + 3 * (i % 16), count: 1 + i % 3,
    }))
    const snapshot = (points: typeof cities) => {
      const total = points.reduce((sum, city) => sum + city.count, 0)
      return { observed_height: '105', total, unknown: 0, countries: { US: total }, cities: points }
    }
    const { distribution } = mount(snapshot(cities))
    const dots = root.querySelectorAll('g.city-phase > circle.city-dot')
    expect(dots).toHaveLength(cities.length)
    expect(root.querySelectorAll('g.city-phase').length).toBeLessThanOrEqual(32)
    const delays = [new Set<string>(), new Set<string>(), new Set<string>()]
    for (const dot of Array.from(dots)) {
      const count = cities[Number(dot.getAttribute('data-city'))]!.count
      const timing = expectPulse(dot, count)
      delays[count - 1]!.add(timing.animationDelay)
    }
    for (const starts of delays) expect(starts.size).toBeGreaterThan(1)
    const original = timingByPosition()
    distribution.value = snapshot(cities.map(city => city.count === 3 ? { ...city, count: 4 } : city).reverse())
    await nextTick()
    expect(timingByPosition()).toEqual(original)
    expect(root.querySelectorAll('g.city-phase').length).toBeLessThanOrEqual(32)
  })

  it('sorts and locates all 3200 city rows while keeping their markers within 32 pulse groups', async () => {
    const cities = Array.from({ length: 3200 }, (_, i) => ({
      country_code: 'US', city: `Grid ${String(3199 - i).padStart(4, '0')}`, lat: 15 + Math.floor(i / 80), lon: -145 + i % 80, count: 1,
    }))
    const { distribution } = mount({ observed_height: '102', total: 3200, unknown: 0, countries: { US: 3200 }, cities })
    const phases = Array.from(root.querySelectorAll<SVGGElement>('g.city-markers > g.city-phase'))
    expect(phases.length).toBeGreaterThan(1)
    expect(phases.length).toBeLessThanOrEqual(32)
    expect(new Set(phases.map(p => p.style.animationDuration)).size).toBeGreaterThan(1)
    for (const { style } of phases) {
      expect(style.animationDelay).toMatch(/^-[\d.]+ms$/)
      expect(parseFloat(style.animationDelay)).toBeLessThan(0)
      expect(style.animationDuration).toMatch(/ms$/)
      expect(parseFloat(style.animationDuration)).toBeGreaterThanOrEqual(3600)
      expect(parseFloat(style.animationDuration)).toBeLessThanOrEqual(4400)
    }
    const dots = root.querySelectorAll('g.city-phase > circle.city-dot')
    expect(dots).toHaveLength(cities.length)
    expect(new Set(Array.from(dots, marker => marker.getAttribute('data-city'))).size).toBe(cities.length)
    expect(Array.from(dots).every(marker => marker.getAttribute('r') === '4.5')).toBe(true)
    const rows = root.querySelectorAll<HTMLButtonElement>('.city-list button')
    expect(rows).toHaveLength(cities.length)
    expect(Array.from(rows).findIndex((row, i) => row.firstElementChild?.textContent !== cities[cities.length - i - 1]!.city)).toBe(-1)
    rows[3199]!.dispatchEvent(new Event('focus'))
    await nextTick()
    expect(root.querySelector('[role="tooltip"]')?.textContent).toContain('Grid 3199')
    const target = root.querySelector('circle[data-city="0"]')!
    const ring = root.querySelector('.city-ring')!
    for (const coord of ['cx', 'cy']) expect(ring.getAttribute(coord)).toBe(target.getAttribute(coord))
    distribution.value = { observed_height: '103', total: 3, unknown: 0, countries: { US: 3 },
      cities: [{ ...cities[0]!, count: 2 }, cities[1]!] }
    await nextTick()
    expect(root.querySelector('.city-list .current, .city-ring, [role="tooltip"]')).toBeNull()
    expect(Array.from(root.querySelectorAll('.city-list button > span'), el => el.textContent)).toEqual(['Grid 3199', 'Grid 3198'])
  })

  it('distinguishes unavailable data from a genuine empty distribution', async () => {
    const { distribution } = mount(null)
    expect(root.querySelector('.geo-canvas')).toBeNull()
    expect(root.textContent).toContain('暂不可用')
    distribution.value = { observed_height: '101', total: 0, unknown: 0, countries: {} }
    await nextTick()
    expect(root.querySelector('.geo-canvas')).toBeTruthy()
    expect(root.textContent).toContain('暂无矿工')
    expect(root.querySelector('.geo-list')).toBeNull()
  })
})
