import { useEffect, useState } from 'react'
import { createPortal } from 'react-dom'
import { Bot, BrainCircuit, Clock3, ListFilter, MessageSquareReply, Power, ShieldAlert, ShieldCheck, Tags, X } from 'lucide-react'
import { adminApi } from '../../api.js'
import { ChoiceRow, SettingRow, SettingSheet } from './SettingSheet.jsx'
import { DialogBackdrop, DialogPresence } from './DialogPresence.jsx'
import { SettingSection, SubPageHeader, useSubPage } from './SettingsLayout.jsx'

const actions = [
  { value: 'temp_mute', label: '临时禁言' },
  { value: 'perm_mute', label: '永久禁言' },
  { value: 'kick', label: '踢出' },
  { value: 'ban', label: '踢出 + Ban' },
  { value: 'ban_delete_all', label: '踢出 + 删除所有消息 + Ban' }
]

const keywordGateModes = [
  { value: 'off', label: '关闭关键词筛选', description: '所有符合条件的消息都会进入 AI 审查' },
  { value: 'whitelist', label: '白名单关键词', description: '命中任一关键词时跳过 AI 审查' },
  { value: 'blacklist', label: '黑名单关键词', description: '只有命中任一关键词时才进入 AI 审查' }
]

// The keyword gate matches as keyword replies do.
const matchTypes = [
  { value: 'keyword', label: '关键词' },
  { value: 'regex', label: '正则' }
]

const matchModes = [
  { value: 'fuzzy', label: '模糊匹配' },
  { value: 'exact', label: '精准匹配' }
]

const stringSettingKeys = new Set(['reply_text', 'keyword_gate_mode', 'keyword_gate_keywords', 'keyword_gate_match_type', 'keyword_gate_match_mode'])

export default function SpamFilterManager({ chatId = 0, group }) {
  const [settings, setSettings] = useState({
    enabled: 0,
    use_context: 1,
    context_length: 5,
    reply_text: '',
    include_bots: 0,
    skip_admins: 1,
    keyword_gate_mode: 'off',
    keyword_gate_keywords: '',
    keyword_gate_match_type: 'keyword',
    keyword_gate_match_mode: 'fuzzy'
  })
  const [rules, setRules] = useState([])
  const [outage, setOutage] = useState(null)
  const [editor, setEditor] = useState(null)
  const [settingEditor, setSettingEditor] = useState(null)
  const [gateEditor, setGateEditor] = useState(null)
  const [error, setError] = useState('')

  async function load() {
    const data = await adminApi.spamFilter(chatId)
    setSettings(data.settings || {})
    setRules(data.rules || [])
    setOutage(data.ai_outage || null)
  }

  useEffect(() => {
    load().catch((err) => setError(err.message))
  }, [chatId])

  useEffect(() => {
    if (!editor && !settingEditor && !gateEditor) return
    function handleKeyDown(event) {
      if (event.key === 'Escape') {
        if (editor) setEditor(null)
        if (settingEditor) setSettingEditor(null)
        if (gateEditor) setGateEditor(null)
      }
    }
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [editor, settingEditor, gateEditor])

  async function saveGate(draft) {
    const saved = await adminApi.saveSpamFilterSettings(chatId, {
      ...settings,
      keyword_gate_keywords: draft.keywords,
      keyword_gate_match_type: draft.match_type,
      keyword_gate_match_mode: draft.match_type === 'regex' ? 'fuzzy' : draft.match_mode
    })
    setSettings(saved)
    setGateEditor(null)
  }

  async function saveSettingsValue(value) {
    const next = { ...settings, [settingEditor.key]: value }
    if (!stringSettingKeys.has(settingEditor.key)) next[settingEditor.key] = Number(value)
    const saved = await adminApi.saveSpamFilterSettings(chatId, next)
    setSettings(saved)
    setSettingEditor(null)
  }

  async function toggleSetting(key) {
    const next = { ...settings, [key]: settings[key] ? 0 : 1 }
    try { const saved = await adminApi.saveSpamFilterSettings(chatId, next); setSettings(saved) } catch (err) { setError(err.message) }
  }

  async function saveRule(event) {
    event.preventDefault()
    try {
    await adminApi.updateSpamFilterRule(editor.id, {
      expected_version: editor.version,
      label: editor.label,
      prompt: editor.prompt,
      action: editor.action,
      topic_id: Number(editor.topic_id || 0),
      duration_minutes: Number(editor.duration_minutes || 1)
    })
    setEditor(null)
    await load()
    } catch (err) { setError(err.message) }
  }

  const subPage = useSubPage()
  const subTitle = { scope: '识别范围', gate: '关键词筛选' }[subPage.page]
  const contextLengthRow = (
    <SettingRow icon={Clock3} title="上下文长度" description="最多读取最近多少条消息，范围 0-30" value={`${settings.context_length || 0} 条`} onClick={() => setSettingEditor({ key: 'context_length', title: '上下文长度', type: 'number' })} />
  )

  return (
    <div className="admin-page spam-filter-page" ref={subPage.anchor}>
      {subTitle ? (
        <SubPageHeader parent="AI识别" title={subTitle} onBack={subPage.close} />
      ) : (
        <header className="nm-manager-toolbar">
          <div className="nm-manager-title">
            <span className="nm-manager-mini-icon"><BrainCircuit size={16} /></span>
            <span>
              <h1>AI识别</h1>
              <small>{group?.title || '当前群'} · 广告与骚扰检测</small>
            </span>
          </div>
          <span className={settings.enabled ? 'badge pass' : 'badge fail'}>{settings.enabled ? '已启用' : '已停用'}</span>
        </header>
      )}
      {error && <p className="error-text">{error}</p>}
      {outage && <p className="error-text" role="status">AI 不可用：自 {formatOutageTime(outage.started_at)} 起已有 {outage.failed_checks} 次检查未经 AI 审核，消息直接放行。最近错误：{outage.last_error}</p>}
      {!subTitle && (
        <>
          <SettingSection title="基本" className="spam-setting-list">
            <SettingRow icon={Power} title="识别开关" description="开启后 Bot 会使用当前启用 AI 模型检测消息" value={settings.enabled ? '已启用' : '已停用'} toggle active={!!settings.enabled} onClick={() => toggleSetting('enabled')} />
            <SettingRow
              icon={MessageSquareReply}
              title="触发回复"
              description="明确识别为违规并执行处罚后发送，所有类型共用"
              value={replySummary(settings.reply_text)}
              onClick={() => setSettingEditor({
                key: 'reply_text',
                title: '触发回复',
                description: '支持 Telegram HTML，以及 {username} {user_id} {type} {action} {confidence}，留空不发送。',
                type: 'textarea'
              })}
            />
          </SettingSection>
          <SettingSection title="范围与筛选">
            <SettingRow icon={ShieldCheck} title="识别范围" description="机器人发言、管理员发言与上下文" value={scopeSummary(settings)} onClick={() => subPage.open('scope')} />
            <SettingRow icon={ListFilter} title="关键词筛选" description="用关键词决定哪些消息送 AI 审查" value={gateSummary(settings)} onClick={() => subPage.open('gate')} />
          </SettingSection>
          <SettingSection title="识别类型" description="无法确认或置信度不足时，Bot 将保留消息、不执行处罚，自动创建复核工单并通知管理员。" className="spam-rule-list">
            {rules.map((rule) => (
              <article className="question-card keyword-card nm-question-item" key={rule.id} onDoubleClick={() => setEditor(rule)}>
                <header>
                  <span className="question-index-icon"><ShieldAlert size={15} /></span>
                  <strong>{rule.label}</strong>
                </header>
                <div className="question-options-preview">
                  <span className="answer-chip active">{actionLabel(rule.action)}</span>
                  {rule.action === 'temp_mute' && <span className="answer-chip">{rule.duration_minutes} 分钟</span>}
                </div>
                <p className="keyword-reply-preview">{rule.prompt}</p>
                <footer>
                  <button className="secondary-button compact" type="button" onClick={() => setEditor(rule)}>编辑</button>
                </footer>
              </article>
            ))}
            {!rules.length && <p className="muted spam-rule-empty">暂无识别类型</p>}
          </SettingSection>
        </>
      )}
      {subPage.page === 'scope' && (
        <div className="setting-subpage">
          <SettingSection title="识别范围">
            <SettingRow icon={Bot} title="识别机器人发言" description="开启后，机器人发送的文字消息也会进入 AI 审查" value={settings.include_bots ? '已开启' : '已关闭'} toggle active={!!settings.include_bots} onClick={() => toggleSetting('include_bots')} />
            <SettingRow icon={ShieldCheck} title="跳过管理员发言" description="开启时群管理员和群主的消息不进入 AI 审查；关闭后也会送审，命中违规转入人工复核，不会自动处罚管理员" value={settings.skip_admins ? '已开启' : '已关闭'} toggle active={!!settings.skip_admins} onClick={() => toggleSetting('skip_admins')} />
          </SettingSection>
          <SettingSection title="上下文">
            <SettingRow icon={BrainCircuit} title="使用上下文" description="把最近消息一起交给 AI 提高准确性" value={settings.use_context ? '已开启' : '已关闭'} toggle active={!!settings.use_context} onClick={() => toggleSetting('use_context')} />
            {contextLengthRow}
          </SettingSection>
        </div>
      )}
      {subPage.page === 'gate' && (
        <div className="setting-subpage">
          <SettingSection title="关键词筛选">
            <SettingRow
              icon={ListFilter}
              title="关键词筛选模式"
              description="控制哪些消息需要调用 AI 审查"
              value={keywordGateModeLabel(settings.keyword_gate_mode)}
              onClick={() => setSettingEditor({
                key: 'keyword_gate_mode',
                title: '关键词筛选模式',
                description: '选择关键词在 AI 审查前的筛选方式。',
                type: 'select',
                options: keywordGateModes
              })}
            />
            <SettingRow
              icon={Tags}
              title="筛选关键词"
              description="关键词（模糊或精准）或正则表达式，与关键词回复的匹配方式相同"
              value={keywordSummary(settings)}
              onClick={() => setGateEditor({
                keywords: settings.keyword_gate_keywords || '',
                match_type: settings.keyword_gate_match_type || 'keyword',
                match_mode: settings.keyword_gate_match_mode || 'fuzzy'
              })}
            />
          </SettingSection>
        </div>
      )}
      <SettingSheet
        open={!!settingEditor}
        title={settingEditor?.title}
        description={settingEditor?.description}
        type={settingEditor?.type}
        options={settingEditor?.options || []}
        value={settingEditor ? settings[settingEditor.key] : ''}
        sheetClassName="user-sheet spam-setting-sheet"
        backdropClassName="spam-setting-backdrop"
        onClose={() => setSettingEditor(null)}
        onConfirm={saveSettingsValue}
      />
      <DialogPresence open={!!editor}>{editor && <RuleEditor rule={editor} onChange={setEditor} onClose={() => setEditor(null)} onSave={saveRule} />}</DialogPresence>
      <DialogPresence open={!!gateEditor}>{gateEditor && <KeywordGateEditor chatId={chatId} initial={gateEditor} onClose={() => setGateEditor(null)} onSave={saveGate} />}</DialogPresence>
    </div>
  )
}

function RuleEditor({ rule, onChange, onClose, onSave }) {
  const modal = (
    <DialogBackdrop className="sheet-backdrop keyword-backdrop" onMouseDown={onClose}>
      <form className="setting-sheet question-sheet keyword-sheet user-sheet spam-rule-sheet" role="dialog" aria-modal="true" aria-label={rule.label} onSubmit={onSave} onMouseDown={(event) => event.stopPropagation()}>
        <header>
          <div>
            <h2>{rule.label}</h2>
            <p>调整该 AI 识别类型的提示词和处罚动作。</p>
          </div>
          <button className="icon-button" type="button" onClick={onClose} title="关闭"><X size={18} /></button>
        </header>
        <div className="spam-rule-sheet-body">
          <section className="nm-form-list">
            <label className="nm-form-item nm-form-item-input">
              <span><strong>名称</strong><small>后台显示名称</small></span>
              <input value={rule.label} onChange={(event) => onChange({ ...rule, label: event.target.value })} />
            </label>
            <label className="nm-form-item nm-form-item-input"><span><strong>话题 ID</strong><small>0 为全群</small></span><input type="number" min="0" max="2147483647" value={rule.topic_id ?? 0} onChange={(event) => onChange({ ...rule, topic_id: Number(event.target.value) })} /></label>
            <label className="nm-form-item nm-form-item-input keyword-textarea-item">
              <span><strong>提示词</strong><small>描述这个类型应该拦截的内容</small></span>
              <textarea rows="6" value={rule.prompt} onChange={(event) => onChange({ ...rule, prompt: event.target.value })} />
            </label>
          </section>
          <section className="nm-form-list keyword-choice-list">
            <strong className="nm-form-list-title">处罚</strong>
            <div className="ai-format-list">
              {actions.map((action) => (
                <button className={rule.action === action.value ? 'sheet-option active' : 'sheet-option'} type="button" key={action.value} onClick={() => onChange({ ...rule, action: action.value })}>
                  <strong>{action.label}</strong>
                </button>
              ))}
            </div>
            {rule.action === 'temp_mute' && (
              <label className="nm-form-item nm-form-item-input">
                <span><strong>禁言时间</strong><small>单位分钟</small></span>
                <input type="number" min="1" value={rule.duration_minutes} onChange={(event) => onChange({ ...rule, duration_minutes: event.target.value })} />
              </label>
            )}
          </section>
        </div>
        <div className="keyword-sheet-actions">
          <button className="primary-button" type="submit">保存类型</button>
        </div>
      </form>
    </DialogBackdrop>
  )

  const modalRoot = typeof document === 'undefined' ? null : document.getElementById('admin-feature-modal-root')
  return modalRoot ? createPortal(modal, modalRoot) : modal
}

function actionLabel(value) {
  return actions.find((item) => item.value === value)?.label || value
}

function replySummary(value) {
  const text = String(value || '').replace(/\s+/g, ' ').trim()
  if (!text) return '未启用'
  return text.length > 18 ? `${text.slice(0, 18)}…` : text
}

function scopeSummary(settings) {
  const parts = [settings.skip_admins ? '跳过管理员' : '含管理员']
  if (settings.include_bots) parts.push('含机器人')
  parts.push(settings.use_context ? `上下文 ${settings.context_length || 0} 条` : '不用上下文')
  return parts.join(' · ')
}

function gateSummary(settings) {
  if (!settings.keyword_gate_mode || settings.keyword_gate_mode === 'off') return '已关闭'
  return `${keywordGateModeLabel(settings.keyword_gate_mode)} · ${keywordSummary(settings)}`
}

function keywordGateModeLabel(value) {
  return keywordGateModes.find((item) => item.value === value)?.label || keywordGateModes[0].label
}

// Lists split as the server splits them: regular expressions one per line,
// keywords also by commas or semicolons.
function gatePatterns(value, matchType) {
  const separator = matchType === 'regex' ? /[\r\n]+/ : /[\r\n,，;；]+/
  return String(value || '').split(separator).map((item) => item.trim()).filter(Boolean)
}

function keywordSummary(settings) {
  const matchType = settings.keyword_gate_match_type || 'keyword'
  const count = gatePatterns(settings.keyword_gate_keywords, matchType).length
  if (!count) return '未设置'
  if (matchType === 'regex') return `${count} 条正则`
  return `${count} 个关键词 · ${matchModes.find((item) => item.value === settings.keyword_gate_match_mode)?.label || '模糊匹配'}`
}

function KeywordGateEditor({ chatId, initial, onClose, onSave }) {
  const [draft, setDraft] = useState(initial)
  const [sample, setSample] = useState('')
  const [result, setResult] = useState('')
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)
  const regex = draft.match_type === 'regex'
  const update = (key, value) => { setDraft((prev) => ({ ...prev, [key]: value })); setResult('') }

  async function tryMatch() {
    setResult('')
    try {
      const outcome = await adminApi.spamKeywordPreview(chatId, { text: sample, keywords: draft.keywords, match_type: draft.match_type, match_mode: draft.match_mode })
      setResult(outcome.matched ? `命中：${outcome.pattern}` : '未命中')
    } catch (err) {
      setResult(err.message)
    }
  }

  async function submit(event) {
    event.preventDefault()
    if (saving) return
    setSaving(true)
    setError('')
    try {
      await onSave(draft)
    } catch (err) {
      setError(err.message)
    } finally {
      setSaving(false)
    }
  }

  const modal = (
    <DialogBackdrop className="sheet-backdrop keyword-backdrop" onMouseDown={onClose}>
      <form className="setting-sheet question-sheet keyword-sheet user-sheet spam-rule-sheet" role="dialog" aria-modal="true" aria-label="筛选关键词" onSubmit={submit} onMouseDown={(event) => event.stopPropagation()}>
        <header>
          <div>
            <h2>筛选关键词</h2>
            <p>决定哪些消息进入 AI 审查，匹配方式与关键词回复相同，不区分大小写。</p>
          </div>
          <button className="icon-button" type="button" onClick={onClose} title="关闭"><X size={18} /></button>
        </header>
        <div className="spam-rule-sheet-body">
          <section className="nm-form-list keyword-choice-list">
            <strong className="nm-form-list-title">匹配</strong>
            <ChoiceRow title="匹配类型" description="关键词或正则表达式" options={matchTypes} value={draft.match_type} onChange={(value) => update('match_type', value)} />
            {!regex && (
              <ChoiceRow title="匹配模式" description="模糊命中或完整等值命中" options={matchModes} value={draft.match_mode} onChange={(value) => update('match_mode', value)} />
            )}
          </section>
          <section className="nm-form-list">
            <label className="nm-form-item nm-form-item-input keyword-textarea-item">
              <span>
                <strong>{regex ? '正则表达式' : '关键词'}</strong>
                <small>{regex ? '每行一条，任一条命中即视为命中' : '每行一个，也可用逗号或分号分隔，任一个命中即视为命中'}</small>
              </span>
              <textarea rows="6" value={draft.keywords} onChange={(event) => update('keywords', event.target.value)} autoFocus />
            </label>
          </section>
          <section className="nm-form-list keyword-choice-list">
            <div className="keyword-try-match-row">
              <input className="keyword-try-match-input" placeholder="试匹配文本" value={sample} onChange={(event) => setSample(event.target.value)} />
              <button className="secondary-button compact" type="button" onClick={tryMatch}>试匹配</button>
            </div>
            {result && <p className="keyword-try-match-result" role="status">{result}</p>}
          </section>
          {error && <p className="error-text" role="alert">{error}</p>}
        </div>
        <div className="keyword-sheet-actions">
          <button className="primary-button" type="submit" disabled={saving}>{saving ? '正在保存…' : '保存关键词'}</button>
        </div>
      </form>
    </DialogBackdrop>
  )

  const modalRoot = typeof document === 'undefined' ? null : document.getElementById('admin-feature-modal-root')
  return modalRoot ? createPortal(modal, modalRoot) : modal
}

function formatOutageTime(value) {
  if (!value) return ''
  const text = String(value)
  const parsed = new Date(text.includes('T') ? text : text.replace(' ', 'T') + 'Z')
  return Number.isNaN(parsed.getTime()) ? text : parsed.toLocaleString('zh-CN', { hour12: false })
}
