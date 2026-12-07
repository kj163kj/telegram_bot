import { useEffect, useMemo, useState } from 'react'
import {
  BarChart3,
  CalendarClock,
  Check,
  Clock3,
  FileText,
  Hash,
  Heart,
  Image,
  Link2,
  MessageCircle,
  Mic,
  Music,
  Pin,
  Plus,
  Save,
  ShieldCheck,
  Smile,
  Tags,
  Trash2,
  UserPlus,
  Video,
  X
} from 'lucide-react'
import { adminApi } from '../../api.js'
import { DialogBackdrop, DialogPresence } from './DialogPresence.jsx'

const weekdayOptions = [
  { value: 1, label: '一' },
  { value: 2, label: '二' },
  { value: 3, label: '三' },
  { value: 4, label: '四' },
  { value: 5, label: '五' },
  { value: 6, label: '六' },
  { value: 7, label: '日' }
]

const permissionOptions = [
  { key: 'can_send_messages', label: '发送消息', icon: MessageCircle },
  { key: 'can_send_audios', label: '发送音频', icon: Music },
  { key: 'can_send_documents', label: '发送文档', icon: FileText },
  { key: 'can_send_photos', label: '发送图片', icon: Image },
  { key: 'can_send_videos', label: '发送视频', icon: Video },
  { key: 'can_send_video_notes', label: '发送视频消息', icon: Video },
  { key: 'can_send_voice_notes', label: '发送语音消息', icon: Mic },
  { key: 'can_send_other_messages', label: '发送贴纸和 GIF', icon: Smile },
  { key: 'can_send_polls', label: '发送投票', icon: BarChart3 },
  { key: 'can_add_web_page_previews', label: '创建链接预览', icon: Link2 },
  { key: 'can_change_info', label: '编辑群信息', icon: Tags },
  { key: 'can_invite_users', label: '邀请用户', icon: UserPlus },
  { key: 'can_pin_messages', label: '置顶消息', icon: Pin },
  { key: 'can_manage_topics', label: '管理话题', icon: Hash }
]

const defaultPermissions = {
  can_send_messages: true,
  can_send_audios: false,
  can_send_documents: true,
  can_send_photos: true,
  can_send_videos: true,
  can_send_video_notes: false,
  can_send_voice_notes: false,
  can_send_other_messages: true,
  can_send_polls: false,
  can_add_web_page_previews: false,
  can_change_info: false,
  can_invite_users: true,
  can_pin_messages: false,
  can_manage_topics: false
}

function blankTask(chatId) {
  return {
    chat_id: chatId,
    name: '',
    active: 1,
    start_time: '23:00',
    end_time: '08:00',
    weekdays: [1, 2, 3, 4, 5, 6, 7],
    timezone_offset_minutes: 480,
    permissions: { ...defaultPermissions },
    trigger_message: '',
    release_message: '',
    note: ''
  }
}

export default function ScheduledRestrictionManager({ chatId = 0, group }) {
  const [items, setItems] = useState([])
  const [editor, setEditor] = useState(null)
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)

  async function load() {
    const data = await adminApi.scheduledRestrictions(chatId)
    setItems(data.items || [])
  }

  useEffect(() => {
    setError('')
    load().catch((err) => setError(err.message))
  }, [chatId])

  useEffect(() => {
    if (!editor) return
    function handleKeyDown(event) {
      if (event.key === 'Escape') setEditor(null)
    }
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [editor])

  async function toggleTask(task) {
    setError('')
    try {
      const data = await adminApi.toggleScheduledRestriction(task.id, !task.active)
      const next = data.item || { ...task, active: task.active ? 0 : 1 }
      setItems((rows) => rows.map((item) => Number(item.id) === Number(task.id) ? next : item))
    } catch (err) {
      setError(err.message)
    }
  }

  async function deleteTask(task) {
    if (!window.confirm('删除这条定时限制？')) return
    setError('')
    try {
      await adminApi.deleteScheduledRestriction(task.id)
      setItems((rows) => rows.filter((item) => Number(item.id) !== Number(task.id)))
      setEditor(null)
    } catch (err) {
      setError(err.message)
    }
  }

  async function saveTask(event) {
    event.preventDefault()
    const payload = normalizeEditor(editor)
    setSaving(true)
    setError('')
    try {
      if (editor.id) {
        await adminApi.updateScheduledRestriction(editor.id, { ...payload, expected_version: editor.version })
      } else {
        await adminApi.createScheduledRestriction(chatId, payload)
      }
      setEditor(null)
      await load()
    } catch (err) {
      setError(err.message)
    } finally {
      setSaving(false)
    }
  }

  const enabledCount = useMemo(() => items.filter((item) => item.active).length, [items])

  return (
    <div className="admin-page restriction-page">
      <header className="nm-manager-toolbar">
        <div className="nm-manager-title">
          <span className="nm-manager-mini-icon"><CalendarClock size={16} /></span>
          <span>
            <h1>定时限制</h1>
            <small>{group?.title || '当前群'} · Telegram 群权限计划</small>
          </span>
        </div>
        <button className="primary-button compact" type="button" onClick={() => setEditor(blankTask(chatId))}>
          <Plus size={15} /> 新增
        </button>
      </header>

      <section className="section-band restriction-summary">
        <h2>计划状态</h2>
        <p>{items.length ? `共 ${items.length} 个任务，${enabledCount} 个已启用。任务生效时 Bot 会调用 Telegram API 修改群默认成员权限。` : '还没有任务，新增一个时间段后即可自动执行。'}</p>
      </section>

      {error && <p className="error-text">{error}</p>}

      <section className="settings-list restriction-task-list">
        {items.map((task) => (
          <article className="question-card keyword-card nm-question-item restriction-card" key={task.id}>
            <header>
              <span className="question-index-icon"><CalendarClock size={15} /></span>
              <strong>{task.name}</strong>
              <span className={task.active ? 'badge pass' : 'badge fail'}>{task.active ? '启用' : '停用'}</span>
            </header>
            <div className="restriction-card-meta">
              <span><Clock3 size={13} /> {task.start_time} - {task.end_time}</span>
              <span>{weekdayText(task.weekdays)}</span>
              <span>UTC{offsetText(task.timezone_offset_minutes)}</span>
            </div>
            <div className="restriction-permission-preview">
              {permissionOptions.filter((option) => !task.permissions?.[option.key]).slice(0, 6).map((option) => (
                <span className="answer-chip" key={option.key}>{option.label}</span>
              ))}
              {permissionOptions.filter((option) => !task.permissions?.[option.key]).length > 6 && <span className="answer-chip">更多限制</span>}
              {permissionOptions.every((option) => task.permissions?.[option.key]) && <span className="answer-chip active">全部允许</span>}
            </div>
            {task.trigger_message && <p className="keyword-reply-preview"><MessageCircle size={13} /> <strong>生效：</strong>{task.trigger_message}</p>}
            {task.release_message && <p className="keyword-reply-preview"><MessageCircle size={13} /> <strong>解除：</strong>{task.release_message}</p>}
            {task.note && <p className="keyword-reply-preview">{task.note}</p>}
            <footer>
              <button className="secondary-button compact" type="button" onClick={() => setEditor(copyTask(task))}>编辑</button>
              <button className={task.active ? 'nm-toggle-row active compact-toggle' : 'nm-toggle-row compact-toggle'} type="button" role="switch" aria-checked={!!task.active} aria-label={`启用定时限制「${task.name || '未命名'}」`} title={task.active ? '停用' : '启用'} onClick={() => toggleTask(task)}>
                <span className="nm-switch" aria-hidden="true"><i /></span>
              </button>
            </footer>
          </article>
        ))}
      </section>

      <DialogPresence open={!!editor}>{editor && (
        <TaskEditor
          task={editor}
          saving={saving}
          onChange={setEditor}
          onClose={() => setEditor(null)}
          onDelete={editor.id ? () => deleteTask(editor) : null}
          onSave={saveTask}
        />
      )}</DialogPresence>
    </div>
  )
}

function TaskEditor({ task, saving, onChange, onClose, onDelete, onSave }) {
  return (
    <DialogBackdrop className="sheet-backdrop keyword-backdrop restriction-backdrop" onMouseDown={onClose}>
      <form className="setting-sheet question-sheet keyword-sheet restriction-sheet" role="dialog" aria-modal="true" aria-label={task.id ? '编辑定时限制' : '新增定时限制'} onSubmit={onSave} onMouseDown={(event) => event.stopPropagation()}>
        <header>
          <div>
            <h2>{task.id ? '编辑定时限制' : '新增定时限制'}</h2>
            <p>设置时间段和允许发送的消息类型。</p>
          </div>
          <button className="icon-button" type="button" onClick={onClose} title="关闭"><X size={18} /></button>
        </header>

        <section className="nm-form-list">
          <strong className="nm-form-list-title">基本</strong>
          <label className="nm-form-item nm-form-item-input">
            <span><strong>任务名称</strong><small>后台列表显示的名称</small></span>
            <input value={task.name} placeholder="例如：夜间静默" onChange={(event) => onChange({ ...task, name: event.target.value })} />
          </label>
          <label className="nm-form-item nm-form-item-input keyword-textarea-item">
            <span><strong>备注</strong><small>可选，仅后台展示</small></span>
            <textarea rows="2" value={task.note || ''} onChange={(event) => onChange({ ...task, note: event.target.value })} />
          </label>
        </section>

        <button className={task.active ? 'nm-toggle-row active' : 'nm-toggle-row'} type="button" onClick={() => onChange({ ...task, active: task.active ? 0 : 1 })}>
          <span className="nm-toggle-copy"><strong>启用任务</strong><small>{task.active ? '到点自动执行' : '暂不参与定时限制'}</small></span>
          <span className="nm-switch" aria-hidden="true"><i /></span>
        </button>

        <section className="nm-form-list restriction-weekdays">
          <strong className="nm-form-list-title">时间</strong>
          <div className="restriction-time-grid">
            <label className="nm-form-item nm-form-item-input">
              <span><strong>开始时间</strong><small>按下方时区计算</small></span>
              <input type="time" value={task.start_time} onChange={(event) => onChange({ ...task, start_time: event.target.value })} />
            </label>
            <label className="nm-form-item nm-form-item-input">
              <span><strong>结束时间</strong><small>可跨午夜</small></span>
              <input type="time" value={task.end_time} onChange={(event) => onChange({ ...task, end_time: event.target.value })} />
            </label>
          </div>
          <div className="restriction-weekday-list" role="group" aria-label="重复">
            {weekdayOptions.map((day) => {
              const active = (task.weekdays || []).map(Number).includes(day.value)
              return (
                <button
                  className={active ? 'restriction-weekday active' : 'restriction-weekday'}
                  type="button"
                  key={day.value}
                  onClick={() => onChange({ ...task, weekdays: toggleInList(task.weekdays, day.value) })}
                >
                  {day.label}
                </button>
              )
            })}
          </div>
          <label className="nm-form-item nm-form-item-input">
            <span><strong>时区偏移</strong><small>中国时间为 480 分钟</small></span>
            <input type="number" min="-720" max="840" step="30" value={task.timezone_offset_minutes} onChange={(event) => onChange({ ...task, timezone_offset_minutes: event.target.value })} />
          </label>
        </section>

        <section className="nm-form-list restriction-permission-list">
          <strong className="nm-form-list-title">限制内容 · 允许群成员...</strong>
          <div className="restriction-permission-grid">
            {permissionOptions.map((option) => (
              <PermissionRow
                key={option.key}
                option={option}
                active={!!task.permissions?.[option.key]}
                onClick={() => onChange({
                  ...task,
                  permissions: {
                    ...task.permissions,
                    [option.key]: !task.permissions?.[option.key]
                  }
                })}
              />
            ))}
          </div>
        </section>

        <section className="nm-form-list">
          <strong className="nm-form-list-title">提示消息</strong>
          <label className="nm-form-item nm-form-item-input keyword-textarea-item">
            <span><strong>生效后触发消息</strong><small>支持 Telegram HTML，以及 {'{task_name}'} {'{start_time}'} {'{end_time}'}；留空不发送</small></span>
            <textarea rows="3" value={task.trigger_message || ''} placeholder={'定时限制“{task_name}”已生效'} onChange={(event) => onChange({ ...task, trigger_message: event.target.value })} />
          </label>
          <label className="nm-form-item nm-form-item-input keyword-textarea-item">
            <span><strong>解除后触发消息</strong><small>支持 Telegram HTML，以及 {'{task_name}'} {'{start_time}'} {'{end_time}'}；留空不发送</small></span>
            <textarea rows="3" value={task.release_message || ''} placeholder={'定时限制“{task_name}”已解除'} onChange={(event) => onChange({ ...task, release_message: event.target.value })} />
          </label>
        </section>

        <div className="keyword-sheet-actions restriction-sheet-actions">
          {onDelete && <button className="secondary-button danger compact" type="button" onClick={onDelete}><Trash2 size={15} /> 删除</button>}
          <button className="primary-button" type="submit" disabled={saving}>
            {saving ? <Check size={16} /> : <Save size={16} />} 保存任务
          </button>
        </div>
      </form>
    </DialogBackdrop>
  )
}

function PermissionRow({ option, active, onClick }) {
  const Icon = option.icon || ShieldCheck
  return (
    <button className="restriction-permission-row" type="button" aria-pressed={active} onClick={onClick}>
      <span className="setting-icon"><Icon size={15} /></span>
      <strong>{option.label}</strong>
      <span className={active ? 'nm-switch active' : 'nm-switch'} aria-hidden="true"><i /></span>
    </button>
  )
}

function normalizeEditor(task) {
  return {
    name: String(task.name || '').trim(),
    active: Number(task.active ? 1 : 0),
    start_time: task.start_time || '00:00',
    end_time: task.end_time || '23:59',
    weekdays: (task.weekdays || []).map(Number),
    timezone_offset_minutes: Number(task.timezone_offset_minutes || 480),
    permissions: { ...defaultPermissions, ...(task.permissions || {}) },
    trigger_message: String(task.trigger_message || '').trim(),
    release_message: String(task.release_message || '').trim(),
    note: task.note || ''
  }
}

function copyTask(task) {
  return {
    ...task,
    weekdays: [...(task.weekdays || [])],
    permissions: { ...defaultPermissions, ...(task.permissions || {}) }
  }
}

function toggleInList(values = [], value) {
  const set = new Set(values.map(Number))
  if (set.has(value)) set.delete(value)
  else set.add(value)
  return [...set].sort((left, right) => left - right)
}

function weekdayText(values = []) {
  const days = values.map(Number)
  if (days.length === 7) return '每天'
  if ([1, 2, 3, 4, 5].every((day) => days.includes(day)) && days.length === 5) return '工作日'
  if ([6, 7].every((day) => days.includes(day)) && days.length === 2) return '周末'
  return weekdayOptions.filter((day) => days.includes(day.value)).map((day) => day.label).join('、') || '未选择'
}

function offsetText(value = 480) {
  const minutes = Number(value || 0)
  const sign = minutes >= 0 ? '+' : '-'
  const abs = Math.abs(minutes)
  const hour = String(Math.floor(abs / 60)).padStart(2, '0')
  const minute = String(abs % 60).padStart(2, '0')
  return `${sign}${hour}:${minute}`
}
