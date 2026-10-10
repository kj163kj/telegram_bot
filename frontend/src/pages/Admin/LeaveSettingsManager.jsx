import { useEffect, useState } from 'react'
import { Ban, Clock3, LogOut, MessageSquareText } from 'lucide-react'
import { adminApi } from '../../api.js'
import { SettingRow, SettingSheet } from './SettingSheet.jsx'
import SettingsInheritance from './SettingsInheritance.jsx'

const editors = {
  leave_notice_template: {
    key: 'leave_notice_template',
    title: '退群提醒模板',
    description: '支持 Telegram HTML、{nickname} {username} {user_id} {group_name}',
    type: 'textarea'
  },
  leave_ban_duration_minutes: {
    key: 'leave_ban_duration_minutes',
    title: '退群封禁时长',
    description: '单位为分钟，填 0 表示永久封禁，最长 30 天',
    type: 'number'
  }
}

export default function LeaveSettingsManager({ chatId = 0, group }) {
  const [values, setValues] = useState({})
  const [editor, setEditor] = useState(null)
  const [error, setError] = useState('')

  useEffect(() => {
    setError('')
    const controller = new AbortController()
    adminApi.groupSettings(chatId, controller.signal).then(setValues).catch((err) => { if (!controller.signal.aborted) setError(err.message) })
    return () => controller.abort()
  }, [chatId])

  async function persist(next) {
    setError('')
    try {
      await adminApi.saveGroupSettings(chatId, next)
      setValues(next)
      return true
    } catch (err) {
      setError(err.message)
      return false
    }
  }

  async function toggle(key) {
    const active = enabled(values[key])
    await persist({ ...values, [key]: active ? '0' : '1' })
  }

  async function saveSetting(value) {
    if (!editor) return
    if (editor.key === 'leave_notice_template' && !String(value).trim()) {
      setError('退群提醒模板不能为空')
      return
    }
    if (editor.key === 'leave_ban_duration_minutes') {
      const minutes = Number(value)
      if (!Number.isInteger(minutes) || minutes < 0 || minutes > 43200) {
        setError('封禁时长必须是 0 至 43200 之间的整数分钟数')
        return
      }
      value = String(minutes)
    }
    if (await persist({ ...values, [editor.key]: value })) setEditor(null)
  }

  const noticeEnabled = enabled(values.leave_notice_enabled)
  const banEnabled = enabled(values.leave_ban_enabled)

  return (
    <div className="admin-page leave-settings-page">
      <header className="nm-manager-toolbar">
        <div className="nm-manager-title">
          <span className="nm-manager-mini-icon"><LogOut size={16} /></span>
          <span>
            <h1>退群相关设置</h1>
            <small>{group?.title || '默认题库'} · {group?.chat_id || 0}</small>
          </span>
        </div>
        <span className={noticeEnabled || banEnabled ? 'badge pass' : 'badge'}>{noticeEnabled || banEnabled ? '已配置' : '未启用'}</span>
      </header>

      {error && <p className="error-text">{error}</p>}
      <SettingsInheritance chatId={chatId} values={values} onChange={setValues} />
      <fieldset disabled={values._version === undefined} style={{ border: 0, padding: 0, margin: 0, minWidth: 0 }}>
      <div className="manager-layout single-column">
        <section className="settings-list">
          <div className="feature-intro compact-intro">
            <div className="feature-icon"><LogOut size={30} /></div>
            <h1>{group?.title || '默认题库'}</h1>
            <p>成员主动退出后的处理规则</p>
          </div>

          <SettingRow
            icon={MessageSquareText}
            title="发送退群提醒"
            description="成员主动退出后在群内发送一条提醒"
            value={noticeEnabled ? '已开启' : '已关闭'}
            toggle
            active={noticeEnabled}
            onClick={() => toggle('leave_notice_enabled')}
          />
          <SettingRow
            icon={MessageSquareText}
            title="退群提醒模板"
            description="自定义群内发送的提醒内容"
            value={shortText(values.leave_notice_template)}
            onClick={() => setEditor(editors.leave_notice_template)}
          />
          <SettingRow
            icon={Ban}
            title="退群后封禁"
            description="阻止主动退群的成员重新加入"
            value={banEnabled ? '已开启' : '已关闭'}
            toggle
            active={banEnabled}
            onClick={() => toggle('leave_ban_enabled')}
          />
          <SettingRow
            icon={Clock3}
            title="封禁时长"
            description="0 分钟代表永久封禁"
            value={formatDuration(values.leave_ban_duration_minutes)}
            onClick={() => setEditor(editors.leave_ban_duration_minutes)}
          />
        </section>
      </div>

      </fieldset>
      <SettingSheet
        open={!!editor}
        title={editor?.title}
        description={editor?.description}
        type={editor?.type}
        value={editor ? values[editor.key] || '' : ''}
        renderPreview={editor?.key === 'leave_notice_template' ? (draft) => (
          <section className="nm-notice-preview leave-template-preview">
            <strong className="nm-form-list-title">群内提醒预览</strong>
            <p>{renderTemplatePreview(draft, group?.title)}</p>
          </section>
        ) : null}
        onClose={() => setEditor(null)}
        onConfirm={saveSetting}
      />
    </div>
  )
}

function enabled(value) {
  return ['1', 'true', 'yes', 'on'].includes(String(value || '0').toLowerCase())
}

function shortText(value) {
  const text = String(value || '').replace(/\s+/g, ' ').trim()
  if (!text) return '未设置'
  return text.length > 18 ? `${text.slice(0, 18)}…` : text
}

function formatDuration(value) {
  const minutes = Number(value || 0)
  if (!minutes) return '永久'
  if (minutes % 1440 === 0) return `${minutes / 1440} 天`
  if (minutes % 60 === 0) return `${minutes / 60} 小时`
  return `${minutes} 分钟`
}

function renderTemplatePreview(template, groupName) {
  return String(template || '暂无提醒内容')
    .replaceAll('{nickname}', '示例用户')
    .replaceAll('{username}', '@example_user')
    .replaceAll('{user_id}', '5933044772')
    .replaceAll('{group_name}', groupName || '示例群组')
}
