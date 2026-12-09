import { useEffect, useRef, useState } from 'react'

// How far the row slides to show its action.
const ACTION_WIDTH = 84

// SwipeRow reveals an action behind a list row when the row is swiped left:
// a finger or pen drags it, a trackpad swipes it with two fingers, a mouse
// opens it with a right click and the keyboard with the left arrow. The
// action runs only when its button is pressed; swiping right, pressing
// Escape or tapping elsewhere closes it. A mouse drag is left alone, so the
// row can still be dragged to reorder.
export default function SwipeRow({ open, onOpenChange, enabled = true, actionLabel, actionTitle, actionBusy = false, onAction, children }) {
  const rootRef = useRef(null)
  const gesture = useRef(null)
  const wheel = useRef({ total: 0, timer: 0 })
  const swallowClick = useRef(false)
  const [drag, setDrag] = useState(null)

  useEffect(() => {
    if (!open) return undefined
    function outside(event) {
      if (!rootRef.current?.contains(event.target)) onOpenChange(false)
    }
    function escape(event) {
      if (event.key === 'Escape') onOpenChange(false)
    }
    document.addEventListener('pointerdown', outside)
    document.addEventListener('keydown', escape)
    return () => {
      document.removeEventListener('pointerdown', outside)
      document.removeEventListener('keydown', escape)
    }
  }, [open, onOpenChange])

  useEffect(() => () => clearTimeout(wheel.current.timer), [])

  if (!enabled) return children

  const offset = drag ?? (open ? -ACTION_WIDTH : 0)
  const clamp = (value) => Math.max(-ACTION_WIDTH * 1.25, Math.min(0, value))

  function pointerDown(event) {
    if (event.pointerType === 'mouse' || event.button > 0) return
    gesture.current = { id: event.pointerId, x: event.clientX, y: event.clientY, base: open ? -ACTION_WIDTH : 0, active: false }
  }

  function pointerMove(event) {
    const current = gesture.current
    if (!current || current.id !== event.pointerId) return
    const dx = event.clientX - current.x
    const dy = event.clientY - current.y
    if (!current.active) {
      // A mostly vertical move is the list scrolling.
      if (Math.abs(dy) > 10 && Math.abs(dy) >= Math.abs(dx)) {
        gesture.current = null
        return
      }
      if (Math.abs(dx) < 10 || Math.abs(dx) <= Math.abs(dy)) return
      current.active = true
      try { event.currentTarget.setPointerCapture(event.pointerId) } catch { /* Synthetic or already released pointer. */ }
    }
    setDrag(clamp(current.base + dx))
  }

  function pointerEnd(event) {
    const current = gesture.current
    gesture.current = null
    if (!current || current.id !== event.pointerId || !current.active) return
    swallowClick.current = true
    setDrag(null)
    onOpenChange(clamp(current.base + event.clientX - current.x) < -ACTION_WIDTH / 2)
  }

  function clickCapture(event) {
    if (event.target.closest('.swipe-row-action')) return
    // The click that ends a swipe, or a tap on an open row, only closes it.
    if (swallowClick.current || open) {
      swallowClick.current = false
      event.preventDefault()
      event.stopPropagation()
      if (open) onOpenChange(false)
    }
  }

  function wheelSwipe(event) {
    if (Math.abs(event.deltaX) <= Math.abs(event.deltaY)) return
    const state = wheel.current
    state.total += event.deltaX
    clearTimeout(state.timer)
    state.timer = setTimeout(() => { state.total = 0 }, 200)
    if (state.total > 40 && !open) {
      state.total = 0
      onOpenChange(true)
    } else if (state.total < -40 && open) {
      state.total = 0
      onOpenChange(false)
    }
  }

  function keyDown(event) {
    if (event.target.closest('.swipe-row-action')) return
    if (event.key === 'ArrowLeft' && !open) {
      event.preventDefault()
      onOpenChange(true)
    } else if (event.key === 'ArrowRight' && open) {
      event.preventDefault()
      onOpenChange(false)
    }
  }

  return (
    <div
      className={['swipe-row', open ? 'open' : '', drag !== null ? 'dragging' : ''].filter(Boolean).join(' ')}
      ref={rootRef}
      onPointerDown={pointerDown}
      onPointerMove={pointerMove}
      onPointerUp={pointerEnd}
      onPointerCancel={pointerEnd}
      onClickCapture={clickCapture}
      onWheel={wheelSwipe}
      onContextMenu={(event) => { event.preventDefault(); onOpenChange(!open) }}
      onKeyDown={keyDown}
    >
      {offset < 0 && (
        <button
          className="swipe-row-action"
          type="button"
          style={{ width: ACTION_WIDTH }}
          title={actionTitle}
          aria-label={actionTitle}
          disabled={actionBusy}
          tabIndex={open ? 0 : -1}
          onClick={onAction}
        >
          {actionLabel}
        </button>
      )}
      <div className="swipe-row-content" style={offset ? { transform: `translateX(${offset}px)` } : undefined}>
        {children}
      </div>
    </div>
  )
}
