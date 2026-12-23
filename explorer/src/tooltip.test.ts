// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { installTooltip } from './tooltip'

let cleanup: (() => void) | undefined

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  document.body.innerHTML = ''
})
afterEach(() => {
  cleanup?.()
  cleanup = undefined
  window.getSelection()?.removeAllRanges()
  vi.restoreAllMocks()
  vi.useRealTimers()
  document.body.innerHTML = ''
})

const flush = () => vi.advanceTimersByTimeAsync(0)
function setup(markup = '<span title="full asset ID">asset</span>') {
  document.body.innerHTML = markup
  cleanup = installTooltip()
  return {
    trigger: document.body.firstElementChild as HTMLElement,
    tip: document.getElementById('app-tooltip')!,
  }
}
function mouse(target: Element, type: 'mouseover' | 'mouseout', relatedTarget: Element | null = null) {
  target.dispatchEvent(new MouseEvent(type, { bubbles: true, relatedTarget, clientX: 30, clientY: 40 }))
}
function pointer(target: Element, type: 'pointerdown' | 'pointerup', button = 0) {
  const event = new PointerEvent(type, { bubbles: true, cancelable: true, button })
  target.dispatchEvent(event)
  return event
}
function select(tip: Element) {
  const selection = window.getSelection()!
  const range = document.createRange()
  range.selectNodeContents(tip)
  selection.removeAllRanges()
  selection.addRange(range)
  document.dispatchEvent(new Event('selectionchange'))
  return selection
}
const visible = (tip: Element) => tip.classList.contains('visible')

describe('selectable global tooltips', () => {
  it('migrates titles without native popups and follows the final dynamic title, empty and removed values', async () => {
    const { trigger, tip } = setup()
    expect(trigger.getAttribute('title')).toBe('')
    expect(trigger.getAttribute('data-tip')).toBe('full asset ID')
    mouse(trigger, 'mouseover')
    trigger.setAttribute('title', 'intermediate')
    trigger.setAttribute('title', 'final value')
    await flush()
    await flush()                                                   
    expect(trigger.getAttribute('title')).toBe('')
    expect(trigger.getAttribute('data-tip')).toBe('final value')
    expect(tip.textContent).toBe('final value')

    trigger.setAttribute('title', '')
    await flush()
    expect(trigger.hasAttribute('data-tip')).toBe(false)
    expect(visible(tip)).toBe(false)
    trigger.setAttribute('title', 'restored')
    await flush()
    mouse(trigger, 'mouseover')
    expect(tip.textContent).toBe('restored')
    trigger.removeAttribute('title')                        
    await flush()
    expect(trigger.hasAttribute('data-tip')).toBe(false)
    expect(visible(tip)).toBe(false)
  })

  it('keeps the tooltip open while crossing the gap and entering its text', async () => {
    const { trigger, tip } = setup()
    mouse(trigger, 'mouseover')
    mouse(trigger, 'mouseout', document.body)
    await vi.advanceTimersByTimeAsync(200)
    expect(visible(tip)).toBe(true)
    mouse(tip, 'mouseover', document.body)
    await vi.advanceTimersByTimeAsync(500)
    expect(visible(tip)).toBe(true)
    mouse(tip, 'mouseout', document.body)
    await vi.advanceTimersByTimeAsync(249)
    expect(visible(tip)).toBe(true)
    await vi.advanceTimersByTimeAsync(1)
    expect(visible(tip)).toBe(false)
  })

  it('protects a drag beyond the tooltip and an existing selection from other hovered triggers', async () => {
    const { trigger, tip } = setup('<span title="first ID">first</span><span title="second ID">second</span>')
    const other = trigger.nextElementSibling!
    mouse(trigger, 'mouseover')
    mouse(trigger, 'mouseout', tip)
    mouse(tip, 'mouseover', trigger)
    expect(pointer(tip, 'pointerdown').defaultPrevented).toBe(false)
    mouse(tip, 'mouseout', other)
    mouse(other, 'mouseover', tip)
    await vi.advanceTimersByTimeAsync(500)
    expect(tip.textContent).toBe('first ID')
    const selection = select(tip)
    pointer(other, 'pointerup')
    mouse(other, 'mouseover')
    await vi.advanceTimersByTimeAsync(500)
    expect(visible(tip)).toBe(true)
    expect(selection.toString()).toBe('first ID')
    const copyKey = new KeyboardEvent('keydown', { key: 'c', ctrlKey: true, bubbles: true, cancelable: true })
    document.dispatchEvent(copyKey)
    expect(copyKey.defaultPrevented).toBe(false)
    pointer(tip, 'pointerdown', 2)                                              
    expect(selection.toString()).toBe('first ID')
    expect(pointer(document.body, 'pointerdown').defaultPrevented).toBe(false)
    expect(visible(tip)).toBe(false)
  })

  it('keeps a reading snapshot stable until the next opening', async () => {
    const { trigger, tip } = setup()
    mouse(trigger, 'mouseover')
    mouse(trigger, 'mouseout', tip)
    mouse(tip, 'mouseover', trigger)
    trigger.setAttribute('title', 'updated fee\nsecond line')
    await flush()
    expect(tip.textContent).toBe('full asset ID')
    mouse(tip, 'mouseout', document.body)
    await vi.advanceTimersByTimeAsync(250)
    mouse(trigger, 'mouseover')
    expect(tip.textContent).toBe('updated fee\nsecond line')
  })

  it('retains keyboard focus inside a trigger and releases only its own ARIA description', async () => {
    const { trigger, tip } = setup('<span title="details" aria-describedby="existing"><button>one</button><button>two</button></span><button id="outside">outside</button>')
    const buttons = trigger.querySelectorAll('button')
    buttons[0]!.focus()
    expect(visible(tip)).toBe(true)
    expect(trigger.getAttribute('aria-describedby')).toBe('existing app-tooltip')
    buttons[1]!.focus()
    await vi.advanceTimersByTimeAsync(300)
    expect(visible(tip)).toBe(true)
    document.getElementById('outside')!.focus()
    await vi.advanceTimersByTimeAsync(250)
    expect(visible(tip)).toBe(false)
    expect(trigger.getAttribute('aria-describedby')).toBe('existing')
    buttons[0]!.focus()
    trigger.setAttribute('aria-describedby', 'existing app-tooltip added-later')
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    expect(visible(tip)).toBe(false)
    expect(trigger.getAttribute('aria-describedby')).toBe('existing added-later')
  })

  it('does not steal or duplicate the trigger action', () => {
    const { trigger, tip } = setup('<button title="submit description">action</button>')
    const action = vi.fn()
    trigger.addEventListener('click', action)
    mouse(trigger, 'mouseover')
    expect(pointer(trigger, 'pointerdown').defaultPrevented).toBe(false)
    trigger.click()
    expect(action).toHaveBeenCalledTimes(1)
    expect(visible(tip)).toBe(true)
  })

  it('allows internal scrolling but closes when the surrounding page scrolls', () => {
    const { trigger, tip } = setup()
    mouse(trigger, 'mouseover')
    tip.dispatchEvent(new Event('scroll'))
    expect(visible(tip)).toBe(true)
    document.body.dispatchEvent(new Event('scroll'))
    expect(visible(tip)).toBe(false)
  })

  it.each(['resize', 'blur'])('closes on window %s even with a selection', event => {
    const { trigger, tip } = setup()
    mouse(trigger, 'mouseover')
    select(tip)
    window.dispatchEvent(new Event(event))
    expect(visible(tip)).toBe(false)
    expect(window.getSelection()!.toString()).toBe('')
  })

  it('closes after a selection is cleared, and preserves selections elsewhere on dismissal', async () => {
    const { trigger, tip } = setup('<span title="details">trigger</span><p>other selection</p>')
    const other = trigger.nextElementSibling!
    mouse(trigger, 'mouseover')
    const selection = select(tip)
    mouse(trigger, 'mouseout', document.body)
    await vi.advanceTimersByTimeAsync(300)
    expect(visible(tip)).toBe(true)
    selection.removeAllRanges()
    document.dispatchEvent(new Event('selectionchange'))
    await vi.advanceTimersByTimeAsync(250)
    expect(visible(tip)).toBe(false)
    mouse(trigger, 'mouseover')
    select(other)
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    expect(selection.toString()).toBe('other selection')
  })

  it('closes when its trigger is detached, including while the text is selected', async () => {
    const { trigger, tip } = setup()
    mouse(trigger, 'mouseover')
    select(tip)
    trigger.remove()
    await flush()
    expect(visible(tip)).toBe(false)
  })

  it('accepts direct data-tip changes and renders them as text', async () => {
    const { trigger, tip } = setup('<span data-tip="initial">trigger</span>')
    mouse(trigger, 'mouseover')
    trigger.setAttribute('data-tip', '<img src=x onerror=alert(1)>\nfull ID')
    await flush()
    expect(tip.textContent).toBe('<img src=x onerror=alert(1)>\nfull ID')
    expect(tip.children.length).toBe(0)
    trigger.removeAttribute('data-tip')
    await flush()
    expect(visible(tip)).toBe(false)
  })

  it('places the tooltip above an edge trigger and keeps it inside the viewport', () => {
    const { trigger, tip } = setup()
    vi.spyOn(window, 'innerWidth', 'get').mockReturnValue(400)
    vi.spyOn(window, 'innerHeight', 'get').mockReturnValue(600)
    vi.spyOn(trigger, 'getBoundingClientRect').mockReturnValue({ left: 380, top: 580, right: 398, bottom: 598 } as DOMRect)
    vi.spyOn(tip, 'offsetWidth', 'get').mockReturnValue(300)
    vi.spyOn(tip, 'offsetHeight', 'get').mockReturnValue(120)
    mouse(trigger, 'mouseover')
    expect(tip.style.left).toBe('92px')
    expect(tip.style.top).toBe('454px')
  })

  it('cleans up observers, listeners and pending dismissal and keeps only one installation', async () => {
    const { trigger, tip } = setup()
    mouse(trigger, 'mouseover')
    mouse(trigger, 'mouseout', document.body)
    cleanup!()
    expect(tip.isConnected).toBe(false)
    trigger.setAttribute('title', 'not observed')
    mouse(trigger, 'mouseover')
    await vi.advanceTimersByTimeAsync(300)
    expect(trigger.getAttribute('title')).toBe('not observed')
    expect(document.querySelectorAll('#app-tooltip').length).toBe(0)
    expect(vi.getTimerCount()).toBe(0)
    cleanup = installTooltip()
    cleanup = installTooltip()
    expect(document.querySelectorAll('#app-tooltip').length).toBe(1)
  })

  it('does no layout reads or position writes during 1,000 mouse moves on a 1,000-title page', () => {
    const { trigger, tip } = setup(Array.from({ length: 1000 }, (_, i) => `<span title="asset ${i}">${i}</span>`).join(''))
    const width = vi.spyOn(tip, 'offsetWidth', 'get').mockReturnValue(200)
    const height = vi.spyOn(tip, 'offsetHeight', 'get').mockReturnValue(80)
    const rect = vi.spyOn(trigger, 'getBoundingClientRect')
    const originalStyle = tip.style
    const writes = vi.fn()
    Object.defineProperty(tip, 'style', { configurable: true, get: () => new Proxy(originalStyle, {
      set(target, property, value) {
        writes(property)
        return Reflect.set(target, property, value)
      },
    }) })
    mouse(trigger, 'mouseover')
    width.mockClear(); height.mockClear(); rect.mockClear(); writes.mockClear()
    for (let i = 0; i < 1000; i++) trigger.dispatchEvent(new MouseEvent('mousemove', { bubbles: true, clientX: i, clientY: i }))
    expect(width).not.toHaveBeenCalled()
    expect(height).not.toHaveBeenCalled()
    expect(rect).not.toHaveBeenCalled()
    expect(writes).not.toHaveBeenCalled()
    expect(document.querySelectorAll('#app-tooltip').length).toBe(1)
    expect(vi.getTimerCount()).toBe(0)
  })

  it('scans only the newly added subtree, coalescing title updates without rescanning the page', async () => {
    setup(Array.from({ length: 1000 }, (_, i) => `<span title="existing ${i}">${i}</span>`).join(''))
    const pageScans = vi.spyOn(document.body, 'querySelectorAll')
    const subtree = document.createElement('section')
    subtree.innerHTML = Array.from({ length: 1000 }, (_, i) => `<span title="added ${i}">${i}</span>`).join('')
    const subtreeScans = vi.spyOn(subtree, 'querySelectorAll')
    document.body.appendChild(subtree)
    await flush()
    const added = subtree.firstElementChild!
    for (let i = 0; i < 100; i++) added.setAttribute('title', `update ${i}`)
    await flush()
    await flush()
    expect(added.getAttribute('data-tip')).toBe('update 99')
    expect(subtree.lastElementChild!.getAttribute('data-tip')).toBe('added 999')
    expect(subtreeScans).toHaveBeenCalledTimes(1)
    expect(pageScans).not.toHaveBeenCalled()
  })

  it('suppresses sticky hover and tap-triggered tooltips on touch pointers while keeping keyboard focus working', () => {
    let now = 10_000
    vi.spyOn(Date, 'now').mockImplementation(() => now)
    const { trigger, tip } = setup('<button title="mobile help">help</button>')
    trigger.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, pointerType: 'touch' }))
    mouse(trigger, 'mouseover')
    trigger.dispatchEvent(new FocusEvent('focusin', { bubbles: true }))
    expect(visible(tip)).toBe(false)
    now += 900
    trigger.dispatchEvent(new FocusEvent('focusin', { bubbles: true }))
    expect(visible(tip)).toBe(true)
    document.body.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true, pointerType: 'touch' }))
    expect(visible(tip)).toBe(false)
  })
})
