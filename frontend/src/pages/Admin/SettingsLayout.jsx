import { useLayoutEffect, useRef, useState } from 'react'
import { ArrowLeft, ChevronRight } from 'lucide-react'

// Settings pages have at most two levels. The first level holds titled
// sections of rows; a row may open a second-level page in the same pane,
// shown with a breadcrumb and a back button. Dialogs only edit one value or
// one record.

// A titled group of setting rows.
export function SettingSection({ title, description, children, className = '' }) {
  return (
    <section className={['setting-section', className].filter(Boolean).join(' ')} aria-label={title}>
      {title && (
        <header className="setting-section-header">
          <h2>{title}</h2>
          {description && <p>{description}</p>}
        </header>
      )}
      <div className="settings-list">{children}</div>
    </section>
  )
}

// The header of a second-level page: back to the first level and where the
// page sits.
export function SubPageHeader({ parent, title, onBack }) {
  return (
    <header className="nm-manager-toolbar setting-subpage-header">
      <button className="icon-button setting-subpage-back" type="button" onClick={onBack} title={`返回${parent}`} aria-label={`返回${parent}`}>
        <ArrowLeft size={18} />
      </button>
      <nav className="setting-breadcrumb" aria-label="当前位置">
        <span>{parent}</span>
        <ChevronRight size={14} aria-hidden="true" />
        <strong>{title}</strong>
      </nav>
    </header>
  )
}

// useSubPage tracks the open second-level page. Opening one scrolls the pane
// to the top; going back restores where the first level was scrolled to.
export function useSubPage() {
  const [page, setPage] = useState(null)
  const anchor = useRef(null)
  const saved = useRef(0)

  function scroller() {
    let node = anchor.current?.parentElement
    while (node) {
      const overflow = getComputedStyle(node).overflowY
      if ((overflow === 'auto' || overflow === 'scroll') && node.scrollHeight > node.clientHeight) return node
      node = node.parentElement
    }
    return document.scrollingElement
  }

  useLayoutEffect(() => {
    const node = scroller()
    if (node) node.scrollTop = page ? 0 : saved.current
  }, [page])

  return {
    page,
    anchor,
    open(next) {
      saved.current = scroller()?.scrollTop || 0
      setPage(next)
    },
    close() {
      setPage(null)
    }
  }
}
