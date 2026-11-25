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
  TriangleAlert,
  UserRoundX,
  VolumeX,
  X
} from 'lucide-react'
import { adminApi } from '../../api.js'
import ReviewQueue from './ReviewQueue.jsx'
import FailedTasks from './FailedTasks.jsx'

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

export default function Dashboard({ chatId = 0, group, currentUser }) {
  const [section, setSection] = useState('verification')
  const [selectedMetric, setSelectedMetric] = useState('banned')
  const [selectedAiStatus, setSelectedAiStatus] = useState('violation')
  const [reviewRefreshNonce, setReviewRefreshNonce] = useState(0)
  const [reviewLocked, setReviewLocked] = useState(false)
  const [taskRefreshNonce, setTaskRefreshNonce] = useState(0)
  const [taskLocked, setTaskLocked] = useState(false)
  const [stats, setStats] = useState(null)
  const [pending, setPending] = useState([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  async function load() {
    setError('')
    try {
      const [statsData, pendingData] = await Promise.all([
        adminApi.stats(chatId),
        adminApi.pending()
      ])
      setStats(statsData)
      setPending(pendingData.items || [])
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
  const sectionLocked = (section === 'reviews' && reviewLocked) || (section === 'failed_tasks' && taskLocked)

  return (
    <div className="admin-page dashboard-page">
      <p className="nm-section-description">统计范围：{stats?.date_from ? new Date(stats.date_from).toLocaleDateString('zh-CN') : '最近 7 天'} 至 {stats?.date_to ? new Date(stats.date_to).toLocaleDateString('zh-CN') : '现在'}</p>
      <header className="nm-manager-toolbar">
        <div className="nm-manager-title">
          <span className="nm-manager-mini-icon"><BarChart3 size={16} /></span>
          <span>
            <h1>数据统计</h1>
            <small>{group?.title || '全部群组'} · {sectionLabel(section)}</small>
          </span>
        </div>
        <button
          className="icon-button nm-toolbar-icon-button"
          disabled={sectionLocked}
          onClick={() => {
            if (section === 'reviews') setReviewRefreshNonce((value) => value + 1)
            else if (section === 'failed_tasks') setTaskRefreshNonce((value) => value + 1)
            else load()
          }}
          title={section === 'reviews' ? '刷新工单' : section === 'failed_tasks' ? '刷新失败任务' : '刷新'}
        >
          <RefreshCw size={18} />
        </button>
      </header>
      {error && <p className="error-text">{error}</p>}

      <nav className="dashboard-section-tabs" aria-label="数据分类">
        <button className={section === 'verification' ? 'active' : ''} type="button" disabled={sectionLocked && section !== 'verification'} onClick={() => setSection('verification')}>
          <ShieldCheck size={17} />
          <strong>入群验证</strong>
        </button>
        <button className={section === 'moderation' ? 'active' : ''} type="button" disabled={sectionLocked && section !== 'moderation'} onClick={() => setSection('moderation')}>
          <Ban size={17} />
          <strong>群管数据</strong>
        </button>
        <button className={section === 'ai_review' ? 'active' : ''} type="button" disabled={sectionLocked && section !== 'ai_review'} onClick={() => setSection('ai_review')}>
          <BrainCircuit size={17} />
          <strong>AI 审查</strong>
        </button>
        <button className={section === 'reviews' ? 'active' : ''} type="button" disabled={sectionLocked && section !== 'reviews'} onClick={() => setSection('reviews')}>
          <ShieldAlert size={17} />
          <strong>复核申诉</strong>
        </button>
        <button className={section === 'failed_tasks' ? 'active' : ''} type="button" disabled={sectionLocked && section !== 'failed_tasks'} onClick={() => setSection('failed_tasks')}>
          <TriangleAlert size={17} />
          <strong>失败任务</strong>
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
      ) : section === 'ai_review' ? (
        <AiReviewPanel
          data={aiReview}
          recent={aiRecent}
          selected={selectedAiStatus}
          selectedMeta={selectedAiMeta}
          onSelect={setSelectedAiStatus}
        />
      ) : section === 'reviews' ? (
        <ReviewQueue
          key={`reviews:${chatId}`}
          chatId={chatId}
          currentUser={currentUser}
          embedded
          refreshNonce={reviewRefreshNonce}
          onEditingChange={setReviewLocked}
        />
      ) : (
        <FailedTasks
          key={`tasks:${chatId}`}
          chatId={chatId}
          embedded
          refreshNonce={taskRefreshNonce}
          onBusyChange={setTaskLocked}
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
    ai_review: 'AI 审查',
    reviews: '复核、举报与申诉',
    failed_tasks: '失败与待核对任务'
  }[section] || '数据统计'
}

function formatPercent(value) {
  return `${Math.round(Number(value || 0) * 100)}%`
}
