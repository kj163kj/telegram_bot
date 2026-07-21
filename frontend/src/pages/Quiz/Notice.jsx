import ReactMarkdown from 'react-markdown'
import { ArrowRight } from 'lucide-react'

export default function Notice({ content, onNext }) {
  return (
    <div className="quiz-step notice-step">
      <article className="markdown-body">
        <ReactMarkdown>{content}</ReactMarkdown>
      </article>
      <button className="primary-button" onClick={onNext}>
        <ArrowRight size={18} />
        我已阅读，开始验证
      </button>
    </div>
  )
}
