import { useEffect, useState } from 'react'

// Request feedback. Every request still disables the workspace at once, which
// guards against double submits, but nothing changes on screen for short
// requests: disabled controls only dim once a request has run for 150 ms, and
// a 2px gold bar appears at the top once it has run for 300 ms.

export function useDelayedFlag(active, delay) {
  const [on, setOn] = useState(false)
  useEffect(() => {
    if (!active) {
      setOn(false)
      return undefined
    }
    const timer = setTimeout(() => setOn(true), delay)
    return () => clearTimeout(timer)
  }, [active, delay])
  return active && on
}

export function RequestProgress({ active }) {
  const shown = useDelayedFlag(active, 300)
  const [phase, setPhase] = useState('idle')

  useEffect(() => {
    if (shown) {
      setPhase('running')
      return undefined
    }
    setPhase((value) => (value === 'running' ? 'done' : value))
    const timer = setTimeout(() => setPhase((value) => (value === 'done' ? 'idle' : value)), 480)
    return () => clearTimeout(timer)
  }, [shown])

  if (phase === 'idle') return null
  return <div className={`request-progress is-${phase}`} role="progressbar" aria-label="正在处理请求" />
}
