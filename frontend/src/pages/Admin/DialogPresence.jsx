import { createContext, Fragment, useContext, useEffect, useRef, useState } from 'react'

// Dialog exit and focus, shared by every admin dialog.
//
// DialogPresence keeps the last open render on screen while the dialog plays
// its exit animation, then unmounts it. The exit length comes from the CSS
// token --motion-duration-exit, which is 0 under reduced motion, so the
// dialog then unmounts at once. A timer (not animationend) ends the exit, so
// a lost event can never leave a dialog stuck on screen. Reopening during the
// exit mounts a fresh dialog, so no draft leaks from the closed one.
//
// DialogBackdrop is the backdrop element of each dialog. While closing it is
// inert and hidden from assistive technology. It moves focus into the dialog
// when it opens (unless the dialog already focused a field) and returns focus
// to the element that opened it when it closes.

const ClosingContext = createContext(false)

function exitDuration() {
  if (typeof window === 'undefined') return 0
  const value = getComputedStyle(document.documentElement).getPropertyValue('--motion-duration-exit').trim()
  const ms = value.endsWith('ms') ? parseFloat(value) : parseFloat(value) * 1000
  return Number.isFinite(ms) ? Math.max(0, ms) : 0
}

export function DialogPresence({ open, children }) {
  const [phase, setPhase] = useState(open ? 'open' : 'closed')
  const [session, setSession] = useState(0)
  const [wasOpen, setWasOpen] = useState(open)
  const last = useRef(children)
  if (open) last.current = children

  if (open !== wasOpen) {
    setWasOpen(open)
    if (open) {
      setSession((value) => value + 1)
      setPhase('open')
    } else {
      setPhase(exitDuration() > 0 ? 'closing' : 'closed')
    }
  }

  useEffect(() => {
    if (phase !== 'closing') return
    const timer = setTimeout(() => setPhase('closed'), exitDuration() + 40)
    return () => clearTimeout(timer)
  }, [phase])

  if (phase === 'closed') return null
  return (
    <ClosingContext.Provider value={phase === 'closing'}>
      <Fragment key={session}>{phase === 'open' ? children : last.current}</Fragment>
    </ClosingContext.Provider>
  )
}

// Safari does not focus a button on click, so remember what was pressed last.
let lastPressed = null
if (typeof document !== 'undefined') {
  document.addEventListener('pointerdown', (event) => {
    lastPressed = event.target instanceof Element
      ? event.target.closest('button, a[href], input, select, textarea, [tabindex], [role="button"]')
      : null
  }, true)
}

function useDialogFocus(ref, active) {
  useEffect(() => {
    const backdrop = ref.current
    if (!active || !backdrop) return undefined
    const focused = document.activeElement
    const opener = [focused, lastPressed].find((element) => element && element !== document.body && !backdrop.contains(element)) || null
    const frame = requestAnimationFrame(() => {
      const dialog = backdrop.querySelector('[role="dialog"]') || backdrop.firstElementChild
      if (!dialog || dialog.contains(document.activeElement)) return
      if (!dialog.hasAttribute('tabindex')) dialog.setAttribute('tabindex', '-1')
      dialog.focus({ preventScroll: true })
    })
    return () => {
      cancelAnimationFrame(frame)
      const current = document.activeElement
      const lost = !current || current === document.body || backdrop.contains(current)
      if (lost && opener?.isConnected) opener.focus({ preventScroll: true })
    }
  }, [active, ref])
}

export function DialogBackdrop({ className, onMouseDown, children }) {
  const closing = useContext(ClosingContext)
  const ref = useRef(null)
  useDialogFocus(ref, !closing)
  return (
    <div
      ref={ref}
      className={closing ? `${className} is-closing` : className}
      role="presentation"
      inert={closing ? '' : undefined}
      aria-hidden={closing || undefined}
      onMouseDown={closing ? undefined : onMouseDown}
    >
      {children}
    </div>
  )
}
