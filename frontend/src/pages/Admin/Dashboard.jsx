import { useEffect, useState } from 'react'
import {
  Ban,
  BarChart3,
  BrainCircuit,
  Check,
  CircleCheck,
  RefreshCw,
  SearchCheck,
  ShieldAlert,
  ShieldCheck,
  TimerOff,
  UserRoundX,
  VolumeX,
  X
} from 'lucide-react'
import { adminApi } from '../../api.js'

const moderationMetrics = [
  { key: 'banned', label: '已封禁', description: '封禁及封禁删除', icon: Ban },
  { key: 'kicked', label: '已踢出', description: '指令与举报处置', icon: UserRoundX },
  { key: 'perm_mute', label: '永久禁言', description: '无限期限制发言', icon: VolumeX },
  { key: 'temp_mute', label: '临时禁言', description: '有期限限制发言', icon: TimerOff }
]

const aiReviewMetrics = [
  { key: 'clean', label: '正常', description: '未发现违规内容', icon: CircleCheck },
  { key: 'violation', label: '违规', description: '已执行自动处置', icon: ShieldAlert },
  { key: 'uncertain', label: '待复核', description: '保留消息，等待管理复核', icon: SearchCheck },
  { key: 'error', label: '审查错误', description: '模型或接口异常', icon: X }
]

export default function Dashboard({ chatId = 0, group }) {
  const [section, setSection] = useState('verification')
  const [selectedMetric, setSelectedMetric] = useState('banned')
  const [selectedAiStatus, setSelectedAiStatus] = useState('violation')
  const [stats, setStats] = useState(null)
  const [pending, setPending] = useState([])
  const [reviews, setReviews] = useState([])
  const [tasks, setTasks] = useState([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  async function load() {
    setError('')
    try {
      const [statsData, pendingData, reviewData, taskData] = await Promise.all([
        adminApi.stats(chatId),
        adminApi.pending(),
        adminApi.reviews(chatId), adminApi.failedTasks(chatId)
      ])
      setStats(statsData)
      setPending(pendingData.items || [])
      setReviews(reviewData.items || [])
      setTasks(taskData.items || [])
    } catch (err) {
      setError(err.message)
    }
  }

  useEffect(() => {
    load()
  }, [chatId])

  async function approve(item) {
    await act(async () => { await adminApi.approve(item.user_id, item.chat_id, item.token); setPending((items) => items.filter((row) => row.token !== item.token)) })
  }

  async function decline(item) {
    await act(async () => { await adminApi.decline(item.user_id, item.chat_id, item.token); setPending((items) => items.filter((row) => row.token !== item.token)) })
  }

  async function act(operation) {
    if (busy) return
    setBusy(true); setError('')
    try { await operation() } catch (err) { setError(err.message) } finally { setBusy(false) }
  }

  async function recoverTask(item) {
    await act(async () => { await (item.kind === 'action' ? adminApi.reconcileAction(item) : adminApi.retryFailedTask(item)); await load() })
  }

  async function resolveReview(item, status) {
    try {
      await adminApi.resolveReview(item.id, status, status === 'rejected' ? '管理员驳回' : '管理员确认')
      setReviews((items) => items.filter((row) => row.id !== item.id))
    } catch (err) { setError(err.message) }
  }

  const currentChatId = Number(chatId)
  const visiblePending = currentChatId === 0
    ? pending
    : pending.filter((item) => Number(item.chat_id) === currentChatId)
  const verificationTotals = stats?.totals || {}
  const verificationRecent = stats?.recent || []
  const moderationTotals = stats?.moderation?.totals || {}
  const moderationRecent = stats?.moderation?.recent?.[selectedMetric] || []
  const selectedMetricMeta = moderationMetrics.find((item) => item.key === selectedMetric) || moderationMetrics[0]
  const aiReview = stats?.ai_review || {}
  const aiRecent = aiReview.recent?.[selectedAiStatus] || []
  const selectedAiMeta = aiReviewMetrics.find((item) => item.key === selectedAiStatus) || aiReviewMetrics[1]

  return (
    <div className="admin-page dashboard-page">
      <p className="nm-section-description">统计范围：{stats?.date_from ? new Date(stats.date_from).toLocaleDateString('zh-CN') : '最近 7 天'} 至 {stats?.date_to ? new Date(stats.date_to).toLocaleDateString('zh-CN') : '现在'}</p>
      {!!reviews.length && <section className="review-queue"><header><strong>AI 待复核</strong><span className="badge warn">{reviews.length}</span></header>{reviews.slice(0,8).map((item) => <article className="question-card nm-question-item" key={item.id}><p>{item.evidence}</p><footer><button className="secondary-button compact" type="button" onClick={() => resolveReview(item,'rejected')}>保留</button><button className="primary-button compact" type="button" onClick={() => resolveReview(item,'resolved')}>标记已处理</button></footer></article>)}</section>}
      {!!tasks.length && <section className="review-queue"><header><strong>失败与待核对任务</strong><span className="badge warn">{tasks.length}</span></header>{tasks.slice(0,10).map((item) => <article className="question-card nm-question-item" key={`${item.kind}:${item.id}:${item.step_key || ''}`}><strong>{({ content: '消息审核', update: 'Telegram 更新', deletion: '消息清理', notification: '通知', action: '动作结果未知' })[item.kind]}</strong><p>{item.last_error || item.method}</p><button className="secondary-button compact" disabled={busy || item.status === 'needs_review'} onClick={() => recoverTask(item)}><RefreshCw size={14} />{item.kind === 'action' ? '查询核对' : '重试'}</button></article>)}</section>}
      <header className="nm-manager-toolbar">
        <div className="nm-manager-title">
          <span className="nm-manager-mini-icon"><BarChart3 size={16} /></span>
          <span>
            <h1>数据统计</h1>
            <small>{group?.title || '全部群组'} · {sectionLabel(section)}</small>
          </span>
        </div>
        <button className="icon-button nm-toolbar-icon-button" onClick={load} title="刷新"><RefreshCw size={18} /></button>
      </header>
      {error && <p className="error-text">{error}</p>}

      <nav className="dashboard-section-tabs" aria-label="数据分类">
        <button className={section === 'verification' ? 'active' : ''} type="button" onClick={() => setSection('verification')}>
          <ShieldCheck size={17} />
          <span><strong>入群验证</strong><small>申请、通过与失败</small></span>
        </button>
        <button className={section === 'moderation' ? 'active' : ''} type="button" onClick={() => setSection('moderation')}>
          <Ban size={17} />
          <span><strong>群管数据</strong><small>封禁、踢出与禁言</small></span>
        </button>
        <button className={section === 'ai_review' ? 'active' : ''} type="button" onClick={() => setSection('ai_review')}>
          <BrainCircuit size={17} />
          <span><strong>AI 审查</strong><small>识别、置信度与处置</small></span>
        </button>
      </nav>

      {section === 'verification' ? (
        <VerificationPanel
          totals={verificationTotals}
          pending={visiblePending}
          recent={verificationRecent}
          onApprove={approve}
          onDecline={decline}
        />
      ) : section === 'moderation' ? (
        <ModerationPanel
          totals={moderationTotals}
          recent={moderationRecent}
          selected={selectedMetric}
          selectedMeta={selectedMetricMeta}
          onSelect={setSelectedMetric}
        />
      ) : (
        <AiReviewPanel
          data={aiReview}
          recent={aiRecent}
          selected={selectedAiStatus}
          selectedMeta={selectedAiMeta}
          onSelect={setSelectedAiStatus}
        />
      )}
    </div>
  )
}

function AiReviewPanel({ data, recent, selected, selectedMeta, onSelect }) {
  const SelectedIcon = selectedMeta.icon
  const totals = data.totals || {}
  const typeRows = data.types || []
  return (
    <div className="dashboard-panel-view ai-review-panel">
      <section className="ai-review-summary">
        <span><small>总审查</small><strong>{totals.total || 0}</strong></span>
        <span><small>风险平均置信度</small><strong>{formatPercent(data.average_confidence)}</strong></span>
      </section>
      <div className="moderation-stat-grid ai-review-stat-grid">
        {aiReviewMetrics.map((metric) => (
          <ModerationStat
            metric={metric}
            value={totals[metric.key] || 0}
            active={selected === metric.key}
            onClick={() => onSelect(metric.key)}
            key={metric.key}
          />
        ))}
      </div>
      {!!typeRows.length && (
        <section className="ai-type-distribution">
          <strong>风险类型分布</strong>
          <div>
            {typeRows.map((item) => (
              <span className="answer-chip" key={item.type_key}>{item.type_label || item.type_key} {item.total}</span>
            ))}
          </div>
        </section>
      )}
      <section className="section-band moderation-recent-band">
        <header className="moderation-recent-header">
          <span className="moderation-recent-icon"><SelectedIcon size={17} /></span>
          <span>
            <h2>最近{selectedMeta.label}记录</h2>
            <small>{recent.length} 条最近审查</small>
          </span>
        </header>
        <div className="table-list">
          {recent.map((item) => (
            <div className="table-row ai-review-record-row" key={item.id}>
              <div>
                <strong>{item.username ? `@${item.username}` : item.first_name || item.user_id || '未知用户'}</strong>
                <small>{item.group_title || item.chat_id} · {item.created_at}</small>
                {item.message_text && <p>{item.message_text}</p>}
                <div className="ai-review-record-meta">
                  {item.details?.type_label && <span>{item.details.type_label}</span>}
                  <span>置信度 {formatPercent(item.details?.confidence)}</span>
                  {item.details?.model_name && <span>{item.details.model_name}</span>}
                  {item.action && <span>{item.action}</span>}
                </div>
              </div>
              <span className={item.result === 'clean' ? 'badge pass' : item.result === 'error' ? 'badge fail' : 'badge'}>{selectedMeta.label}</span>
            </div>
          ))}
          {!recent.length && <p className="muted">当前范围暂无{selectedMeta.label}记录</p>}
        </div>
      </section>
    </div>
  )
}

function VerificationPanel({ totals, pending, recent, onApprove, onDecline }) {
  return (
    <div className="dashboard-panel-view">
      <div className="stat-grid dashboard-verification-stats">
        <Stat label="总验证" value={totals.attempts || 0} />
        <Stat label="已通过" value={totals.passed || 0} />
        <Stat label="未通过" value={totals.failed || 0} />
      </div>
      <section className="section-band">
        <h2>待审申请</h2>
        <div className="table-list">
          {pending.map((item) => (
            <div className="table-row" key={item.token}>
              <div>
                <strong>{item.username ? `@${item.username}` : item.first_name || item.user_id}</strong>
                <small>{item.group_title || item.chat_id} · {modeLabel(item.verification_mode)} · 申请时间 {item.created_at} · 剩余 {Math.ceil(item.remaining_seconds / 60)} 分钟</small>
              </div>
              <div className="row-actions">
                <button className="primary-button compact" onClick={() => onApprove(item)}><Check size={16} />直接通过</button>
                <button className="secondary-button compact" onClick={() => onDecline(item)}><X size={16} />拒绝</button>
              </div>
            </div>
          ))}
          {!pending.length && <p className="muted">当前范围暂无待审申请</p>}
        </div>
      </section>
      <section className="section-band">
        <h2>最近验证</h2>
        <div className="table-list">
          {recent.map((item, index) => (
            <div className="table-row" key={`${item.user_id}-${item.created_at}-${index}`}>
              <div>
                <strong>{item.username ? `@${item.username}` : item.first_name || item.user_id}</strong>
                <small>{item.group_title || item.chat_id} · {item.created_at}</small>
              </div>
              <span className={item.passed ? 'badge pass' : 'badge fail'}>{item.correct}/{item.total}</span>
            </div>
          ))}
          {!recent.length && <p className="muted">当前范围暂无验证记录</p>}
        </div>
      </section>
    </div>
  )
}

function ModerationPanel({ totals, recent, selected, selectedMeta, onSelect }) {
  const SelectedIcon = selectedMeta.icon
  return (
    <div className="dashboard-panel-view">
      <div className="moderation-stat-grid">
        {moderationMetrics.map((metric) => (
          <ModerationStat
            metric={metric}
            value={totals[metric.key] || 0}
            active={selected === metric.key}
            onClick={() => onSelect(metric.key)}
            key={metric.key}
          />
        ))}
      </div>
      <section className="section-band moderation-recent-band">
        <header className="moderation-recent-header">
          <span className="moderation-recent-icon"><SelectedIcon size={17} /></span>
          <span>
            <h2>最近{selectedMeta.label}记录</h2>
            <small>{recent.length} 条最近操作</small>
          </span>
        </header>
        <div className="table-list">
          {recent.map((item) => (
            <div className="table-row moderation-record-row" key={item.id}>
              <div>
                <strong>{targetLabel(item.target_user_id)}</strong>
                <small>
                  {item.group_title || item.chat_id} · 操作者 {actorLabel(item)} · {item.created_at}
                </small>
                {item.reason && <small className="moderation-record-reason">原因：{item.reason}</small>}
              </div>
              <span className="badge moderation-action-badge">{commandLabel(item)}</span>
            </div>
          ))}
          {!recent.length && <p className="muted">当前范围暂无{selectedMeta.label}记录</p>}
        </div>
      </section>
    </div>
  )
}

function ModerationStat({ metric, value, active, onClick }) {
  const Icon = metric.icon
  return (
    <button className={active ? `moderation-stat active ${metric.key}` : `moderation-stat ${metric.key}`} type="button" onClick={onClick}>
      <span className="moderation-stat-icon"><Icon size={19} /></span>
      <span className="moderation-stat-copy">
        <small>{metric.label}</small>
        <strong>{value}</strong>
        <em>{metric.description}</em>
      </span>
    </button>
  )
}

function Stat({ label, value }) {
  return <div className="stat-card"><span>{label}</span><strong>{value}</strong></div>
}

function modeLabel(mode) {
  return {
    full_quiz: '答题',
    notice_turnstile: '须知+人机',
    turnstile_only: '人机',
    auto_approve: '自动'
  }[mode] || mode || '未知'
}

function targetLabel(userId) {
  return userId ? `用户 ${userId}` : '未知用户'
}

function actorLabel(item) {
  if (item.username) return `@${item.username}`
  return item.first_name || item.actor_user_id || item.user_id || '未知'
}

function commandLabel(item) {
  const labels = {
    '/ban': '封禁',
    '/dban': '封禁并删消息',
    '/kick': '踢出',
    '/mute': item.action === 'perm_mute' ? '永久禁言' : '临时禁言',
    '/warn': '警告处罚'
  }
  if (item.event_type === 'report_action_clicked') return '举报处置'
  return labels[item.command] || item.command || item.action || '群管操作'
}

function sectionLabel(section) {
  return {
    verification: '入群验证',
    moderation: '群管数据',
    ai_review: 'AI 审查'
  }[section] || '数据统计'
}

function formatPercent(value) {
  return `${Math.round(Number(value || 0) * 100)}%`
}
