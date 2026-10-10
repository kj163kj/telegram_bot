import { useEffect, useState } from 'react'
import { CheckCircle2, Send } from 'lucide-react'
import { quizApi } from '../../api.js'

export default function Questions({ token, onComplete, onError }) {
  const [questions, setQuestions] = useState([])
  const [index, setIndex] = useState(0)
  const [answers, setAnswers] = useState(() => {
    try { return JSON.parse(sessionStorage.getItem(`quiz-answers:${token}`) || '{}') } catch { return {} }
  })
  const [lockedQuestions, setLockedQuestions] = useState({})
  const [submitting, setSubmitting] = useState(false)
  const [loadError, setLoadError] = useState('')
  const [retry, setRetry] = useState(0)

  useEffect(() => {
    history.pushState(null, '', location.href)
    const blockBack = () => history.pushState(null, '', location.href)
    window.addEventListener('popstate', blockBack)
    let active = true
    setLoadError('')
    quizApi.questions(token).then((data) => {
      if (!active) return
      if (!data.questions?.length) { setLoadError('题库暂不可用，请联系管理员'); return }
      setQuestions(data.questions)
      let saved = {}
      try { saved = JSON.parse(sessionStorage.getItem(`quiz-answers:${token}`) || '{}') } catch { /* Ignore invalid local drafts. */ }
      const valid = Object.fromEntries(data.questions.filter((q) => q.options.some((o) => o.key === saved[q.id])).map((q) => [q.id, saved[q.id]]))
      setAnswers(valid)
    }).catch((err) => { if (active) setLoadError(err.message) })
    return () => { active = false; window.removeEventListener('popstate', blockBack) }
  }, [token, retry])

  useEffect(() => { sessionStorage.setItem(`quiz-answers:${token}`, JSON.stringify(answers)) }, [token, answers])

  if (loadError) return <div className="quiz-step center-panel"><p className="error-text">{loadError}</p><button className="secondary-button" onClick={() => setRetry((value) => value + 1)}>重试</button></div>

  if (!questions.length) {
    return <div className="quiz-step center-panel">正在抽取题目...</div>
  }

  const question = questions[index]
  const selected = answers[question.id]
  const locked = !!lockedQuestions[question.id]
  const complete = Object.keys(answers).length === questions.length

  function choose(option) {
    if (locked) return
    setAnswers((prev) => ({ ...prev, [question.id]: option }))
  }

  function nextQuestion() {
    setLockedQuestions((prev) => ({ ...prev, [question.id]: true }))
    setIndex(index + 1)
  }

  async function submit() {
    if (submitting) return
    setSubmitting(true)
    try {
      const data = await quizApi.submit(token, answers)
      onComplete(data)
    } catch (err) {
      onError(err.message)
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <div className="quiz-step questions-step">
      <div className="question-topline">
        <span>第 {index + 1} / {questions.length} 题</span>
        <progress value={index + 1} max={questions.length} />
      </div>
      <h1 className="question-title">{question.content}</h1>
      <div className="option-list">
        {(question.options || []).map((option) => (
          <button
            key={option.key}
            className={`${selected === option.key ? 'option selected' : 'option'}${locked ? ' locked' : ''}`}
            aria-disabled={locked}
            onClick={() => choose(option.key)}
          >
            <strong>{option.label}</strong>
            <span>{option.text}</span>
            {selected === option.key && <CheckCircle2 size={18} />}
          </button>
        ))}
      </div>
      <div className="question-actions">
        <button className="secondary-button" disabled={index === 0} onClick={() => setIndex(index - 1)}>上一题</button>
        {index < questions.length - 1 && (
          <button className="primary-button" disabled={!selected} onClick={nextQuestion}>下一题</button>
        )}
        {index === questions.length - 1 && (
          <button className="primary-button" disabled={!complete || submitting} onClick={submit}>
            <Send size={18} />
            提交答案
          </button>
        )}
      </div>
    </div>
  )
}
