import { useEffect, useRef, useState } from 'react'
import { Check, RefreshCw, ShieldAlert, X } from 'lucide-react'
import { adminApi } from '../../api.js'

const states = [['pending', '待处理'], ['in_progress', '处理中'], ['resolved', '已处置'], ['rejected', '已驳回']]
const actions = [['none', '记录结论'], ['warn', '警告'], ['temp_mute', '临时禁言'], ['perm_mute', '永久禁言'], ['ban', '封禁'], ['kick', '踢出'], ['delete', '删除消息'], ['delete_kick', '删除并踢出']]

export default function ReviewQueue({ chatId, currentUser }) {
  const [status, setStatus] = useState('pending')
  const [items, setItems] = useState([])
  const [editor, setEditor] = useState(null)
  const [action, setAction] = useState('none')
  const [minutes, setMinutes] = useState(10)
  const [resolution, setResolution] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const guard = useRef(false)
  const request = useRef(null)

  async function load() {
    request.current?.abort()
    const controller = new AbortController(); request.current = controller
    const data = await adminApi.reviews(chatId, status, controller.signal)
    if (!controller.signal.aborted) setItems(data.items || [])
  }
  useEffect(() => { setItems([]); setEditor(null); load().catch((err) => { if (err.name !== 'AbortError') setError(err.message) }); return () => request.current?.abort() }, [chatId, status])

  async function run(operation) {
    if (guard.current) return
    guard.current = true; setBusy(true); setError('')
    try { await operation() } catch (err) { setError(err.message) } finally { guard.current = false; setBusy(false) }
  }
  async function open(item) {
    await run(async () => {
      if (item.status === 'pending') await adminApi.claimReview(item.id)
      setAction('none'); setResolution(''); setEditor({ ...item, status: 'in_progress', claimedHere: item.status === 'pending' })
    })
  }
  async function close() {
    await run(async () => { if (editor.claimedHere) await adminApi.releaseReview(editor.id); setEditor(null); await load() })
  }
  async function submit(outcome) {
    if (outcome === 'resolved' && action !== 'none' && !window.confirm('执行所选处置？删除的消息无法恢复。')) return
    await run(async () => { await adminApi.resolveReview(editor.id, outcome, resolution.trim() || (outcome === 'rejected' ? '管理员驳回' : '管理员确认'), outcome === 'rejected' ? 'none' : action, Number(minutes)); setEditor(null); await load() })
  }
  return <section className="review-queue">
    <header className="nm-manager-toolbar"><strong><ShieldAlert size={16} /> 复核、举报与申诉</strong><button className="icon-button" title="刷新工单" disabled={busy} onClick={() => run(load)}><RefreshCw size={16} /></button></header>
    <nav className="dashboard-section-tabs" aria-label="工单状态">{states.map(([key, label]) => <button type="button" key={key} className={status === key ? 'active' : ''} onClick={() => { if (!editor) setStatus(key) }} disabled={busy || !!editor}>{label}</button>)}</nav>
    {error && <p className="error-text">{error}</p>}
    {editor ? <form className="nm-form-list" onSubmit={(event) => { event.preventDefault(); submit('resolved') }}>
      <strong>工单 #{editor.id}</strong><p style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{editor.evidence}</p>
      <label>处置<select value={action} onChange={(event) => setAction(event.target.value)}>{(editor.source === 'appeal' ? [['none', '记录结论'], ['unmute', '恢复限制前权限'], ['unban', '解除封禁'], ['unwarn', '撤销最近警告']] : editor.message_id > 0 ? actions : [['none', '记录结论']]).map(([key, label]) => <option value={key} key={key}>{label}</option>)}</select></label>
      {action === 'temp_mute' && <label>分钟<input type="number" min="1" max="43200" value={minutes} onChange={(event) => setMinutes(event.target.value)} /></label>}
      <label>处理结论<textarea rows="3" maxLength="4096" value={resolution} onChange={(event) => setResolution(event.target.value)} /></label>
      <footer className="button-row"><button type="button" className="secondary-button compact" disabled={busy} onClick={close}><X size={14} />取消</button><button type="button" className="secondary-button compact" disabled={busy} onClick={() => submit('rejected')}>驳回</button><button className="primary-button compact" disabled={busy}><Check size={14} />提交决定</button></footer>
    </form> : items.length ? items.map((item) => <article className="question-card nm-question-item" key={item.id}>
      <strong>#{item.id} · {({ ai: 'AI 复核', report: '用户举报', appeal: '处罚申诉', raid: '申请量告警', observation: '成员观察' })[item.source] || item.source}</strong><small>群 {item.chat_id} · 用户 {item.user_id}{item.reporter_count ? ` · ${item.reporter_count} 人举报` : ''}</small>
      <p style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{item.evidence}</p>{item.resolution && <p>{item.resolution}</p>}{item.decision_error && <p className="error-text">{item.decision_error}</p>}
      {['pending', 'in_progress'].includes(status) && !item.decision_json && <button className="secondary-button compact" disabled={busy} onClick={() => open(item)}>{status === 'pending' ? '认领处理' : '继续处理'}</button>}
      {['failed', 'needs_review'].includes(item.decision_status) && <button className="secondary-button compact" disabled={busy} onClick={() => run(async () => { await adminApi.retryReview(item.id); await load() })}><RefreshCw size={14} />重试决定</button>}
      {currentUser?.role === 'super_admin' && item.status === 'in_progress' && (!item.decision_json || item.decision_status === 'failed') && (item.assigned_kind !== 'backend' || Number(item.assigned_to) !== currentUser.id) && <button className="secondary-button compact" disabled={busy} onClick={() => run(async () => { await adminApi.takeoverReview(item.id); await load() })}>接管工单</button>}
    </article>) : <p className="muted">暂无工单</p>}
  </section>
}
