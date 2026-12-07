import { useEffect, useState } from 'react'
import { Ban, Clock3, Code2, Link, MessageSquareReply, Plus, Power, Regex, ShieldAlert, Trash2, UserCog, WholeWord, X } from 'lucide-react'
import { adminApi } from '../../api.js'
import { ChoiceRow } from './SettingSheet.jsx'
import { DialogBackdrop, DialogPresence } from './DialogPresence.jsx'

const defaultDetectionReply = `已处理用户 {username}
ID: {user_id}
处理：{action}
原因：触发关键词检测`

const blankDetection = {
  pattern: '',
  match_type: 'keyword',
  match_mode: 'fuzzy',
  action: 'temp_mute',
  duration_minutes: 10,
  reply_text: defaultDetectionReply,
  delete_message: 1,
  ai_enabled: 0,
  ignore_admins: 1,
  active: 1,
  priority: 0,
  topic_id: 0
}

const blankReply = {
  pattern: '',
  match_type: 'keyword',
  match_mode: 'fuzzy',
  parse_mode: 'HTML',
  reply_text: '',
  buttons: [],
  ai_enabled: 0,
  ignore_admins: 1,
  active: 1,
  priority: 0,
  cooldown_seconds: 0,
  topic_id: 0
}

const matchTypes = [
  { value: 'keyword', label: '关键词' },
  { value: 'regex', label: '正则' }
]

const matchModes = [
  { value: 'fuzzy', label: '模糊匹配' },
  { value: 'exact', label: '精准匹配' }
]

const actions = [
  { value: 'warn', label: '只警告' },
  { value: 'temp_mute', label: '临时禁言' },
  { value: 'kick', label: '踢出' },
  { value: 'perm_mute', label: '永久禁言' },
  { value: 'ban', label: '踢出 + Ban' }
]

const parseModes = [
  { value: 'HTML', label: 'HTML' },
  { value: 'MarkdownV2', label: 'MarkdownV2' },
  { value: 'Markdown', label: 'Markdown' }
]

const keywordSections = [
  { value: 'detect', label: '关键词检测', description: '命中后删除、处罚或回复', icon: ShieldAlert },
  { value: 'reply', label: '关键词回复', description: '命中后自动回复', icon: MessageSquareReply }
]

export default function KeywordManager({ chatId = 0, group }) {
  const [section, setSection] = useState('detect')
  const [rules, setRules] = useState([])
  const [replies, setReplies] = useState([])
  const [form, setForm] = useState(blankDetection)
  const [editing, setEditing] = useState(null)
  const [showCreator, setShowCreator] = useState(false)
  const [error, setError] = useState('')

  async function load() {
    const [rulesData, repliesData] = await Promise.all([
      adminApi.keywordRules(chatId),
      adminApi.keywordReplies(chatId)
    ])
    setRules(rulesData.items || [])
    setReplies(repliesData.items || [])
  }

  useEffect(() => {
    load().catch((err) => setError(err.message))
  }, [chatId])

  useEffect(() => {
    if (!showCreator) return
    function handleKeyDown(event) {
      if (event.key === 'Escape') setShowCreator(false)
    }
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [showCreator])

  function openCreator(item = null, targetSection = section) {
    setError('')
    setSection(targetSection)
    setEditing(item)
    setForm(item ? normalizeForm(item, targetSection) : targetSection === 'reply' ? blankReply : blankDetection)
    setShowCreator(true)
  }

  function update(key, value) {
    setForm((prev) => ({ ...prev, [key]: value }))
  }

  function updateMatchType(value) {
    setForm((prev) => ({
      ...prev,
      match_type: value,
      match_mode: value === 'regex' ? 'fuzzy' : prev.match_mode || 'fuzzy'
    }))
  }

  function updateButton(index, key, value) {
    setForm((prev) => ({
      ...prev,
      buttons: (prev.buttons || []).map((button, buttonIndex) => (
        buttonIndex === index ? { ...button, [key]: value } : button
      ))
    }))
  }

  function addButton() {
    setForm((prev) => ({
      ...prev,
      buttons: [...(prev.buttons || []), { text: '', url: '' }]
    }))
  }

  function removeButton(index) {
    setForm((prev) => ({
      ...prev,
      buttons: (prev.buttons || []).filter((_, buttonIndex) => buttonIndex !== index)
    }))
  }

  async function save(event) {
    event.preventDefault()
    if (!form.pattern.trim()) {
      setError('请填写关键词或正则表达式')
      return
    }
    if (section === 'reply' && !form.reply_text.trim()) {
      setError('请填写回复内容')
      return
    }

    const payload = section === 'reply' ? replyPayload(form, chatId) : detectionPayload(form, chatId)
    if (editing) payload.expected_version = editing.version
    try {
    if (editing) {
      if (section === 'reply') await adminApi.updateKeywordReply(editing.id, payload)
      else await adminApi.updateKeywordRule(editing.id, payload)
    } else if (section === 'reply') {
      await adminApi.createKeywordReply(payload)
    } else {
      await adminApi.createKeywordRule(payload)
    }
    setShowCreator(false)
    setEditing(null)
    setForm(section === 'reply' ? blankReply : blankDetection)
    await load()
    } catch (err) { setError(err.message) }
  }

  async function remove(id, targetSection = section) {
    if (!window.confirm('删除这条关键词规则？')) return
    try {
    if (targetSection === 'reply') await adminApi.deleteKeywordReply(id)
    else await adminApi.deleteKeywordRule(id)
    await load()
    } catch (err) { setError(err.message) }
  }

  async function toggle(id, targetSection = section) {
    try {
    if (targetSection === 'reply') await adminApi.toggleKeywordReply(id)
    else await adminApi.toggleKeywordRule(id)
    await load()
    } catch (err) { setError(err.message) }
  }

  const activeItems = section === 'reply' ? replies : rules
  const activeMeta = keywordSections.find((item) => item.value === section)
  const ActiveIcon = activeMeta?.icon || ShieldAlert

  return (
    <div className="admin-page keyword-page">
      <section className="keyword-mode-tabs">
        {keywordSections.map((item) => {
          const Icon = item.icon
          return (
            <button
              className={section === item.value ? 'keyword-mode-button active' : 'keyword-mode-button'}
              key={item.value}
              type="button"
              onClick={() => setSection(item.value)}
            >
              <span className="nm-manager-mini-icon"><Icon size={16} /></span>
              <span>
                <strong>{item.label}</strong>
                <small>{item.description}</small>
              </span>
            </button>
          )
        })}
      </section>

      <header className="page-header nm-manager-toolbar">
        <div className="nm-manager-title">
          <span className="nm-manager-mini-icon"><ActiveIcon size={16} /></span>
          <span>
            <h1>{activeMeta?.label}</h1>
            <small>{activeItems.length} 条规则</small>
          </span>
        </div>
        <button className="primary-button compact nm-manager-add" onClick={() => openCreator(null, section)}>
          <Plus size={16} />{section === 'reply' ? '新增回复' : '新增规则'}
        </button>
      </header>
      {error && <p className="error-text">{error}</p>}
      <div className="manager-layout single-column">
        <section className="settings-list">
          <div className="feature-intro compact-intro">
            <div className="feature-icon"><ActiveIcon size={30} /></div>
            <h1>{group?.title || '默认题库'}</h1>
            <p>{section === 'reply' ? `${replies.length} 条回复规则` : `${rules.length} 条检测规则`}</p>
          </div>
          {section === 'reply'
            ? replies.map((item) => (
                <ReplyCard
                  item={item}
                  key={item.id}
                  onEdit={() => openCreator(item, 'reply')}
                  onToggle={() => toggle(item.id, 'reply')}
                  onRemove={() => remove(item.id, 'reply')}
                />
              ))
            : rules.map((item) => (
                <DetectionCard
                  item={item}
                  key={item.id}
                  onEdit={() => openCreator(item, 'detect')}
                  onToggle={() => toggle(item.id, 'detect')}
                  onRemove={() => remove(item.id, 'detect')}
                />
              ))}
          {!activeItems.length && (
            <section className="nm-empty-state">
              <div className="nm-empty-icon"><ActiveIcon size={34} /></div>
              <h2>{section === 'reply' ? '暂无回复规则' : '暂无检测规则'}</h2>
              <p>{group?.title || '当前群'} 还没有{section === 'reply' ? '关键词回复' : '关键词检测'}规则。</p>
              <button className="primary-button compact" onClick={() => openCreator(null, section)}>
                <Plus size={16} />{section === 'reply' ? '新增回复' : '新增规则'}
              </button>
            </section>
          )}
        </section>
      </div>
      <DialogPresence open={showCreator}>{showCreator && (
        <KeywordEditor
          chatId={chatId}
          section={section}
          editing={editing}
          form={form}
          onClose={() => setShowCreator(false)}
          onSave={save}
          onUpdate={update}
          onUpdateMatchType={updateMatchType}
          onAddButton={addButton}
          onUpdateButton={updateButton}
          onRemoveButton={removeButton}
        />
      )}</DialogPresence>
    </div>
  )
}

function KeywordEditor({
  chatId,
  section,
  editing,
  form,
  onClose,
  onSave,
  onUpdate,
  onUpdateMatchType,
  onAddButton,
  onUpdateButton,
  onRemoveButton
}) {
  const replyMode = section === 'reply'
  const [preview, setPreview] = useState('')
  const [previewResult, setPreviewResult] = useState('')
  return (
    <DialogBackdrop className="sheet-backdrop keyword-backdrop" onMouseDown={onClose}>
      <form className="setting-sheet question-sheet keyword-sheet" role="dialog" aria-modal="true" aria-label={editing ? (replyMode ? '编辑关键词回复' : '编辑关键词规则') : (replyMode ? '新增关键词回复' : '新增关键词规则')} onSubmit={onSave} onMouseDown={(event) => event.stopPropagation()}>
        <header>
          <div>
            <h2>{editing ? (replyMode ? '编辑关键词回复' : '编辑关键词规则') : (replyMode ? '新增关键词回复' : '新增关键词规则')}</h2>
            <p>{replyMode ? '命中后发送指定回复，可附加跳转按钮。' : '匹配后按规则删除消息、执行处罚并发送回复。'}</p>
          </div>
          <button className="icon-button" type="button" onClick={onClose} title="关闭"><X size={18} /></button>
        </header>
        <section className="nm-form-list keyword-choice-list">
          <strong className="nm-form-list-title">匹配</strong>
          <label className="nm-form-item nm-form-item-input">
            <span>
              <strong>{form.match_type === 'regex' ? '正则表达式' : '关键词'}</strong>
              <small>{replyMode ? '命中后自动回复' : '命中后按当前规则执行处置'}</small>
            </span>
            <input value={form.pattern} onChange={(e) => onUpdate('pattern', e.target.value)} autoFocus />
          </label>
          <ChoiceRow title="匹配类型" description="关键词或正则表达式" options={matchTypes} value={form.match_type} onChange={onUpdateMatchType} />
          {form.match_type !== 'regex' && (
            <ChoiceRow
              title="匹配模式"
              description="模糊命中或完整等值命中"
              options={matchModes}
              value={form.match_mode}
              onChange={(value) => onUpdate('match_mode', value)}
            />
          )}
          <div className="keyword-try-match-row">
            <input className="keyword-try-match-input" placeholder="试匹配文本" value={preview} onChange={(event) => setPreview(event.target.value)} />
            <button className="secondary-button compact" type="button" onClick={async () => {
              try { const result = await adminApi.keywordPreview({ chat_id: chatId, text: preview, pattern: form.pattern, match_type: form.match_type, match_mode: form.match_mode }); setPreviewResult(result.matched ? '直接匹配命中' : '直接匹配未命中') }
              catch (err) { setPreviewResult(err.message) }
            }}>试匹配</button>
          </div>
          {previewResult && <p className="keyword-try-match-result" role="status">{previewResult}</p>}
        </section>
        {replyMode ? (
          <>
            <section className="nm-form-list keyword-choice-list">
              <strong className="nm-form-list-title">回复内容</strong>
              <ChoiceRow title="格式" description="Telegram Bot API parse_mode" options={parseModes} value={form.parse_mode} onChange={(value) => onUpdate('parse_mode', value)} />
              <label className="nm-form-item nm-form-item-input keyword-textarea-item">
                <span>
                  <strong>回复内容</strong>
                  <small>可使用所选格式的 HTML 或 Markdown</small>
                </span>
                <textarea rows="6" value={form.reply_text} onChange={(e) => onUpdate('reply_text', e.target.value)} />
              </label>
            </section>
            <section className="nm-form-list keyword-choice-list">
              <div className="nm-form-list-title keyword-button-title">
                <strong>按钮</strong>
                <button className="secondary-button compact keyword-add-button" type="button" onClick={onAddButton}>
                  <Plus size={14} />添加按钮
                </button>
              </div>
              {(form.buttons || []).map((button, index) => (
                <div className="keyword-button-row" key={index}>
                  <input value={button.text} placeholder="按钮文字" onChange={(e) => onUpdateButton(index, 'text', e.target.value)} />
                  <input value={button.url} placeholder="https:// 或 tg:// 链接" onChange={(e) => onUpdateButton(index, 'url', e.target.value)} />
                  <button className="icon-button danger" type="button" onClick={() => onRemoveButton(index)} title="删除按钮"><Trash2 size={18} /></button>
                </div>
              ))}
            </section>
          </>
        ) : (
          <>
            <section className="nm-form-list keyword-choice-list">
              <strong className="nm-form-list-title">处罚</strong>
              <ChoiceRow title="触发动作" description="关键词命中后的自动处置" options={actions} value={form.action} onChange={(value) => onUpdate('action', value)} />
              {form.action === 'temp_mute' && (
                <label className="nm-form-item nm-form-item-input">
                  <span>
                    <strong>禁言时间</strong>
                    <small>临时禁言持续分钟数</small>
                  </span>
                  <input type="number" min="1" value={form.duration_minutes} onChange={(e) => onUpdate('duration_minutes', e.target.value)} />
                </label>
              )}
            </section>
            <button className={form.delete_message ? 'nm-toggle-row active' : 'nm-toggle-row'} type="button" onClick={() => onUpdate('delete_message', form.delete_message ? 0 : 1)}>
              <span className="nm-toggle-copy">
                <strong>删除违禁消息</strong>
                <small>{form.delete_message ? '命中后删除原消息' : '保留原消息，仅执行处罚和回复'}</small>
              </span>
              <span className="nm-switch" aria-hidden="true"><i /></span>
            </button>
            <section className="nm-form-list keyword-choice-list">
              <strong className="nm-form-list-title">回复内容</strong>
              <label className="nm-form-item nm-form-item-input keyword-textarea-item">
                <span>
                  <strong>触发回复</strong>
                  <small>支持 Telegram HTML，以及 {'{username}'} {'{user_id}'} {'{action}'} {'{warn_count}'}</small>
                </span>
                <textarea rows="4" value={form.reply_text || ''} placeholder="检测命中后由 Bot 发送的回复内容" onChange={(e) => onUpdate('reply_text', e.target.value)} />
              </label>
            </section>
          </>
        )}
        <button className={form.active ? 'nm-toggle-row active' : 'nm-toggle-row'} type="button" onClick={() => onUpdate('active', form.active ? 0 : 1)}>
          <span className="nm-toggle-copy">
            <strong>启用规则</strong>
            <small>{form.active ? '保存后立即生效' : '保存后先停用，稍后可手动开启'}</small>
          </span>
          <span className="nm-switch" aria-hidden="true"><i /></span>
        </button>
        <details className="keyword-advanced">
          <summary>
            <strong>高级</strong>
            <small>{advancedSummary(form, replyMode)}</small>
          </summary>
          <div className="keyword-advanced-body">
            <section className="nm-form-list">
              <label className="nm-form-item nm-form-item-input"><span><strong>优先级</strong><small>数值越大越先匹配</small></span><input type="number" min="-100000" max="100000" value={form.priority ?? 0} onChange={(event) => onUpdate('priority', Number(event.target.value))} /></label>
              <label className="nm-form-item nm-form-item-input"><span><strong>话题 ID</strong><small>0 为全群</small></span><input type="number" min="0" max="2147483647" value={form.topic_id ?? 0} onChange={(event) => onUpdate('topic_id', Number(event.target.value))} /></label>
              {replyMode && <label className="nm-form-item nm-form-item-input"><span><strong>用户回复冷却（秒）</strong><small>0 表示不限制</small></span><input type="number" min="0" max="86400" value={form.cooldown_seconds ?? 0} onChange={(event) => onUpdate('cooldown_seconds', Number(event.target.value))} /></label>}
            </section>
            <button className={form.ai_enabled ? 'nm-toggle-row active' : 'nm-toggle-row'} type="button" onClick={() => onUpdate('ai_enabled', form.ai_enabled ? 0 : 1)}>
              <span className="nm-toggle-copy">
                <strong>AI辅助检测</strong>
                <small>{form.ai_enabled ? '传统规则未命中时交给当前启用 AI 模型判断' : '只使用关键词/正则规则判断'}</small>
              </span>
              <span className="nm-switch" aria-hidden="true"><i /></span>
            </button>
            <button className={form.ignore_admins ? 'nm-toggle-row active' : 'nm-toggle-row'} type="button" onClick={() => onUpdate('ignore_admins', form.ignore_admins ? 0 : 1)}>
              <span className="nm-toggle-copy">
                <strong>忽略管理员</strong>
                <small>{form.ignore_admins ? '群主和管理员消息不会触发这条规则' : '管理员消息也会参与这条规则匹配'}</small>
              </span>
              <span className="nm-switch" aria-hidden="true"><i /></span>
            </button>
          </div>
        </details>
        <div className="keyword-sheet-actions">
          <button className="primary-button" type="submit"><Plus size={18} />{editing ? '保存规则' : '创建规则'}</button>
        </div>
      </form>
    </DialogBackdrop>
  )
}

// The advanced settings start folded; their summary shows what they hold.
function advancedSummary(form, replyMode) {
  const parts = [`优先级 ${form.priority ?? 0}`, Number(form.topic_id || 0) ? `话题 ${form.topic_id}` : '全群']
  if (replyMode) parts.push(Number(form.cooldown_seconds || 0) ? `冷却 ${form.cooldown_seconds} 秒` : '不限冷却')
  parts.push(form.ai_enabled ? 'AI辅助' : '不用 AI')
  parts.push(form.ignore_admins ? '忽略管理员' : '含管理员')
  return parts.join(' · ')
}

function DetectionCard({ item, onEdit, onToggle, onRemove }) {
  return (
    <article className="question-card keyword-card nm-question-item" onDoubleClick={onEdit}>
      <header>
        <span className="question-index-icon"><ShieldAlert size={15} /></span>
        <strong>{item.pattern}</strong>
        <span className={item.active ? 'badge pass' : 'badge fail'}>{item.active ? '启用' : '停用'}</span>
      </header>
      <div className="question-options-preview">
        <span className="answer-chip"><Regex size={13} />{typeLabel(item.match_type)}</span>
        {item.match_type === 'regex'
          ? <span className="answer-chip"><WholeWord size={13} />表达式匹配</span>
          : <span className="answer-chip"><WholeWord size={13} />{modeLabel(item.match_mode)}</span>}
        <span className="answer-chip active"><Ban size={13} />{actionLabel(item.action)}</span>
        <span className="answer-chip"><Trash2 size={13} />{item.delete_message ? '删除消息' : '保留消息'}</span>
        {!!item.ai_enabled && <span className="answer-chip"><Code2 size={13} />AI辅助</span>}
        {!!item.ignore_admins && <span className="answer-chip"><UserCog size={13} />忽略管理员</span>}
        {item.action === 'temp_mute' && <span className="answer-chip"><Clock3 size={13} />{item.duration_minutes} 分钟</span>}
      </div>
      {!!item.reply_text && <p className="keyword-reply-preview"><MessageSquareReply size={13} /> {item.reply_text}</p>}
      <footer>
        <button className="secondary-button compact" onClick={onEdit}>编辑</button>
        <button className="secondary-button compact" onClick={onToggle}><Power size={15} />{item.active ? '停用' : '启用'}</button>
        <button className="icon-button danger" onClick={onRemove} title="删除"><Trash2 size={18} /></button>
      </footer>
    </article>
  )
}

function ReplyCard({ item, onEdit, onToggle, onRemove }) {
  return (
    <article className="question-card keyword-card nm-question-item" onDoubleClick={onEdit}>
      <header>
        <span className="question-index-icon"><MessageSquareReply size={15} /></span>
        <strong>{item.pattern}</strong>
        <span className={item.active ? 'badge pass' : 'badge fail'}>{item.active ? '启用' : '停用'}</span>
      </header>
      <div className="question-options-preview">
        <span className="answer-chip"><Regex size={13} />{typeLabel(item.match_type)}</span>
        {item.match_type === 'regex'
          ? <span className="answer-chip"><WholeWord size={13} />表达式匹配</span>
          : <span className="answer-chip"><WholeWord size={13} />{modeLabel(item.match_mode)}</span>}
        <span className="answer-chip active"><Code2 size={13} />{parseModeLabel(item.parse_mode)}</span>
        {!!item.ai_enabled && <span className="answer-chip"><Code2 size={13} />AI辅助</span>}
        {!!item.ignore_admins && <span className="answer-chip"><UserCog size={13} />忽略管理员</span>}
        {!!item.buttons?.length && <span className="answer-chip"><Link size={13} />{item.buttons.length} 个按钮</span>}
      </div>
      <p className="keyword-reply-preview">{item.reply_text}</p>
      <footer>
        <button className="secondary-button compact" onClick={onEdit}>编辑</button>
        <button className="secondary-button compact" onClick={onToggle}><Power size={15} />{item.active ? '停用' : '启用'}</button>
        <button className="icon-button danger" onClick={onRemove} title="删除"><Trash2 size={18} /></button>
      </footer>
    </article>
  )
}

function normalizeForm(item, section) {
  if (section === 'reply') {
    return {
      pattern: item.pattern || '',
      match_type: item.match_type || 'keyword',
      match_mode: item.match_type === 'regex' ? 'fuzzy' : item.match_mode || 'fuzzy',
      parse_mode: item.parse_mode || 'HTML',
      reply_text: item.reply_text || '',
      buttons: Array.isArray(item.buttons) ? item.buttons : [],
      ai_enabled: Number(item.ai_enabled ?? 0),
      ignore_admins: Number(item.ignore_admins ?? 1),
      active: Number(item.active ?? 1),
      priority: Number(item.priority || 0), cooldown_seconds: Number(item.cooldown_seconds || 0), topic_id: Number(item.topic_id || 0)
    }
  }
  return {
    pattern: item.pattern || '',
    match_type: item.match_type || 'keyword',
    match_mode: item.match_type === 'regex' ? 'fuzzy' : item.match_mode || 'fuzzy',
    action: item.action || 'temp_mute',
    duration_minutes: Number(item.duration_minutes || 10),
    reply_text: item.reply_text || defaultDetectionReply,
    delete_message: Number(item.delete_message ?? 1),
    ai_enabled: Number(item.ai_enabled ?? 0),
    ignore_admins: Number(item.ignore_admins ?? 1),
    active: Number(item.active ?? 1),
    priority: Number(item.priority || 0), topic_id: Number(item.topic_id || 0)
  }
}

function detectionPayload(form, chatId) {
  return {
    ...form,
    chat_id: chatId,
    pattern: form.pattern.trim(),
    match_mode: form.match_type === 'regex' ? 'fuzzy' : form.match_mode,
    duration_minutes: Number(form.duration_minutes || 10),
    reply_text: String(form.reply_text || '').trim(),
    delete_message: Number(form.delete_message ? 1 : 0),
    ai_enabled: Number(form.ai_enabled ? 1 : 0),
    ignore_admins: Number(form.ignore_admins ? 1 : 0),
    active: Number(form.active ?? 1)
  }
}

function replyPayload(form, chatId) {
  return {
    ...form,
    chat_id: chatId,
    pattern: form.pattern.trim(),
    match_mode: form.match_type === 'regex' ? 'fuzzy' : form.match_mode,
    reply_text: form.reply_text.trim(),
    buttons: (form.buttons || []).map((button) => ({
      text: String(button.text || '').trim(),
      url: String(button.url || '').trim()
    })).filter((button) => button.text || button.url),
    ai_enabled: Number(form.ai_enabled ? 1 : 0),
    ignore_admins: Number(form.ignore_admins ? 1 : 0),
    active: Number(form.active ?? 1)
  }
}

function typeLabel(value) {
  return matchTypes.find((item) => item.value === value)?.label || value
}

function modeLabel(value) {
  return matchModes.find((item) => item.value === value)?.label || value
}

function actionLabel(value) {
  return actions.find((item) => item.value === value)?.label || value
}

function parseModeLabel(value) {
  return parseModes.find((item) => item.value === value)?.label || value
}
