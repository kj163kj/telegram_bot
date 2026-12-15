import { useEffect, useState } from 'react'
import ReactMarkdown from 'react-markdown'
import { BellRing, Clock3, DoorOpen, FileQuestion, FileText, Hash, Link2, ListChecks, MessageCircle, MessageSquareText, Power, RadioTower, ScrollText, ShieldAlert, ShieldCheck, Timer, Users } from 'lucide-react'
import { adminApi } from '../../api.js'
import { SettingRow, SettingSheet } from './SettingSheet.jsx'
import VerificationSuccessEditor from './VerificationSuccessEditor.jsx'
import SettingsInheritance from './SettingsInheritance.jsx'
import PolicySetting from './PolicySetting.jsx'
import QuestionManager from './QuestionManager.jsx'
import { SettingSection, SubPageHeader, useSubPage } from './SettingsLayout.jsx'


export const modes = [
  { value: 'full_quiz', label: '须知 + 人机验证 + 答题', description: '完整审核流程' },
  { value: 'notice_turnstile', label: '须知 + 人机验证', description: '不需要答题' },
  { value: 'turnstile_only', label: '仅人机验证', description: '最快验证' },
  { value: 'auto_approve', label: '自动批准', description: '无需打开 Mini App' }
]

export const joinGates = [
  { value: 'join_request', label: 'Telegram 入群审批', description: '需开启 Telegram“批准新成员”' },
  { value: 'mute_on_join', label: '进群后禁言验证', description: '进群即禁言，验证通过后解禁' }
]

const settingRows = [
  { key: 'join_gate_mode', title: '入群方式', description: '新成员如何进入验证；入群申请在两种方式下都会验证', type: 'select', icon: DoorOpen, options: joinGates },
  { key: 'verification_mode', title: '验证模式', description: '决定用户申请入群后的流程', type: 'select', icon: ShieldCheck, options: modes },
  { key: 'required_channel_chat_id', title: '目标频道或群组', description: '填写数字 Chat ID 或 @username，用于核验成员身份', type: 'text', icon: RadioTower },
  { key: 'required_channel_url', title: '加入链接', description: '填写公开链接或私有邀请链接，例如 https://t.me/example', type: 'url', icon: Link2 },
  { key: 'quiz_count', title: '每次抽题数量', description: '从当前群题库随机抽取', type: 'number', icon: Hash },
  { key: 'required_correct_count', title: '最低答对题数', description: '至少答对多少题才能通过', type: 'number', icon: ListChecks },
  { key: 'cooldown_minutes', title: '冷却时间', description: '失败后多久可重新申请，单位分钟', type: 'number', icon: Clock3 },
  { key: 'quiz_expires_minutes', title: 'Token 有效期', description: '验证链接过期时间，单位分钟', type: 'number', icon: Timer },
  { key: 'notice_content', title: '答题须知', description: 'Mini App 第一屏 Markdown 内容', type: 'textarea', icon: ScrollText },
  { key: 'welcome_message', title: '私聊默认欢迎语', description: '支持 Telegram HTML 和 {username}', type: 'textarea', icon: MessageSquareText },
  { key: 'group_welcome_message', title: '群内公开欢迎语', description: '支持 Telegram HTML、{username} {group_name} {token_expires} {cooldown}', type: 'textarea', icon: MessageSquareText },
  { key: 'group_cooldown_message', title: '冷却期提示', description: '支持 Telegram HTML、{username} {remaining}', type: 'textarea', icon: FileText }
]

export default function GroupManager({ chatId = 0, group, statusUpdate, onToggleGroup }) {
  const [values, setValues] = useState({})
  const [editor, setEditor] = useState(null)
  const [error, setError] = useState('')
  const [discussion, setDiscussion] = useState(null)
  const [useLinked, setUseLinked] = useState(false)
  const [successEditor, setSuccessEditor] = useState(null)
  const statusLocked = !group?.enabled && Boolean(group?.status_locked)
  const statusText = statusLocked ? '不可启用' : group?.enabled ? '已启用' : '已停用'

  useEffect(() => {
    setError('')
    const controller = new AbortController()
    adminApi.groupSettings(chatId, controller.signal).then(setValues).catch((err) => { if (!controller.signal.aborted) setError(err.message) })
    return () => controller.abort()
  }, [chatId])

  async function saveSetting(value) {
    const next = { ...values, [editor.key]: value }
    setError('')
    try {
      await adminApi.saveGroupSettings(chatId, next)
      setValues(next)
      setEditor(null)
    } catch (err) {
      setError(err.message)
    }
  }

  const subPage = useSubPage()
  useEffect(() => {
    setDiscussion(null)
    if (subPage.page !== 'channel' || Number(chatId) >= -1000000000000) return
    const controller = new AbortController()
    adminApi.discussion(chatId, controller.signal).then(setDiscussion).catch((err) => {
      if (!controller.signal.aborted) setError(err.message)
    })
    return () => controller.abort()
  }, [chatId, subPage.page])

  const linkedId = discussion?.channel_id ? String(discussion.channel_id) : ''
  const linkedName = discussion?.username ? `@${discussion.username}` : discussion?.title
  const sameChannel = linkedId && (values.required_channel_chat_id === linkedId ||
    (discussion.username && values.required_channel_chat_id?.toLowerCase() === `@${discussion.username.toLowerCase()}`))

  async function enableLinkedChannel(url) {
    const next = { ...values, require_channel_join: '1', required_channel_chat_id: linkedId, required_channel_url: url.trim() }
    setError('')
    await adminApi.saveGroupSettings(chatId, next)
    setValues(next)
    setUseLinked(false)
  }

  async function toggleChannelJoin() {
    if (!enabled(values.require_channel_join) && linkedId && (!sameChannel || !values.required_channel_url)) {
      setUseLinked(true)
      return
    }
    const next = {
      ...values,
      require_channel_join: enabled(values.require_channel_join) ? '0' : '1'
    }
    setError('')
    try {
      await adminApi.saveGroupSettings(chatId, next)
      setValues(next)
    } catch (err) {
      setError(err.message)
    }
  }

  async function toggleNotification(kind, target) {
    const key = `verification_${kind}_${target}_enabled`
    const next = { ...values, [key]: enabled(values[key]) ? '0' : '1' }
    setError('')
    try {
      await adminApi.saveGroupSettings(chatId, next)
      setValues(next)
    } catch (err) {
      setError(err.message)
    }
  }

  async function saveNotification(message, buttons) {
    const { kind, target } = successEditor
    const next = {
      ...values,
      [`verification_${kind}_${target}_message`]: message,
      [`verification_${kind}_${target}_buttons`]: JSON.stringify(buttons)
    }
    await adminApi.saveGroupSettings(chatId, next)
    setValues(next)
    setSuccessEditor(null)
  }

  const row = (key) => settingRows.find((item) => item.key === key)
  const valueRow = (key) => {
    const item = row(key)
    return <SettingRow key={key} icon={item.icon} title={item.title} description={item.description} value={displayValue(item, values[item.key])} onClick={() => setEditor(item)} />
  }
  const toggleRow = (kind, target, Icon) => {
    const key = `verification_${kind}_${target}_enabled`
    const place = target === 'group' ? '群内' : '私聊'
    return (
      <SettingRow
        key={key}
        icon={Icon}
        title={`${place}通知`}
        description={notificationDescription(kind, target)}
        value={enabled(values[key]) ? '已开启' : '已关闭'}
        toggle
        active={enabled(values[key])}
        onClick={() => toggleNotification(kind, target)}
      />
    )
  }
  const messageRow = (kind, target) => (
    <SettingRow
      key={`${kind}-${target}-message`}
      icon={target === 'group' ? MessageSquareText : MessageCircle}
      title={`${target === 'group' ? '群内' : '私聊'}消息`}
      description={`单独设置${target === 'group' ? '群内' : '私聊'}模板与跳转按钮`}
      value={notificationMessageValue(values, kind, target)}
      onClick={() => setSuccessEditor({ kind, target })}
    />
  )
  const page = subPages[subPage.page]

  return (
    <div className="admin-page" ref={subPage.anchor}>
      {page ? (
        <SubPageHeader parent="入群相关设置" title={page.title} onBack={subPage.close} />
      ) : (
        <header className="nm-manager-toolbar">
          <div className="nm-manager-title">
            <span className="nm-manager-mini-icon"><Users size={16} /></span>
            <span>
              <h1>入群相关设置</h1>
              <small>{group?.title || '默认题库'} · {group?.chat_id || 0}</small>
            </span>
          </div>
          <span className={group?.enabled ? 'badge pass' : 'badge fail'}>{statusText}</span>
        </header>
      )}
      {error && <p className="error-text">{error}</p>}
      {statusUpdate?.error && <p className="error-text" role="alert">{statusUpdate.error}</p>}
      {subPage.page === 'questions' && <QuestionManager chatId={chatId} group={group} embedded />}
      {!page && <SettingsInheritance chatId={chatId} values={values} onChange={setValues} />}
      <fieldset hidden={subPage.page === 'questions'} disabled={values._version === undefined} style={{ border: 0, padding: 0, margin: 0, minWidth: 0 }}>
        {!page && (
          <>
            <SettingSection title="基本">
              <SettingRow
                icon={Power}
                title="群验证开关"
                description={Number(chatId) === 0 ? '默认题库不可停用' : '停用后入群申请由 Telegram 管理员处理'}
                value={statusUpdate?.saving ? '正在保存…' : statusText}
                toggle
                active={!!group?.enabled}
                disabled={!group || Number(chatId) === 0 || statusLocked || statusUpdate?.saving}
                onClick={onToggleGroup}
              />
              {valueRow('join_gate_mode')}
            </SettingSection>
            <SettingSection title="验证内容">
              {valueRow('verification_mode')}
              <SettingRow icon={ListChecks} title="答题" description="抽题数量、最低答对题数和答题须知" value={quizSummary(values)} onClick={() => subPage.open('quiz')} />
              <SettingRow icon={FileQuestion} title="题库" description="管理当前群的验证题目，可导入导出" value="管理" onClick={() => subPage.open('questions')} />
              <SettingRow icon={RadioTower} title="加入频道" description="要求先加入指定频道或群组" value={enabled(values.require_channel_join) ? '已开启' : '已关闭'} onClick={() => subPage.open('channel')} />
            </SettingSection>
            <SettingSection title="时限">
              {valueRow('cooldown_minutes')}
              {valueRow('quiz_expires_minutes')}
            </SettingSection>
            <SettingSection title="消息与通知">
              <SettingRow icon={MessageSquareText} title="消息" description="欢迎语与冷却期提示" value={`${filledCount(values, messageKeys)}/${messageKeys.length} 已设置`} onClick={() => subPage.open('messages')} />
              <SettingRow icon={BellRing} title="结果通知" description="验证成功、失败、超时后的群内与私聊通知" value={`已开启 ${enabledCount(values, notificationKeys)}/${notificationKeys.length}`} onClick={() => subPage.open('notifications')} />
            </SettingSection>
            <SettingSection title="防护">
              <SettingRow icon={ShieldAlert} title="防护" description="入群申请量告警与新成员观察" value={`已开启 ${enabledCount(values, protectionKeys)}/${protectionKeys.length}`} onClick={() => subPage.open('protection')} />
            </SettingSection>
          </>
        )}
        {subPage.page === 'quiz' && (
          <div className="setting-subpage">
            <SettingSection title="答题">
              {valueRow('quiz_count')}
              {valueRow('required_correct_count')}
              {valueRow('notice_content')}
            </SettingSection>
          </div>
        )}
        {subPage.page === 'channel' && (
          <div className="setting-subpage">
            <SettingSection title="加入频道" description={linkedId ? `本群已联动 ${linkedName || ''}（${linkedId}），开启验证时须使用此频道。` : ''}>
              <SettingRow
                icon={RadioTower}
                title="加入频道后验证"
                description="开启后，加入指定频道/群组和人机验证必须全部完成，执行顺序不限"
                value={enabled(values.require_channel_join) ? '已开启' : '已关闭'}
                toggle
                active={enabled(values.require_channel_join)}
                onClick={toggleChannelJoin}
              />
              {valueRow('required_channel_chat_id')}
              {valueRow('required_channel_url')}
            </SettingSection>
          </div>
        )}
        {subPage.page === 'messages' && (
          <div className="setting-subpage">
            <SettingSection title="消息">
              {messageKeys.map(valueRow)}
            </SettingSection>
          </div>
        )}
        {subPage.page === 'notifications' && (
          <div className="setting-subpage">
            {[['success', BellRing], ['failure', ShieldAlert], ['timeout', Timer]].map(([kind, Icon]) => (
              <SettingSection key={kind} title={`验证${notificationKindLabel(kind)}`}>
                {toggleRow(kind, 'group', Icon)}
                {messageRow(kind, 'group')}
                {toggleRow(kind, 'private', Icon)}
                {messageRow(kind, 'private')}
              </SettingSection>
            ))}
          </div>
        )}
        {subPage.page === 'protection' && (
          <div className="setting-subpage">
            <SettingSection title="防护">
              <PolicySetting kind="raid" chatId={chatId} values={values} onSaved={setValues} />
              <PolicySetting kind="observation" chatId={chatId} values={values} onSaved={setValues} />
            </SettingSection>
          </div>
        )}
      <SettingSheet
        open={!!editor}
        error={editor?.key === 'required_channel_chat_id' ? error : ''}
        title={editor?.title}
        description={editor?.description}
        type={editor?.type}
        options={editor?.options || []}
        value={editor ? values[editor.key] || '' : ''}
        renderPreview={editor?.key === 'notice_content' ? (draft) => (
          <section className="nm-notice-preview">
            <strong className="nm-form-list-title">预览</strong>
            <div className="markdown-body">
              <ReactMarkdown>{draft || '暂无答题须知内容'}</ReactMarkdown>
            </div>
          </section>
        ) : null}
        onClose={() => setEditor(null)}
        onConfirm={saveSetting}
      />
      </fieldset>
      <SettingSheet
        open={useLinked}
        title="使用联动频道验证"
        description={`开启后，验证目标将改为 ${linkedName || ''}（${linkedId}）。请确认加入链接指向该频道，私有频道请填写邀请链接。`}
        value={discussion?.username ? `https://t.me/${discussion.username}` : ''}
        renderFields={(draft, setDraft) => (
          <label className="nm-form-list nm-sheet-field-list">
            <span className="nm-form-list-title">加入链接</span>
            <input type="url" value={draft} onChange={(event) => setDraft(event.target.value)} placeholder="https://t.me/…" required />
          </label>
        )}
        confirmText="确认开启"
        onClose={() => setUseLinked(false)}
        onConfirm={enableLinkedChannel}
      />
      <VerificationSuccessEditor
        open={!!successEditor}
        editorKey={successEditor ? `${successEditor.kind}:${successEditor.target}` : ''}
        title={successEditor ? `${successEditor.target === 'group' ? '群内' : '私聊'}验证${notificationKindLabel(successEditor.kind)}消息` : ''}
        message={successEditor ? values[`verification_${successEditor.kind}_${successEditor.target}_message`] || '' : ''}
        buttons={successEditor ? parseButtons(values[`verification_${successEditor.kind}_${successEditor.target}_buttons`]) : []}
        onClose={() => setSuccessEditor(null)}
        onSave={saveNotification}
      />
    </div>
  )
}

const subPages = {
  quiz: { title: '答题' },
  questions: { title: '题库' },
  channel: { title: '加入频道' },
  messages: { title: '消息' },
  notifications: { title: '结果通知' },
  protection: { title: '防护' }
}

const messageKeys = ['welcome_message', 'group_welcome_message', 'group_cooldown_message']
const notificationKeys = ['success', 'failure', 'timeout'].flatMap((kind) => ['group', 'private'].map((target) => `verification_${kind}_${target}_enabled`))
const protectionKeys = ['raid_alert_enabled', 'observation_enabled']

function filledCount(values, keys) {
  return keys.filter((key) => String(values[key] || '').trim()).length
}

function enabledCount(values, keys) {
  return keys.filter((key) => enabled(values[key])).length
}

function quizSummary(values) {
  if (!values.quiz_count) return '未设置'
  return `抽 ${values.quiz_count} 题 · 答对 ${values.required_correct_count || 0} 题`
}

function notificationDescription(kind, target) {
  const when = { success: '验证全部完成后', failure: '最终验证未通过时', timeout: '验证链接到期后' }[kind]
  return `${when}${target === 'group' ? '在群内发送' : '发送私聊'}，30 秒后删除`
}

function displayValue(row, value) {
  if (!value) return '未设置'
  if (row.options) {
    return row.options.find((option) => option.value === value)?.label || value
  }
  if (row.key === 'required_correct_count') {
    return `${value} 题`
  }
  if (row.type === 'textarea') {
    return value.length > 18 ? `${value.slice(0, 18)}…` : value
  }
  return value
}

function enabled(value) {
  return ['1', 'true', 'yes', 'on'].includes(String(value || '').toLowerCase())
}

function notificationKindLabel(kind) {
  return { success: '成功', failure: '失败', timeout: '超时' }[kind] || kind
}

function parseButtons(value) {
  try {
    const result = JSON.parse(value || '[]')
    return Array.isArray(result) ? result : []
  } catch {
    return []
  }
}

function notificationMessageValue(values, kind, target) {
  const message = String(values[`verification_${kind}_${target}_message`] || '')
  const buttonCount = parseButtons(values[`verification_${kind}_${target}_buttons`]).length
  const summary = message.length > 12 ? `${message.slice(0, 12)}…` : message || '未设置'
  return buttonCount ? `${summary} · ${buttonCount} 个按钮` : summary
}
