import { useEffect, useMemo, useRef, useState } from 'react'
import { BrainCircuit, Check, ChevronDown, ChevronLeft, ChevronRight, ClipboardList, Filter, RefreshCw, Search } from 'lucide-react'
import { adminApi } from '../../api.js'

const categories = [
  { key: 'verification', label: '入群验证' },
  { key: 'keyword', label: '关键词检测' },
  { key: 'command', label: '指令使用' },
  { key: 'ai_review', label: 'AI 审查' }
]

const eventOptions = {
  verification: [
    ['join_request', '入群申请'],
    ['verification_link_created', '验证链接'],
    ['mini_app_auth', 'Mini App 鉴权'],
    ['captcha_verify', '人机验证'],
    ['quiz_submit', '答题提交'],
    ['pass_without_questions', '免答题通过'],
    ['cooldown_decline', '冷却拒绝'],
    ['auto_approve', '自动批准'],
    ['manual_approve', '手动通过'],
    ['manual_decline', '手动拒绝'],
    ['all_requirements_completed', '验证完成'],
    ['verification_timeout', '验证超时'],
    ['skip_verify', '跳过验证']
  ],
  keyword: [['keyword_rule_triggered', '关键词触发']],
  command: [['command_used', '指令使用']],
  ai_review: [
    ['ai_review_completed', '审查完成'],
    ['ai_review_failed', '审查失败']
  ]
}

const commandOptions = ['/mute', '/warn', '/ban', '/dban', '/kick', '/unmute', '/unban', '/unwarn', '/report']
const resultOptions = ['success', 'passed', 'failed', 'applied', 'denied', 'disabled', 'invalid', 'protected_admin', 'threshold_action_applied']
const aiResultOptions = [
  ['clean', '正常'],
  ['violation', '违规'],
  ['uncertain', '待复核'],
  ['error', 'AI 不可用']
]
const aiTypeOptions = [
  ['aff', 'AFF'],
  ['ad', '广告'],
  ['csam', '儿童色情'],
  ['fraud', '诈骗'],
  ['money_laundering', '洗钱'],
  ['lottery', '博彩'],
  ['gambling', '赌博']
]
const aiActionOptions = [
  ['temp_mute', '临时禁言'],
  ['perm_mute', '永久禁言'],
  ['kick', '踢出'],
  ['ban', '封禁'],
  ['ban_delete_all', '封禁并删除消息'],
  ['review_hold', '等待人工复核']
]

export default function LogManager({ chatId = 0, group, embedded = false, refreshNonce = 0 }) {
  const [category, setCategory] = useState('verification')
  const [filters, setFilters] = useState(defaultFilters())
  const [openSelect, setOpenSelect] = useState('')
  const [data, setData] = useState({ items: [], page: 1, pages: 1, total: 0 })
  const [error, setError] = useState('')
  const params = useMemo(() => ({
    ...filters,
    category,
    chat_id: chatId || '',
    page: filters.page,
    page_size: 30,
    date_from: dbDate(filters.date_from),
    date_to: dbDate(filters.date_to)
  }), [filters, category, chatId])

  async function load(nextParams = params) {
    setError('')
    try {
      const result = await adminApi.logs(nextParams)
      setData(result)
    } catch (err) {
      setError(err.message)
    }
  }

  useEffect(() => {
    setFilters(defaultFilters())
  }, [category, chatId])

  useEffect(() => {
    load()
  }, [params])

  useEffect(() => {
    if (refreshNonce) load()
  }, [refreshNonce])

  function update(key, value) {
    setFilters((current) => ({ ...current, [key]: value, page: 1 }))
    setOpenSelect('')
  }

  function page(delta) {
    setFilters((current) => ({ ...current, page: Math.max(Number(current.page || 1) + delta, 1) }))
  }

  return (
    <div className={embedded ? 'logs-page logs-embedded' : 'admin-page logs-page'}>
      {!embedded && <header className="nm-manager-toolbar">
        <div className="nm-manager-title">
          <span className="nm-manager-mini-icon"><ClipboardList size={16} /></span>
          <span>
            <h1>日志</h1>
            <small>{group?.title || '当前群'} · 入群验证 / 关键词 / 指令 / AI 审查</small>
          </span>
        </div>
        <button className="nm-toolbar-icon-button icon-button" type="button" onClick={() => load()} title="刷新">
          <RefreshCw size={16} />
        </button>
      </header>}

      <div className="log-category-tabs-wrap">
        <section className="keyword-mode-tabs log-category-tabs">
          {categories.map((item) => (
            <button
              className={category === item.key ? 'keyword-mode-button active' : 'keyword-mode-button'}
              key={item.key}
              type="button"
              onClick={() => {
                setOpenSelect('')
                setCategory(item.key)
              }}
            >
              {item.key === 'ai_review' ? <BrainCircuit size={16} /> : <ClipboardList size={16} />}
              <span>
                <strong>{item.label}</strong>
                <small>{categoryHint(item.key)}</small>
              </span>
            </button>
          ))}
        </section>
      </div>

      <section className="section-band log-filter-band">
        <header className="log-filter-title">
          <Filter size={16} />
          <strong>筛选</strong>
          {(Boolean(filters.date_from || filters.date_to || filters.user_id || filters.result || filters.event_type || filters.keyword_rule_id || filters.action || filters.command || filters.ai_result || filters.ai_risk_type || filters.ai_action)) && (
            <button
              className="secondary-button compact"
              type="button"
              onClick={() => { setFilters(defaultFilters()); setOpenSelect('') }}
              style={{ marginLeft: 'auto' }}
            >
              重置
            </button>
          )}
        </header>
        <div className="log-filter-grid">
          <label>
            <span>开始时间</span>
            <input type="datetime-local" value={filters.date_from} onChange={(event) => update('date_from', event.target.value)} />
          </label>
          <label>
            <span>结束时间</span>
            <input type="datetime-local" value={filters.date_to} onChange={(event) => update('date_to', event.target.value)} />
          </label>
          <label>
            <span>用户 ID</span>
            <input value={filters.user_id} inputMode="numeric" onChange={(event) => update('user_id', event.target.value)} placeholder="触发用户" />
          </label>
          <label>
            <span>结果</span>
            <LogSelect
              name="result"
              open={openSelect === 'result'}
              options={[['', '全部'], ...(category === 'ai_review' ? aiResultOptions : resultOptions.map((item) => [item, item]))]}
              value={filters.result}
              onToggle={() => setOpenSelect(openSelect === 'result' ? '' : 'result')}
              onChange={(value) => update('result', value)}
            />
          </label>
          <label>
            <span>事件类型</span>
            <LogSelect
              name="event_type"
              open={openSelect === 'event_type'}
              options={[['', '全部'], ...(eventOptions[category] || [])]}
              value={filters.event_type}
              onToggle={() => setOpenSelect(openSelect === 'event_type' ? '' : 'event_type')}
              onChange={(value) => update('event_type', value)}
            />
          </label>
          {category === 'keyword' && (
            <>
              <label>
                <span>规则 ID</span>
                <input value={filters.keyword_rule_id} inputMode="numeric" onChange={(event) => update('keyword_rule_id', event.target.value)} placeholder="关键词规则 ID" />
              </label>
              <label>
                <span>处罚动作</span>
                <input value={filters.action} onChange={(event) => update('action', event.target.value)} placeholder="temp_mute / ban" />
              </label>
            </>
          )}
          {category === 'command' && (
            <>
              <label>
                <span>指令</span>
                <LogSelect
                  name="command"
                  open={openSelect === 'command'}
                  options={[['', '全部'], ...commandOptions.map((item) => [item, item])]}
                  value={filters.command}
                  onToggle={() => setOpenSelect(openSelect === 'command' ? '' : 'command')}
                  onChange={(value) => update('command', value)}
                />
              </label>
              <label>
                <span>目标用户</span>
                <input value={filters.target_user_id} inputMode="numeric" onChange={(event) => update('target_user_id', event.target.value)} placeholder="被操作用户 ID" />
              </label>
            </>
          )}
          {category === 'ai_review' && (
            <>
              <label>
                <span>识别类型</span>
                <LogSelect
                  name="ai_type_key"
                  open={openSelect === 'ai_type_key'}
                  options={[['', '全部'], ...aiTypeOptions]}
                  value={filters.ai_type_key}
                  onToggle={() => setOpenSelect(openSelect === 'ai_type_key' ? '' : 'ai_type_key')}
                  onChange={(value) => update('ai_type_key', value)}
                />
              </label>
              <label>
                <span>最低置信度</span>
                <input type="number" min="0" max="1" step="0.05" value={filters.confidence_min} onChange={(event) => update('confidence_min', event.target.value)} placeholder="0.00 - 1.00" />
              </label>
              <label>
                <span>处置动作</span>
                <LogSelect
                  name="action"
                  open={openSelect === 'action'}
                  options={[['', '全部'], ...aiActionOptions]}
                  value={filters.action}
                  onToggle={() => setOpenSelect(openSelect === 'action' ? '' : 'action')}
                  onChange={(value) => update('action', value)}
                />
              </label>
            </>
          )}
          <label className="log-filter-search">
            <span>搜索</span>
            <div className="log-search-input">
              <Search size={15} />
              <input value={filters.q} onChange={(event) => update('q', event.target.value)} placeholder="昵称、原因、消息、详情" />
            </div>
          </label>
        </div>
      </section>

      {error && <p className="error-text">{error}</p>}

      <section className="log-list">
        {!data.items?.length && <p className="muted">暂无日志</p>}
        {(data.items || []).map((item) => <LogItem item={item} key={item.id} />)}
        {Number(data.pages || 1) > 1 && (
          <footer className="log-pager">
            <button className="secondary-button" type="button" onClick={() => page(-1)} disabled={Number(data.page || 1) <= 1}>
              <ChevronLeft size={16} />上一页
            </button>
            <span>第 {data.page || 1} / {data.pages || 1} 页 · 共 {data.total || 0} 条</span>
            <button className="secondary-button" type="button" onClick={() => page(1)} disabled={Number(data.page || 1) >= Number(data.pages || 1)}>
              下一页<ChevronRight size={16} />
            </button>
          </footer>
        )}
      </section>
    </div>
  )
}

function LogSelect({ options, value, open, onToggle, onChange }) {
  const rootRef = useRef(null)
  const active = options.find(([optionValue]) => optionValue === value)

  useEffect(() => {
    if (!open) return undefined
    function closeOutside(event) {
      if (!rootRef.current?.contains(event.target)) onToggle()
    }
    function closeOnEscape(event) {
      if (event.key === 'Escape') onToggle()
    }
    document.addEventListener('pointerdown', closeOutside)
    document.addEventListener('keydown', closeOnEscape)
    return () => {
      document.removeEventListener('pointerdown', closeOutside)
      document.removeEventListener('keydown', closeOnEscape)
    }
  }, [open, onToggle])

  return (
    <div className={open ? 'log-select open' : 'log-select'} ref={rootRef}>
      <button
        className="log-select-button"
        type="button"
        aria-expanded={open}
        aria-haspopup="listbox"
        onClick={onToggle}
      >
        <span>{active?.[1] || '全部'}</span>
        <ChevronDown size={15} />
      </button>
      {open && (
        <div className="log-select-menu" role="listbox">
          {options.map(([optionValue, label]) => {
            const selected = optionValue === value
            return (
              <button
                className={selected ? 'log-select-option active' : 'log-select-option'}
                key={optionValue || 'all'}
                type="button"
                role="option"
                aria-selected={selected}
                onClick={() => onChange(optionValue)}
              >
                <span>{label}</span>
                {selected && <Check size={14} />}
              </button>
            )
          })}
        </div>
      )}
    </div>
  )
}

function LogItem({ item }) {
  const details = item.details || {}
  return (
    <article className="log-card">
      <header>
        <div>
          <strong>{eventLabel(item)}</strong>
          <small>{item.created_at} · {item.chat_id || '-'}</small>
        </div>
        <span className={resultBadgeClass(item.result)}>{item.result || 'unknown'}</span>
      </header>
      <div className="log-chip-row">
        {item.user_id && <span className="answer-chip">用户 {item.user_id}</span>}
        {item.actor_user_id && <span className="answer-chip">操作者 {item.actor_user_id}</span>}
        {item.target_user_id && <span className="answer-chip">目标 {item.target_user_id}</span>}
        {item.command && <span className="answer-chip">{item.command}</span>}
        {item.keyword_pattern && item.category !== 'ai_review' && <span className="answer-chip">规则 {item.keyword_pattern}</span>}
        {item.action && <span className="answer-chip">{item.action}</span>}
        {item.category === 'ai_review' && details.type_label && <span className="answer-chip active">{details.type_label}</span>}
        {item.category === 'ai_review' && <span className="answer-chip">置信度 {formatConfidence(details.confidence)}</span>}
        {item.category === 'ai_review' && details.model_name && <span className="answer-chip">模型 {details.model_name}</span>}
      </div>
      {item.reason && <p className="log-message-text">{item.reason}</p>}
      {item.message_text && <p className="log-message-text">{item.message_text}</p>}
      {!!Object.keys(details).length && (
        <div className="log-details">
          {Object.entries(details).slice(0, 8).map(([key, value]) => (
            <span className="log-detail-pill" key={key}>
              <strong>{key}</strong>
              <em>{formatDetail(value)}</em>
            </span>
          ))}
        </div>
      )}
    </article>
  )
}

function defaultFilters() {
  return {
    date_from: '',
    date_to: '',
    user_id: '',
    target_user_id: '',
    event_type: '',
    command: '',
    action: '',
    result: '',
    keyword_rule_id: '',
    ai_type_key: '',
    confidence_min: '',
    q: '',
    page: 1
  }
}

function dbDate(value) {
  if (!value) return ''
  return value.length === 16 ? `${value.replace('T', ' ')}:00` : value.replace('T', ' ')
}

function eventLabel(item) {
  const found = (eventOptions[item.category] || []).find(([value]) => value === item.event_type)
  return found?.[1] || item.event_type || item.category
}

function categoryHint(key) {
  return {
    verification: '申请、验证、答题、审批',
    keyword: '关键词规则命中记录',
    command: '群内管理指令使用',
    ai_review: '识别结果、类型与处置'
  }[key]
}

function resultBadgeClass(value) {
  if (['success', 'passed', 'applied', 'approved', 'threshold_action_applied', 'clean'].includes(value)) return 'badge pass'
  if (['failed', 'error', 'violation'].includes(value)) return 'badge fail'
  return 'badge'
}

function formatDetail(value) {
  if (value === null || value === undefined) return '-'
  if (typeof value === 'object') return JSON.stringify(value)
  return String(value)
}

function formatConfidence(value) {
  const confidence = Number(value || 0)
  return `${Math.round(confidence * 100)}%`
}
