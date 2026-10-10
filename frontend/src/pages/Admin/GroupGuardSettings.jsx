import { Ban, Check, RefreshCw, ShieldAlert, ShieldCheck, Unlock, UserRoundCheck, X } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { adminApi } from '../../api.js'

const modes = [
  {
    value: 'super_admin_only',
    title: '仅超级管理员可拉群',
    description: '其他人拉群后等待审批',
    icon: ShieldCheck
  },
  {
    value: 'deny_all',
    title: '禁止所有人拉群',
    description: 'Bot 加群后立即退出',
    icon: Ban
  },
  {
    value: 'allow_all',
    title: '允许所有人拉群',
    description: '关闭防拉群限制',
    icon: Unlock
  }
]

export default function GroupGuardSettings() {
  const [data, setData] = useState({ mode: 'super_admin_only', requests: [], pending_count: 0, bound_super_admin_count: 0 })
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')

  async function load() {
    setError('')
    setData(await adminApi.groupGuard())
  }

  useEffect(() => {
    load().catch((err) => setError(err.message))
  }, [])

  const pending = useMemo(
    () => (data.requests || []).filter((item) => item.status === 'pending'),
    [data.requests]
  )

  async function chooseMode(mode) {
    if (mode === data.mode || busy) return
    setBusy(`mode:${mode}`)
    setError('')
    try {
      const next = await adminApi.saveGroupGuardMode(mode, data.expected_version)
      setData(next)
    } catch (err) {
      setError(err.message)
    } finally {
      setBusy('')
    }
  }

  async function decide(request, action) {
    if (busy) return
    setBusy(`${action}:${request.id}`)
    setError('')
    try {
      if (action === 'approve') await adminApi.approveGroupGuardRequest(request.id, request.request_version)
      else await adminApi.denyGroupGuardRequest(request.id, request.request_version)
      await load()
    } catch (err) {
      setError(err.message)
    } finally {
      setBusy('')
    }
  }

  return (
    <div className="group-guard-settings">
      {error && <p className="error-text">{error}</p>}
      <section className="group-guard-mode-list" aria-label="防拉群策略">
        {modes.map((mode) => {
          const Icon = mode.icon
          const active = data.mode === mode.value
          return (
            <button
              className={active ? 'group-guard-mode active' : 'group-guard-mode'}
              type="button"
              key={mode.value}
              disabled={!!busy || data.expected_version == null}
              onClick={() => chooseMode(mode.value)}
            >
              <span className="group-guard-mode-icon"><Icon size={17} /></span>
              <span>
                <strong>{mode.title}</strong>
                <small>{mode.description}</small>
              </span>
              {active && <Check size={16} />}
            </button>
          )
        })}
      </section>

      <header className="nm-manager-toolbar group-guard-toolbar">
        <div className="nm-manager-title">
          <span className="nm-manager-mini-icon"><ShieldAlert size={16} /></span>
          <span>
            <h1>待审批群组</h1>
            <small>{pending.length} 条待处理 · {data.bound_super_admin_count || 0} 位超级管理员已绑定 Telegram</small>
          </span>
        </div>
        <button className="icon-button" type="button" onClick={() => load().catch((err) => setError(err.message))} title="刷新">
          <RefreshCw size={17} />
        </button>
      </header>

      <section className="settings-list group-guard-request-list">
        {(data.requests || []).filter((item) => ['pending', 'failed', 'needs_review'].includes(item.leave_status)).map((item) => (
          <article className="question-card nm-question-item" key={`leave:${item.id}`}>
            <strong>{item.group_title || item.chat_id} · {item.leave_status === 'pending' ? '等待退出重试' : '退出需处理'}</strong>
            {item.leave_error && <p className="error-text">{item.leave_error}</p>}
          </article>
        ))}
        {pending.map((request) => (
          <article className="question-card nm-question-item group-guard-request" key={request.id}>
            <header>
              <span className="question-index-icon"><UserRoundCheck size={15} /></span>
              <span className="group-guard-request-title">
                <strong>{request.group_title || request.chat_id}</strong>
                <small>{request.group_username ? `@${request.group_username}` : request.chat_id}</small>
              </span>
              <span className="badge warn">待审批</span>
            </header>
            <div className="group-guard-request-meta">
              <span><small>邀请人</small><strong>{inviterName(request)}</strong></span>
              <span><small>用户 ID</small><strong>{request.inviter_user_id || '未知'}</strong></span>
              <span><small>申请时间</small><strong>{formatTime(request.updated_at || request.created_at)}</strong></span>
            </div>
            <footer>
              <button className="secondary-button compact danger" type="button" disabled={!!busy} onClick={() => decide(request, 'deny')}>
                <X size={15} />拒绝
              </button>
              <button className="primary-button compact" type="button" disabled={!!busy} onClick={() => decide(request, 'approve')}>
                <Check size={15} />通过
              </button>
            </footer>
          </article>
        ))}
        {!pending.length && (
          <section className="nm-empty-state group-guard-empty">
            <div className="nm-empty-icon"><ShieldCheck size={32} /></div>
            <h2>暂无待审批群组</h2>
          </section>
        )}
      </section>
    </div>
  )
}

function inviterName(request) {
  if (request.inviter_username) return `@${request.inviter_username}`
  return request.inviter_display_name || '未知用户'
}

function formatTime(value) {
  if (!value) return '未知'
  const parsed = new Date(String(value).replace(' ', 'T') + 'Z')
  if (Number.isNaN(parsed.getTime())) return String(value)
  return parsed.toLocaleString('zh-CN', { hour12: false })
}
