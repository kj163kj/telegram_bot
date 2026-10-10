import { useEffect, useState } from 'react'
import { CheckCircle2, RadioTower, XCircle } from 'lucide-react'

export default function Result({ result }) {
  const [seconds, setSeconds] = useState(result?.cooldown_seconds || 0)

  useEffect(() => {
    if (!seconds) return
    const id = window.setInterval(() => setSeconds((value) => Math.max(value - 1, 0)), 1000)
    return () => window.clearInterval(id)
  }, [seconds])

  if (!result) return null

  const awaitingChannel = result.passed && !result.approved
  const percent = Math.round(result.score * 100)
  const hasQuestions = result.total > 0
  if (awaitingChannel) {
    return (
      <div className="quiz-step center-panel result-pending">
        <RadioTower size={56} />
        <h1>等待入群批准</h1>
        <p>请返回机器人私聊。</p>
        <button className="secondary-button" onClick={() => window.Telegram?.WebApp?.close?.()}>返回 Telegram</button>
      </div>
    )
  }

  return (
    <div className={result.passed ? 'quiz-step center-panel result-pass' : 'quiz-step center-panel result-fail'}>
      {result.passed ? <CheckCircle2 size={56} /> : <XCircle size={56} />}
      <h1>{result.approved ? '入群申请已批准' : '验证未通过'}</h1>
      {hasQuestions ? (
        <p>答对 {result.correct} / {result.total} 题，得分 {percent}%</p>
      ) : (
        <p>人机验证已通过。</p>
      )}
      {result.passed ? (
        <p>你的入群申请已自动批准，请返回 Telegram。</p>
      ) : (
        <p>请等待 {formatTime(seconds)} 后重新申请。</p>
      )}
      <button className="secondary-button" onClick={() => window.Telegram?.WebApp?.close?.()}>返回 Telegram</button>
    </div>
  )
}

function formatTime(totalSeconds) {
  const minutes = Math.floor(totalSeconds / 60)
  const seconds = totalSeconds % 60
  return `${minutes}:${seconds.toString().padStart(2, '0')}`
}
