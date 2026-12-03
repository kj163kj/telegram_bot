import { useEffect, useRef, useState } from 'react'
import { Check, RefreshCw, ShieldAlert, X } from 'lucide-react'
import { adminApi } from '../../api.js'

const states = [['pending', '待处理'], ['in_progress', '处理中'], ['resolved', '已处置'], ['rejected', '已驳回']]
const actions = [['none', '记录结论'], ['warn', '警告'], ['temp_mute', '临时禁言'], ['perm_mute', '永久禁言'], ['ban', '封禁'], ['kick', '踢出'], ['delete', '删除消息'], ['delete_kick', '删除并踢出']]
const sourceLabels = { ai: 'AI 复核', report: '用户举报', appeal: '处罚申诉', raid: '申请量告警', observation: '成员观察', ai_unavailable: 'AI 不可用（历史记录）', system: '系统提醒', migration: '群迁移' }
const reviewReasons = {
  uncertain: 'AI 无法确定是否违规',
  low_confidence: 'AI 判定违规，但置信度低于 90%',
  unknown_type: 'AI 返回了未配置的违规类型',
  invalid_result: 'AI 返回的结果格式无效',
  policy_changed: '审核期间规则已变化',
  sender_admin: 'AI 判定违规，但发送者是群管理员，未自动处罚',
  member_unknown: 'AI 判定违规，但无法向 Telegram 确认发送者身份，未自动处罚',
  protected_sender: 'AI 判定违规，但发送者是管理员或权限无法确认，未自动处罚'
}

function aiResult(item) {
  try {
    const value = typeof item.result_json === 'string' ? JSON.parse(item.result_json) : item.result_json
    return value && typeof value === 'object' ? value : {}
  } catch {
    return {}
  }
}

// Older reviews predate review_reason; infer it from the stored AI result.
function reviewReason(result) {
  if (result.review_reason) return result.review_reason
  if (result.reason === 'invalid model result') return 'invalid_result'
  if (result.reason === '审核期间策略已变化') return 'policy_changed'
  if (result.status === 'uncertain') return 'uncertain'
  if (result.status === 'violation') return Number(result.confidence) >= 0.9 ? 'protected_sender' : 'low_confidence'
  return ''
}

// Names of the built-in AI risk types (go-backend admin_management.go);
// a custom type without a label keeps its key.
const builtInTypeLabels = { aff: 'AFF', ad: '广告', csam: '儿童色情', fraud: '诈骗', money_laundering: '洗钱', lottery: '博彩', gambling: '赌博' }

function aiVerdict(result) {
  const status = typeof result.match === 'boolean' ? (result.match ? '命中规则' : '未命中规则') : ({ violation: '违规', uncertain: '不确定', clean: '正常' })[result.status]
  if (!status) return ''
  const parts = [status]
  if (result.type_key) parts.push(result.type_label || builtInTypeLabels[result.type_key] || result.type_key)
  if (typeof result.confidence === 'number') parts.push(`置信度 ${Math.round(result.confidence * 100)}%`)
  return parts.join(' · ')
}

function formatTime(value) {
  if (!value) return ''
  const text = String(value)
  const parsed = new Date(text.includes('T') ? text : text.replace(' ', 'T') + 'Z')
  return Number.isNaN(parsed.getTime()) ? text : parsed.toLocaleString('zh-CN', { hour12: false })
}

export default function ReviewQueue({ chatId, currentUser, embedded = false, refreshNonce = 0, onEditingChange }) {
  const [status, setStatus] = useState('pending')
  const [items, setItems] = useState([])
  const [outages, setOutages] = useState([])
  const [page, setPage] = useState(1)
  const [pages, setPages] = useState(1)
  const [total, setTotal] = useState(0)
  const [loading, setLoading] = useState(false)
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
    setLoading(true)
    try {
      const data = await adminApi.reviews(chatId, status, controller.signal, page)
      if (!controller.signal.aborted) {
        setItems(data.items || []); setOutages(data.ai_outages || []); setPages(data.pages || 1); setTotal(data.total ?? data.items?.length ?? 0)
        if (page > (data.pages || 1)) setPage(data.pages || 1)
      }
    } finally { if (!controller.signal.aborted) setLoading(false) }
  }
  useEffect(() => { setItems([]); setEditor(null); load().catch((err) => { if (err.name !== 'AbortError') setError(err.message) }); return () => request.current?.abort() }, [chatId, status, page])

  useEffect(() => {
    if (!editor) return
    function handleKeyDown(event) {
      if (event.key === 'Escape') close()
    }
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [editor])

  useEffect(() => {
    onEditingChange?.(Boolean(editor) || busy)
    return () => onEditingChange?.(false)
  }, [Boolean(editor), busy, onEditingChange])

  useEffect(() => {
    if (refreshNonce > 0 && !editor) run(load)
  }, [refreshNonce])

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
  async function resetDecision(item, close) {
    if (!window.confirm(close ? '归档此失败决定？已执行的动作会保留，工单将关闭。' : '重新决策？原决定会保留在审计历史中；存在成功动作或未知结果时不能重置。')) return
    await run(async () => { await adminApi.resetReviewDecision(item.id, close); await load() })
  }
  return <section className={embedded ? 'review-queue review-queue-embedded' : 'review-queue'}>
    {!embedded && <header className="nm-manager-toolbar"><strong><ShieldAlert size={16} /> 复核、举报与申诉</strong><button className="icon-button" title="刷新工单" disabled={busy} onClick={() => run(load)}><RefreshCw size={16} /></button></header>}
    <nav className="dashboard-section-tabs" aria-label="工单状态">{states.map(([key, label]) => <button type="button" key={key} className={status === key ? 'active' : ''} onClick={() => { if (!editor) { setStatus(key); setPage(1) } }} disabled={busy || !!editor}>{label}</button>)}</nav>
    {error && <p className="error-text">{error}</p>}
    {outages.map((outage) => <article className="question-card nm-question-item" key={`outage-${outage.id}`} role="status">
      <strong><span className="badge fail">AI 不可用</span> 群 {outage.chat_id}</strong>
      <small>自 {formatTime(outage.started_at)} 起 · {outage.failed_checks} 次检查未经 AI 审核 · 最近失败 {formatTime(outage.last_failed_at)}</small>
      <p>这不是 AI 的判定结果，故障期间消息直接放行，无需逐条复核。AI 恢复后会自动解除。</p>
      <p className="muted" style={{ overflowWrap: 'anywhere' }}>最近错误：{outage.last_error}</p>
    </article>)}
    {loading && <p className="muted" role="status">正在加载…</p>}
    {editor ? <form className="nm-form-list" onSubmit={(event) => { event.preventDefault(); submit('resolved') }}>
      <strong>工单 #{editor.id}</strong>
      {editor.source === 'ai' && (() => { const result = aiResult(editor); const reason = reviewReason(result); const verdict = aiVerdict(result); return (verdict || reason) && <p>{verdict && <span className="badge warn">AI 结论：{verdict}</span>} {reason && <span>{reviewReasons[reason] || reason}</span>}</p> })()}
      <p style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{editor.evidence}</p>
      <label>处置<select value={action} onChange={(event) => setAction(event.target.value)}>{(editor.source === 'appeal' ? [['none', '记录结论'], ['unmute', '恢复限制前权限'], ['unban', '解除封禁'], ['unwarn', '撤销最近警告']] : editor.message_id > 0 ? actions : [['none', '记录结论']]).map(([key, label]) => <option value={key} key={key}>{label}</option>)}</select></label>
      {action === 'temp_mute' && <label>分钟<input type="number" min="1" max="43200" value={minutes} onChange={(event) => setMinutes(event.target.value)} /></label>}
      <label>处理结论<textarea rows="3" maxLength="4096" value={resolution} onChange={(event) => setResolution(event.target.value)} /></label>
      <footer className="button-row"><button type="button" className="secondary-button compact" disabled={busy} onClick={close}><X size={14} />取消</button><button type="button" className="secondary-button compact" disabled={busy} onClick={() => submit('rejected')}>驳回</button><button className="primary-button compact" disabled={busy}><Check size={14} />提交决定</button></footer>
    </form> : items.length ? items.map((item) => <article className="question-card nm-question-item" key={item.id}>
      <strong>#{item.id} · {sourceLabels[item.source] || item.source}</strong><small>群 {item.chat_id} · 用户 {item.user_id}{item.reporter_count ? ` · ${item.reporter_count} 人举报` : ''}</small>
      {item.source === 'ai' && (() => { const result = aiResult(item); const reason = reviewReason(result); const verdict = aiVerdict(result); return (verdict || reason) && <p>{verdict && <span className="badge warn">AI 结论：{verdict}</span>} {reason && <span>{reviewReasons[reason] || reason}</span>}</p> })()}
      <p style={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{item.evidence}</p>{item.resolution && <p>{item.resolution}</p>}{item.decision_error && <p className="error-text">{item.decision_error}</p>}
      {['pending', 'in_progress'].includes(status) && !item.decision_json && <button className="secondary-button compact" disabled={busy} onClick={() => open(item)}>{status === 'pending' ? '认领处理' : '继续处理'}</button>}
      {['failed', 'needs_review'].includes(item.decision_status) && <button className="secondary-button compact" disabled={busy} onClick={() => run(async () => { await adminApi.retryReview(item.id); await load() })}><RefreshCw size={14} />重试决定</button>}
      {item.decision_status === 'failed' && (currentUser?.role === 'super_admin' || item.assigned_kind === 'backend' && Number(item.assigned_to) === currentUser?.id) && <div className="button-row"><button className="secondary-button compact" disabled={busy || loading} onClick={() => resetDecision(item, false)}>重新决策</button><button className="secondary-button compact" disabled={busy || loading} onClick={() => resetDecision(item, true)}>归档失败决定</button></div>}
      {currentUser?.role === 'super_admin' && item.status === 'in_progress' && (!item.decision_json || item.decision_status === 'failed') && (item.assigned_kind !== 'backend' || Number(item.assigned_to) !== currentUser.id) && <button className="secondary-button compact" disabled={busy} onClick={() => run(async () => { await adminApi.takeoverReview(item.id); await load() })}>接管工单</button>}
    </article>) : !loading && <p className="muted">暂无工单</p>}
    {!editor && pages > 1 && <footer className="button-row"><button className="secondary-button compact" disabled={busy || loading || page <= 1} onClick={() => setPage(page - 1)}>上一页</button><span>{page} / {pages} 页 · 共 {total} 条</span><button className="secondary-button compact" disabled={busy || loading || page >= pages} onClick={() => setPage(page + 1)}>下一页</button></footer>}
  </section>
}
