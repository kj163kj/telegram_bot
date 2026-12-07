import { useEffect, useRef } from 'react'

// A row of section tabs. When the tabs do not fit they scroll sideways: by
// swipe, trackpad or the mouse wheel, and the selected tab is kept in view.
export default function SectionTabs({ label, items, value, locked = false, onChange, className = '' }) {
  const listRef = useRef(null)

  useEffect(() => {
    const list = listRef.current
    if (!list) return undefined
    function wheel(event) {
      if (list.scrollWidth <= list.clientWidth || Math.abs(event.deltaX) >= Math.abs(event.deltaY)) return
      const max = list.scrollWidth - list.clientWidth
      const next = Math.min(Math.max(list.scrollLeft + event.deltaY, 0), max)
      if (next === list.scrollLeft) return
      event.preventDefault()
      list.scrollLeft = next
    }
    // data-scroll names the sides that hold more tabs; the CSS fades them.
    function mark() {
      const sides = []
      if (list.scrollLeft > 1) sides.push('left')
      if (list.scrollLeft + list.clientWidth < list.scrollWidth - 1) sides.push('right')
      if (sides.length) list.dataset.scroll = sides.join(' ')
      else delete list.dataset.scroll
    }
    mark()
    const observer = typeof ResizeObserver === 'function' ? new ResizeObserver(mark) : null
    observer?.observe(list)
    list.addEventListener('wheel', wheel, { passive: false })
    list.addEventListener('scroll', mark, { passive: true })
    return () => {
      observer?.disconnect()
      list.removeEventListener('wheel', wheel)
      list.removeEventListener('scroll', mark)
    }
  }, [])

  useEffect(() => {
    const list = listRef.current
    const active = list?.querySelector('button.active')
    if (!active) return
    const outer = list.getBoundingClientRect()
    const inner = active.getBoundingClientRect()
    if (inner.left < outer.left) list.scrollLeft -= outer.left - inner.left + 8
    else if (inner.right > outer.right) list.scrollLeft += inner.right - outer.right + 8
  }, [value])

  return (
    <nav className={['dashboard-section-tabs', className].filter(Boolean).join(' ')} aria-label={label} ref={listRef}>
      {items.map((item) => {
        const Icon = item.icon
        return (
          <button
            className={value === item.key ? 'active' : ''}
            key={item.key}
            type="button"
            aria-current={value === item.key ? 'page' : undefined}
            disabled={locked && value !== item.key}
            onClick={() => onChange(item.key)}
          >
            {Icon && <Icon size={17} />}
            <strong>{item.label}</strong>
          </button>
        )
      })}
    </nav>
  )
}
