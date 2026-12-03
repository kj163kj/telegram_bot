import { useEffect, useRef, useState } from 'react'
import { Archive, RefreshCw, SearchCheck } from 'lucide-react'
import { adminApi } from '../../api.js'

const labels = { content: '消息审核', update: 'Telegram 更新', deletion: '消息清理', notification: '通知', verification: '验证完成处理', action: '动作结果未知' }
const queryable = ['banChatMember', 'unbanChatMember', 'restrictChatMember']
const confirmable = ['sendMessage', 'deleteMessage', 'approveChatJoinRequest', 'declineChatJoinRequest']

export default function FailedTasks({ chatId, embedded = false, refreshNonce = 0, onBusyChange }) {
  const [items, setItems] = useState([])
  const [page, setPage] = useState(1)
  const [total, setTotal] = useState(0)
  const [pages, setPages] = useState(1)
  const [busy, setBusy] = useState(false)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')
  const request = useRef(null)
  const guard = useRef(false)

  async function load() {
    request.current?.abort()
    const controller = new AbortController(); request.current = controller
    setLoading(true)
    try {
      const data = await adminApi.failedTasks(chatId, page, controller.signal)
      if (controller.signal.aborted) return
      setItems(data.items || []); setTotal(data.total ?? data.items?.length ?? 0); setPages(data.pages || 1)
      if (page > (data.pages || 1)) setPage(data.pages || 1)
    } finally { if (!controller.signal.aborted) setLoading(false) }
  }
  useEffect(() => { load().catch((err) => { if (err.name !== 'AbortError') setError(err.message) }); return () => request.current?.abort() }, [chatId, page])

  useEffect(() => {
    onBusyChange?.(busy)
    return () => onBusyChange?.(false)
  }, [busy, onBusyChange])

  useEffect(() => {
    if (refreshNonce > 0) run(() => {})
  }, [refreshNonce])

  async function run(operation) {
    if (guard.current) return
    guard.current = true; setBusy(true); setError(''); setNotice('')
    try { await operation(); await load() } catch (err) { setError(err.message) } finally { guard.current = false; setBusy(false) }
  }
  function confirm(item) {
    if (!window.confirm('请先在 Telegram 中核对该动作确已完成。确认后只登记成功结果，不会重新执行。')) return
    let messageId = 0
    if (item.method === 'sendMessage') {
      const value = window.prompt('输入已发送消息的 Telegram 消息 ID，用于后续清理：')
      if (value === null) return
      messageId = Number(value)
      if (!Number.isSafeInteger(messageId) || messageId <= 0) { setError('请输入有效的消息 ID'); return }
    }
    run(() => adminApi.confirmAction(item, messageId))
  }
  function archive(item) {
    run(async () => {
      const data = await adminApi.archiveFailedTasks({ items: [{ kind: item.kind, id: item.id, step_key: item.step_key || '' }] })
      setNotice(data.archived ? '已归档 1 个任务' : '该任务已变化，未归档')
    })
  }
  function archiveAll() {
    if (!window.confirm(`将${chatId ? '本群' : ''}全部 ${total} 个失败或待核对任务归档？归档后不再显示，也不会自动重试或重新发送；结果未知的动作仍保持未知。`)) return
    run(async () => {
      const data = await adminApi.archiveFailedTasks({ all: true, chat_id: Number(chatId) || 0 })
      setNotice(`已归档 ${data.archived} 个任务`)
    })
  }
  function reconcileAll() {
    run(async () => {
      const data = await adminApi.reconcileAllActions(chatId)
      setNotice(`已向 Telegram 核对 ${data.checked} 个封禁/禁言动作，确认完成 ${data.confirmed} 个${data.remaining ? `，仍有 ${data.remaining} 个无法确认` : ''}`)
    })
  }
  const hasQueryable = items.some((item) => item.kind === 'action' && queryable.includes(item.method))
  return <section className={embedded ? 'review-queue review-queue-embedded' : 'review-queue'}>
    {!embedded && <header className="nm-manager-toolbar"><strong>失败与待核对任务 <span className="badge warn">{total}</span></strong><button className="icon-button" title="刷新失败任务" disabled={busy || loading} onClick={() => run(load)}><RefreshCw size={16} /></button></header>}
    {error && <p className="error-text" role="alert">{error}</p>}
    {notice && <p className="muted" role="status">{notice}</p>}
    {!!items.length && <div className="button-row failed-task-tools">
      {hasQueryable && <button className="secondary-button compact" type="button" disabled={busy || loading} onClick={reconcileAll}><SearchCheck size={14} />核对封禁/禁言结果</button>}
      <button className="secondary-button compact" type="button" disabled={busy || loading} onClick={archiveAll}><Archive size={14} />全部归档</button>
    </div>}
    {loading && <p className="muted" role="status">正在加载…</p>}
    {!loading && !items.length && <p className="muted">暂无失败任务</p>}
    {items.map((item) => <article className="question-card nm-question-item" key={`${item.kind}:${item.id}:${item.step_key || ''}`}>
      <strong>{labels[item.kind] || item.kind}</strong><p>{item.last_error || item.method}</p>
      {item.late && <p className="muted">该更新晚于本群已开始处理的更新到达，自动重放可能撤销较新的操作，因此不能重试。请在 Telegram 核对原事件并手动处理后归档。</p>}
      <div className="button-row">
        {item.kind === 'action' ? <>
          {queryable.includes(item.method) && <button className="secondary-button compact" disabled={busy || loading} onClick={() => run(() => adminApi.reconcileAction(item))}>查询核对</button>}
          {confirmable.includes(item.method) && <button className="secondary-button compact" disabled={busy || loading} onClick={() => confirm(item)}>人工确认已完成</button>}
        </> : !item.late && <button className="secondary-button compact" disabled={busy || loading || item.status === 'needs_review' && !['verification', 'notification'].includes(item.kind)} onClick={() => run(() => adminApi.retryFailedTask(item))}><RefreshCw size={14} />{item.status === 'needs_review' ? '核对后恢复' : '重试'}</button>}
        <button className="secondary-button compact" type="button" disabled={busy || loading} onClick={() => archive(item)} title="归档后不再显示，也不会重试或重新发送"><Archive size={14} />归档</button>
      </div>
    </article>)}
    {pages > 1 && <footer className="button-row"><button className="secondary-button compact" disabled={busy || loading || page <= 1} onClick={() => setPage(page - 1)}>上一页</button><span>{page} / {pages} 页 · 共 {total} 条</span><button className="secondary-button compact" disabled={busy || loading || page >= pages} onClick={() => setPage(page + 1)}>下一页</button></footer>}
  </section>
}
