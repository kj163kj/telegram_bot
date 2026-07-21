import { useEffect, useState } from 'react'
import { CheckCircle2, Send } from 'lucide-react'
import { quizApi } from '../../api.js'

export default function Questions({ token, onComplete, onError }) {
  const [questions, setQuestions] = useState([])
  const [index, setIndex] = useState(0)
  const [answers, setAnswers] = useState({})
  const [lockedQuestions, setLockedQuestions] = useState({})
  const [submitting, setSubmitting] = useState(false)

  useEffect(() => {
    history.pushState(null, '', location.href)
    const blockBack = () => history.pushState(null, '', location.href)
    window.addEventListener('popstate', blockBack)
    quizApi.questions(token).then((data) => setQuestions(data.questions || [])).catch((err) => onError(err.message))
    return () => window.removeEventListener('popstate', blockBack)
  }, [token, onError])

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
