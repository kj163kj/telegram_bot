import { useEffect, useState } from 'react'
import ReactMarkdown from 'react-markdown'
import { BellRing, Clock3, DoorOpen, FileText, Hash, Link2, ListChecks, MessageCircle, MessageSquareText, Power, RadioTower, ScrollText, ShieldAlert, ShieldCheck, Timer, Users } from 'lucide-react'
import { adminApi } from '../../api.js'
import { SettingRow, SettingSheet } from './SettingSheet.jsx'
import VerificationSuccessEditor from './VerificationSuccessEditor.jsx'
import SettingsInheritance from './SettingsInheritance.jsx'
import PolicySetting from './PolicySetting.jsx'
import QuestionManager from './QuestionManager.jsx'
import SectionTabs from './SectionTabs.jsx'

const tabs = [
  { key: 'settings', label: '验证设置', icon: ShieldCheck },
  { key: 'questions', label: '题库', icon: ListChecks }
]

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
  const [successEditor, setSuccessEditor] = useState(null)
  const [tab, setTab] = useState('settings')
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

  async function toggleChannelJoin() {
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

  return (
    <div className="admin-page">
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
      <SectionTabs label="入群相关设置分类" items={tabs} value={tab} onChange={setTab} />
      {error && <p className="error-text">{error}</p>}
      {statusUpdate?.error && <p className="error-text" role="alert">{statusUpdate.error}</p>}
      {tab === 'questions' && <QuestionManager chatId={chatId} group={group} embedded />}
      {tab === 'settings' && <SettingsInheritance chatId={chatId} values={values} onChange={setValues} />}
      <fieldset hidden={tab !== 'settings'} disabled={values._version === undefined} style={{ border: 0, padding: 0, margin: 0, minWidth: 0 }}>
      <div className="manager-layout single-column">
        <section className="settings-list">
          <div className="feature-intro compact-intro">
            <div className="feature-icon"><Users size={30} /></div>
            <h1>{group?.title || '默认题库'}</h1>
            <p>{group?.chat_id || 0}</p>
          </div>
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
          {settingRows.slice(0, 4).map((row) => (
            <SettingRow
              key={row.key}
              icon={row.icon}
              title={row.title}
              description={row.description}
              value={displayValue(row, values[row.key])}
              onClick={() => setEditor(row)}
            />
          ))}
          <SettingRow
            icon={RadioTower}
            title="加入频道后验证"
            description="开启后，加入指定频道/群组和人机验证必须全部完成，执行顺序不限"
            value={enabled(values.require_channel_join) ? '已开启' : '已关闭'}
            toggle
            active={enabled(values.require_channel_join)}
            onClick={toggleChannelJoin}
          />
          {settingRows.slice(4).map((row) => (
            <SettingRow
              key={row.key}
              icon={row.icon}
              title={row.title}
              description={row.description}
              value={displayValue(row, values[row.key])}
              onClick={() => setEditor(row)}
            />
          ))}
          <PolicySetting kind="raid" chatId={chatId} values={values} onSaved={setValues} />
          <PolicySetting kind="observation" chatId={chatId} values={values} onSaved={setValues} />
          <SettingRow
            icon={BellRing}
            title="群内验证成功通知"
            description="验证全部完成后在群内发送，30 秒后删除"
            value={enabled(values.verification_success_group_enabled) ? '已开启' : '已关闭'}
            toggle
            active={enabled(values.verification_success_group_enabled)}
            onClick={() => toggleNotification('success', 'group')}
          />
          <SettingRow
            icon={MessageSquareText}
            title="群内成功消息"
            description="单独设置群内模板与跳转按钮"
            value={successMessageValue(values, 'group')}
            onClick={() => setSuccessEditor({ kind: 'success', target: 'group' })}
          />
          <SettingRow
            icon={BellRing}
            title="私聊验证成功通知"
            description="验证全部完成后发送私聊，30 秒后删除"
            value={enabled(values.verification_success_private_enabled) ? '已开启' : '已关闭'}
            toggle
            active={enabled(values.verification_success_private_enabled)}
            onClick={() => toggleNotification('success', 'private')}
          />
          <SettingRow
            icon={MessageCircle}
            title="私聊成功消息"
            description="单独设置私聊模板与跳转按钮"
            value={successMessageValue(values, 'private')}
            onClick={() => setSuccessEditor({ kind: 'success', target: 'private' })}
          />
          <SettingRow
            icon={ShieldAlert}
            title="群内验证失败通知"
            description="最终验证未通过时在群内发送，30 秒后删除"
            value={enabled(values.verification_failure_group_enabled) ? '已开启' : '已关闭'}
            toggle
            active={enabled(values.verification_failure_group_enabled)}
            onClick={() => toggleNotification('failure', 'group')}
          />
          <SettingRow
            icon={MessageSquareText}
            title="群内失败消息"
            description="单独设置群内失败模板与跳转按钮"
            value={notificationMessageValue(values, 'failure', 'group')}
            onClick={() => setSuccessEditor({ kind: 'failure', target: 'group' })}
          />
          <SettingRow
            icon={ShieldAlert}
            title="私聊验证失败通知"
            description="最终验证未通过时发送私聊，30 秒后删除"
            value={enabled(values.verification_failure_private_enabled) ? '已开启' : '已关闭'}
            toggle
            active={enabled(values.verification_failure_private_enabled)}
            onClick={() => toggleNotification('failure', 'private')}
          />
          <SettingRow
            icon={MessageCircle}
            title="私聊失败消息"
            description="单独设置私聊失败模板与跳转按钮"
            value={notificationMessageValue(values, 'failure', 'private')}
            onClick={() => setSuccessEditor({ kind: 'failure', target: 'private' })}
          />
          <SettingRow
            icon={ShieldAlert}
            title="群内验证超时通知"
            description="验证链接到期后在群内发送，30 秒后删除"
            value={enabled(values.verification_timeout_group_enabled) ? '已开启' : '已关闭'}
            toggle
            active={enabled(values.verification_timeout_group_enabled)}
            onClick={() => toggleNotification('timeout', 'group')}
          />
          <SettingRow
            icon={MessageSquareText}
            title="群内超时消息"
            description="单独设置群内超时模板与跳转按钮"
            value={notificationMessageValue(values, 'timeout', 'group')}
            onClick={() => setSuccessEditor({ kind: 'timeout', target: 'group' })}
          />
          <SettingRow
            icon={ShieldAlert}
            title="私聊验证超时通知"
            description="验证链接到期后发送私聊，30 秒后删除"
            value={enabled(values.verification_timeout_private_enabled) ? '已开启' : '已关闭'}
            toggle
            active={enabled(values.verification_timeout_private_enabled)}
            onClick={() => toggleNotification('timeout', 'private')}
          />
          <SettingRow
            icon={MessageCircle}
            title="私聊超时消息"
            description="单独设置私聊超时模板与跳转按钮"
            value={notificationMessageValue(values, 'timeout', 'private')}
            onClick={() => setSuccessEditor({ kind: 'timeout', target: 'private' })}
          />
        </section>
      </div>
      <SettingSheet
        open={!!editor}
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

function successMessageValue(values, target) {
  return notificationMessageValue(values, 'success', target)
}

function notificationMessageValue(values, kind, target) {
  const message = String(values[`verification_${kind}_${target}_message`] || '')
  const buttonCount = parseButtons(values[`verification_${kind}_${target}_buttons`]).length
  const summary = message.length > 12 ? `${message.slice(0, 12)}…` : message || '未设置'
  return buttonCount ? `${summary} · ${buttonCount} 个按钮` : summary
}
