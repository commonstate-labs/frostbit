                                                                                                      
                                                                                           
let uninstallTooltip: (() => void) | undefined

export function installTooltip() {
  uninstallTooltip?.()
  const tip = document.createElement('div')
  tip.className = 'app-tooltip'
  tip.id = 'app-tooltip'
  tip.setAttribute('role', 'tooltip')
  document.body.appendChild(tip)

  let current: Element | null = null
  let ownsDescription = false
  let overTrigger = false
  let overTip = false
  let dragging = false
  let frozen = false
  let closeTimer: ReturnType<typeof setTimeout> | undefined
  let observing = false
  let lastTouchAt = 0
  const coarseQuery = typeof window.matchMedia === 'function'
    ? window.matchMedia('(hover: none) and (pointer: coarse)')
    : null
  let isCoarsePointer = !!coarseQuery?.matches
  const onCoarseChange = (event: MediaQueryListEvent) => { isCoarsePointer = event.matches }
  coarseQuery?.addEventListener?.('change', onCoarseChange)
  const blankedTitles = new WeakMap<Element, string>()

  const contains = (root: Element | null, target: EventTarget | null) =>
    target instanceof Node && !!root?.contains(target)
  const resolve = (target: EventTarget | null) =>
    target instanceof Element ? target.closest('[data-tip]') : null
  const hasSelection = () => {
    const selection = window.getSelection()
    return !!selection && !selection.isCollapsed &&
      (contains(tip, selection.anchorNode) || contains(tip, selection.focusNode))
  }
  const cancelClose = () => {
    if (closeTimer !== undefined) clearTimeout(closeTimer)
    closeTimer = undefined
  }
  const releaseDescription = () => {
    if (!current || !ownsDescription) return
    const ids = (current.getAttribute('aria-describedby') || '').split(/\s+/).filter(id => id && id !== tip.id)
    if (ids.length) current.setAttribute('aria-describedby', ids.join(' '))
    else current.removeAttribute('aria-describedby')
    ownsDescription = false
  }
  const hide = () => {
    cancelClose()
    releaseDescription()
    current = null
    overTrigger = overTip = dragging = frozen = false
    tip.classList.remove('visible')
                                                                                    
    if (hasSelection()) window.getSelection()?.removeAllRanges()
    tip.textContent = ''
  }
  const retained = () => overTrigger || overTip || dragging || hasSelection() || contains(current, document.activeElement)
  const scheduleClose = (checkAfterFocusChange = false) => {
    cancelClose()
    if (!current || (!checkAfterFocusChange && retained())) return
    closeTimer = setTimeout(() => {
      closeTimer = undefined
      if (!retained()) hide()
    }, 250)
  }

  const place = () => {
    if (!current) return
    const pad = 8, gap = 6
    const rect = current.getBoundingClientRect()
    tip.style.maxHeight = ''
    let height = tip.offsetHeight
    const below = Math.max(0, window.innerHeight - pad - rect.bottom - gap)
    const above = Math.max(0, rect.top - pad - gap)
    const onTop = height > below && above > below
    const available = onTop ? above : below
    if (height > available) {
      tip.style.maxHeight = `${available}px`
      height = tip.offsetHeight
    }
    const width = tip.offsetWidth
    const x = Math.max(pad, Math.min(rect.left, window.innerWidth - width - pad))
    const y = Math.max(pad, Math.min(onTop ? rect.top - gap - height : rect.bottom + gap, window.innerHeight - height - pad))
    tip.style.left = `${x}px`
    tip.style.top = `${y}px`
  }
  const updateContent = () => {
    if (!current || frozen || dragging || hasSelection()) return
    const text = current.getAttribute('data-tip') || ''
    if (!text) { hide(); return }
    if (tip.textContent === text) return
    tip.textContent = text
    place()
  }
  const show = (el: Element) => {
    const text = el.getAttribute('data-tip') || ''
    if (!text) return
    cancelClose()
    if (current === el) return
    hide()
    current = el
    const ids = (el.getAttribute('aria-describedby') || '').split(/\s+/).filter(Boolean)
    ownsDescription = !ids.includes(tip.id)
    if (ownsDescription) el.setAttribute('aria-describedby', [...ids, tip.id].join(' '))
    tip.textContent = text
    tip.scrollTop = 0
    place()
    tip.classList.add('visible')
  }

  const migrate = (el: Element) => {
    const raw = el.getAttribute('title')
    if (!raw) return
    el.setAttribute('data-tip', raw)
                                                                                 
                                                                                 
    if (observing) blankedTitles.set(el, raw)
    el.setAttribute('title', '')
  }
  const sweep = (root: Element) => {
    migrate(root)
    root.querySelectorAll('[title]').forEach(migrate)
  }
  sweep(document.body)
  const mo = new MutationObserver(records => {
    const titles = new Set<Element>()
    const added = new Set<Element>()
    let contentChanged = false
    for (const record of records) {
      if (record.type === 'attributes' && record.target instanceof Element) {
        if (record.attributeName === 'title') {
          if (blankedTitles.get(record.target) === record.oldValue) {
            blankedTitles.delete(record.target)
          } else titles.add(record.target)
        } else if (record.target === current) contentChanged = true
      } else if (record.type === 'childList') {
        record.addedNodes.forEach(node => {
          if (node instanceof Element && !tip.contains(node)) added.add(node)
        })
      }
    }
                                                                        
    for (const el of titles) {
      if (!el.getAttribute('title')) el.removeAttribute('data-tip')
      else migrate(el)
      if (el === current) contentChanged = true
    }
    for (const root of added) {
      let parent = root.parentElement
      while (parent && !added.has(parent)) parent = parent.parentElement
      if (!parent && root.isConnected) sweep(root)
    }
    if (current && !current.isConnected) hide()
    else if (contentChanged) updateContent()
  })
  mo.observe(document.body, { subtree: true, childList: true, attributes: true, attributeOldValue: true, attributeFilter: ['title', 'data-tip'] })
  observing = true

  const onMouseOver = (event: MouseEvent) => {
    if (isCoarsePointer || Date.now() - lastTouchAt < 800) return
    if (contains(tip, event.target) && current) {
      overTip = frozen = true
      overTrigger = false
      cancelClose()
      return
    }
    if (dragging || hasSelection()) return
    const el = resolve(event.target)
    if (!el) return
    show(el)
    if (current === el) {
      overTrigger = true
      overTip = false
      cancelClose()
    }
  }
  const onMouseOut = (event: MouseEvent) => {
    if (!current || (!contains(current, event.target) && !contains(tip, event.target))) return
    overTrigger = contains(current, event.relatedTarget)
    overTip = contains(tip, event.relatedTarget)
    if (overTip) frozen = true
    scheduleClose()
  }
  const onFocusIn = (event: FocusEvent) => {
    if (dragging || Date.now() - lastTouchAt < 800) return
    const el = resolve(event.target)
    if (el) show(el)
  }
                                                                        
  const onFocusOut = () => scheduleClose(true)
  const onPointerDown = (event: PointerEvent) => {
    if (event.pointerType === 'touch') {
      lastTouchAt = Date.now()
      if (current && !contains(tip, event.target)) hide()
      return
    }
    if (!current) return
    if (contains(tip, event.target)) {
      if (event.button === 0) dragging = true
      frozen = true
      cancelClose()
    } else if (!contains(current, event.target)) hide()
  }
  const onPointerUp = () => {
    dragging = false
    scheduleClose()
  }
  const onSelectionChange = () => {
    if (!current) return
    if (hasSelection()) {
      frozen = true
      cancelClose()
    } else scheduleClose()
  }
  const onKeyDown = (event: KeyboardEvent) => {
    if (event.key === 'Escape') hide()
  }
  const onScroll = (event: Event) => {
    if (!contains(tip, event.target)) hide()
  }

  document.addEventListener('mouseover', onMouseOver, true)
  document.addEventListener('mouseout', onMouseOut, true)
  document.addEventListener('focusin', onFocusIn, true)
  document.addEventListener('focusout', onFocusOut, true)
  document.addEventListener('pointerdown', onPointerDown, true)
  document.addEventListener('pointerup', onPointerUp, true)
  document.addEventListener('pointercancel', onPointerUp, true)
  document.addEventListener('selectionchange', onSelectionChange)
  document.addEventListener('keydown', onKeyDown)
  window.addEventListener('scroll', onScroll, true)
  window.addEventListener('resize', hide)
  window.addEventListener('blur', hide)

  const cleanup = () => {
    mo.disconnect()
    hide()
    coarseQuery?.removeEventListener?.('change', onCoarseChange)
    document.removeEventListener('mouseover', onMouseOver, true)
    document.removeEventListener('mouseout', onMouseOut, true)
    document.removeEventListener('focusin', onFocusIn, true)
    document.removeEventListener('focusout', onFocusOut, true)
    document.removeEventListener('pointerdown', onPointerDown, true)
    document.removeEventListener('pointerup', onPointerUp, true)
    document.removeEventListener('pointercancel', onPointerUp, true)
    document.removeEventListener('selectionchange', onSelectionChange)
    document.removeEventListener('keydown', onKeyDown)
    window.removeEventListener('scroll', onScroll, true)
    window.removeEventListener('resize', hide)
    window.removeEventListener('blur', hide)
    tip.remove()
    if (uninstallTooltip === cleanup) uninstallTooltip = undefined
  }
  uninstallTooltip = cleanup
  return cleanup
}
