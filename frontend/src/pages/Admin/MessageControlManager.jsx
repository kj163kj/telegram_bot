import { useEffect, useState } from 'react'
import {
  BarChart3,
  Bot,
  Clock3,
  FileText,
  Hash,
  Image,
  Link2,
  MessageCircle,
  Mic,
  Music,
  Pin,
  Send,
  ShieldAlert,
  Smile,
  Terminal,
  Trash2,
  UserPlus,
  Users,
  Video,
  X
} from 'lucide-react'
import { adminApi } from '../../api.js'
import { SettingRow, SettingSheet } from './SettingSheet.jsx'
import PolicySetting from './PolicySetting.jsx'
import { DialogBackdrop, DialogPresence } from './DialogPresence.jsx'

const commandModes = [
  { value: 'off', label: '关闭', description: '保留所有指令消息' },
  { value: 'managed', label: '仅删除 nmVerify 的指令', description: '删除 /mute、/ban、/report 等本 Bot 指令' },
  { value: 'managed_and_unaddressed', label: '删除 nmVerify 和未指定机器人的指令', description: '保留明确发送给其他机器人的指令' },
  { value: 'all', label: '删除所有指令消息', description: '删除所有以 / 开头的指令消息' }
]

const autoDeleteTypes = [
  { key: 'service_join', label: '入群系统消息', icon: Users },
  { key: 'service_other', label: '其他服务消息', icon: ShieldAlert },
  { key: 'links', label: '含链接消息', icon: Link2 },
  { key: 'custom_emoji', label: '含自定义表情消息', icon: Smile },
  { key: 'photo', label: '图片', icon: Image },
  { key: 'animation', label: 'GIF', icon: Image },
  { key: 'sticker', label: '贴纸', icon: Smile },
  { key: 'premium_sticker', label: 'Premium 专享贴纸', icon: Smile },
  { key: 'video', label: '视频', icon: Video },
  { key: 'video_note', label: '视频消息', icon: Video },
  { key: 'voice', label: '语音消息', icon: Mic },
  { key: 'bot', label: '通过机器人发送的消息', icon: Bot },
  { key: 'story', label: '故事', icon: Clock3 },
  { key: 'external_reply', label: '外部引用消息', icon: MessageCircle },
  { key: 'contact', label: '联系人卡片', icon: UserPlus },
  { key: 'document', label: '文件', icon: FileText },
  { key: 'audio', label: '音频', icon: Music },
  { key: 'poll', label: '投票', icon: BarChart3 },
  { key: 'location', label: '位置与场所', icon: Pin }
]

const weightRows = [
  { key: 'text', label: '文本', icon: FileText },
  { key: 'media', label: '媒体', icon: Image },
  { key: 'file', label: '文件', icon: FileText },
  { key: 'voice', label: '语音', icon: Mic },
  { key: 'sticker', label: '贴纸', icon: Smile }
]

const weightOptions = [1, 2, 3, 4, 5, 8, 10].map((value) => ({
  value: String(value),
  label: `${value} 倍`,
  description: `计为 ${value} 条普通文本消息`
}))

const numericEditors = {
  auto_delete_long_text_length: { title: '长文本字数', description: '达到该字数时视为长文本，范围 100 至 10000', min: 100, max: 10000 },
  long_text_action_duration_seconds: { title: '长消息处罚时长', description: '临时禁言时长，范围 60 秒至 30 天', min: 60, max: 2592000 },
  rate_limit_window_seconds: { title: '统计窗口', description: '统计最近多少秒内的消息，范围 10 至 3600 秒', min: 10, max: 3600 },
  rate_limit_max_weight: { title: '最大消息权重', description: '窗口内允许的累计消息权重，范围 1 至 1000', min: 1, max: 1000 },
  rate_limit_restrict_seconds: { title: '限制时长', description: '超限后禁言时长，范围 60 秒至 30 天', min: 60, max: 2592000 }
}

const longTextActions = [
  { value: 'none', label: '不额外处罚', description: '仅删除超长消息并发送回复' },
  { value: 'warn', label: '只警告', description: '记录一次警告，不限制发言' },
  { value: 'temp_mute', label: '临时禁言', description: '按设定时长限制发言' },
  { value: 'kick', label: '踢出', description: '移出群组，之后可重新加入' },
  { value: 'perm_mute', label: '永久禁言', description: '持续限制发言，直到管理员解除' },
  { value: 'ban', label: '封禁', description: '封禁用户并禁止再次加入' }
]

const defaultLongTextReply = '🗑 <b>已删除超长消息</b>\n用户：{username}\nID: {user_id}\n原因：<i>消息超过长度限制</i>'
const defaultRateLimitReply = '🔇 <b>已限制发言</b>\n用户：{username}\nID: {user_id}\n时长：<b>{duration}</b>\n原因：<i>发言频率过高</i>'

// Second-level detail views are rendered as dialogs; this maps each view to
// its dialog title.
const detailDialogs = {
  channel_identity: '频道身份发送限制',
  long_message: '长消息发送限制',
  auto_delete: '自动删除',
  rate_limit: '发言频率限制'
}

export default function MessageControlManager({ chatId = 0, group }) {
  const [settings, setSettings] = useState(null)
  const [view, setView] = useState('overview')
  const [editor, setEditor] = useState(null)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    setView('overview')
    setEditor(null)
    setError('')
    adminApi.messageControl(chatId).then(setSettings).catch((err) => setError(err.message))
  }, [chatId])

  async function persist(next) {
    setSaving(true)
    setError('')
    try {
      const result = await adminApi.saveMessageControl(chatId, next)
      setSettings(result)
      return true
    } catch (err) {
      setError(err.message)
      return false
    } finally {
      setSaving(false)
    }
  }

  async function toggle(key) {
    if (!settings || saving) return
    const active = !!settings[key]
    await persist({ ...settings, [key]: active ? 0 : 1 })
  }

  async function toggleType(key) {
    if (!settings || saving) return
    const active = !!settings.auto_delete_types?.[key]
    await persist({
      ...settings,
      auto_delete_types: { ...settings.auto_delete_types, [key]: !active }
    })
  }

  async function saveEditor(value) {
    if (!editor || !settings) return
    let next = { ...settings }
    if (editor.kind === 'command') {
      next.command_delete_mode = value
    } else if (editor.kind === 'weight') {
      next.rate_weights = { ...settings.rate_weights, [editor.key]: Number(value) }
    } else if (editor.kind === 'action' || editor.kind === 'reply') {
      next[editor.key] = value
    } else if (editor.kind === 'whitelist') {
      const parsed = parseChannelIds(value)
      if (parsed.error) {
        setError(parsed.error)
        return
      }
      next.channel_whitelist = parsed.items
    } else {
      const number = Number(value)
      if (!Number.isInteger(number) || number < editor.min || number > editor.max) {
        setError(`${editor.title}必须是 ${editor.min} 至 ${editor.max} 之间的整数`)
        return
      }
      next[editor.key] = number
    }
    if (await persist(next)) setEditor(null)
  }

  function openEditor(nextEditor) {
    setError('')
    setEditor(nextEditor)
  }

  function openDetail(nextView) {
    setError('')
    setView(nextView)
  }

  function closeDetail() {
    setView('overview')
    setError('')
  }

  if (!settings) {
    return <div className="admin-page"><p className="muted">正在读取消息管控设置...</p>{error && <p className="error-text">{error}</p>}</div>
  }

  return (
    <div className="admin-page message-control-page">
      <header className="nm-manager-toolbar">
        <div className="nm-manager-title">
          <span className="nm-manager-mini-icon"><ShieldAlert size={16} /></span>
          <span>
            <h1>消息管控</h1>
            <small>{group?.title || '默认题库'} · {group?.chat_id || 0}</small>
          </span>
        </div>
        <span className={controlEnabled(settings) ? 'badge pass' : 'badge'}>{controlEnabled(settings) ? '已配置' : '未启用'}</span>
      </header>

      {error && (
        <div className="message-control-feedback error">
          <ShieldAlert size={16} />
          <span>{error}</span>
        </div>
      )}
      {view === 'overview' && <Overview settings={settings} chatId={chatId} onView={openDetail} onCommand={() => openEditor(commandEditor(settings))} />}

      <MessageControlSheet open={view !== 'overview'} title={detailDialogs[view]} onClose={closeDetail}>
        {view === 'channel_identity' && <ChannelIdentityDetail settings={settings} saving={saving} onToggleType={toggleType} onEdit={openEditor} />}
        {view === 'long_message' && <LongMessageDetail settings={settings} saving={saving} onToggleType={toggleType} onEdit={openEditor} />}
        {view === 'auto_delete' && <AutoDeleteDetail settings={settings} saving={saving} onToggle={toggle} onToggleType={toggleType} onEdit={openEditor} />}
        {view === 'rate_limit' && <RateLimitDetail settings={settings} saving={saving} onToggle={toggle} onEdit={openEditor} />}
      </MessageControlSheet>

      <SettingSheet
        open={!!editor}
        title={editor?.title}
        description={editor?.description}
        type={editor?.type || 'text'}
        options={editor?.options || []}
        value={editor?.value ?? ''}
        error={editor ? error : ''}
        onClose={() => { setEditor(null); setError('') }}
        onConfirm={saveEditor}
      />
    </div>
  )
}

function Overview({ settings, chatId, onView, onCommand }) {
  return (
    <div className="manager-layout single-column message-control-overview">
      <section className="settings-list">
        <div className="feature-intro compact-intro">
          <div className="feature-icon"><ShieldAlert size={30} /></div>
          <h1>消息发送限制</h1>
          <p>自动删除、指令清理与发言频率规则</p>
        </div>
        <SettingRow
          icon={Send}
          title="频道身份发送限制"
          description={settings.channel_whitelist.length ? `${settings.channel_whitelist.length} 个频道在白名单中` : '限制外部频道身份发送消息'}
          value={settings.auto_delete_types?.sender_chat ? '已开启' : '已关闭'}
          onClick={() => onView('channel_identity')}
        />
        <SettingRow
          icon={FileText}
          title="长消息发送限制"
          description={`达到 ${settings.auto_delete_long_text_length} 字时删除`}
          value={settings.auto_delete_types?.long_text ? '已开启' : '已关闭'}
          onClick={() => onView('long_message')}
        />
        <SettingRow
          icon={Trash2}
          title="按消息类型自动删除"
          description={`${enabledTypeCount(settings.auto_delete_types)} 个消息类型已选中`}
          value={settings.auto_delete_enabled ? '已开启' : '已关闭'}
          onClick={() => onView('auto_delete')}
        />
        <SettingRow
          icon={Terminal}
          title="删除指令消息"
          description="控制群内指令消息是否保留，指令清理会跳过 /dban。"
          value={commandModeLabel(settings.command_delete_mode)}
          onClick={onCommand}
        />
        <SettingRow
          icon={Clock3}
          title="发言频率限制"
          description={`最近 ${settings.rate_limit_window_seconds} 秒最多 ${settings.rate_limit_max_weight} 权重`}
          value={settings.rate_limit_enabled ? '已开启' : '已关闭'}
          onClick={() => onView('rate_limit')}
        />
        <PolicySetting key={chatId} kind="duplicate" chatId={chatId} />
      </section>
    </div>
  )
}

function LongMessageDetail({ settings, saving, onToggleType, onEdit }) {
  return (
    <>
      <section className="settings-list">
        <SettingRow
          icon={FileText}
          title="限制长消息发送"
          description="删除达到设定字数的文本和媒体说明"
          value={settings.auto_delete_types?.long_text ? '已开启' : '已关闭'}
          toggle
          active={!!settings.auto_delete_types?.long_text}
          onClick={() => !saving && onToggleType('long_text')}
        />
        <SettingRow
          icon={Hash}
          title="长消息判定字数"
          description="文本或媒体说明达到该字数时删除"
          value={`${settings.auto_delete_long_text_length} 字`}
          onClick={() => onEdit(numberEditor('auto_delete_long_text_length', settings))}
        />
        <SettingRow
          icon={ShieldAlert}
          title="触发处罚"
          description="超长消息删除后执行的额外动作"
          value={longTextActionLabel(settings.long_text_action)}
          onClick={() => onEdit(actionEditor('long_text_action', '触发处罚', '选择删除超长消息后的额外处置', settings.long_text_action))}
        />
        {settings.long_text_action === 'temp_mute' && (
          <SettingRow
            icon={Clock3}
            title="处罚时长"
            value={durationText(settings.long_text_action_duration_seconds)}
            onClick={() => onEdit(numberEditor('long_text_action_duration_seconds', settings))}
          />
        )}
        <SettingRow
          icon={MessageCircle}
          title="触发回复"
          description="删除超长消息后发送的模板"
          value="已配置"
          onClick={() => onEdit(replyEditor('long_text_reply', '长消息触发回复', settings.long_text_reply || defaultLongTextReply))}
        />
      </section>
      <p className="message-control-note">支持 100 至 10000 字。该限制独立运行，不受“按消息类型自动删除”总开关影响。</p>
    </>
  )
}

function ChannelIdentityDetail({ settings, saving, onToggleType, onEdit }) {
  return (
    <>
      <section className="settings-list">
        <SettingRow
          icon={Send}
          title="限制频道身份发送"
          description="删除外部频道身份发送到群内的消息"
          value={settings.auto_delete_types?.sender_chat ? '已开启' : '已关闭'}
          toggle
          active={!!settings.auto_delete_types?.sender_chat}
          onClick={() => !saving && onToggleType('sender_chat')}
        />
        <SettingRow
          icon={Hash}
          title="频道白名单"
          description="白名单频道不受此限制"
          value={settings.channel_whitelist.length ? `${settings.channel_whitelist.length} 个频道` : '未设置'}
          onClick={() => onEdit(whitelistEditor(settings))}
        />
      </section>
      <p className="message-control-note">每行填写一个 Telegram 频道 ID。群匿名管理员以本群身份发送的消息不会被当作外部频道消息删除。</p>
    </>
  )
}

function AutoDeleteDetail({ settings, saving, onToggle, onToggleType, onEdit }) {
  return (
    <>
      <section className="settings-list">
        <SettingRow
          icon={Trash2}
          title="自动删除"
          description="删除命中的消息类型"
          value={settings.auto_delete_enabled ? '已开启' : '已关闭'}
          toggle
          active={!!settings.auto_delete_enabled}
          onClick={() => onToggle('auto_delete_enabled')}
        />
      </section>

      <p className="message-control-note">Bot 需要拥有删除消息权限。这里只处理下方选中的普通消息和群服务消息类型。</p>

      <strong className="message-control-section-label">自动删除以下类型的消息</strong>
      <section className="settings-list message-control-toggle-list">
        {autoDeleteTypes.map((item) => (
          <SettingRow
            key={item.key}
            icon={item.icon}
            title={item.label}
            value={settings.auto_delete_types?.[item.key] ? '已开启' : '已关闭'}
            toggle
            active={!!settings.auto_delete_types?.[item.key]}
            onClick={() => !saving && onToggleType(item.key)}
          />
        ))}
      </section>
    </>
  )
}

function RateLimitDetail({ settings, saving, onToggle, onEdit }) {
  return (
    <>
      <section className="settings-list">
        <SettingRow
          icon={Clock3}
          title="发言频率限制"
          description="仅限制普通群成员，管理员不受影响"
          value={settings.rate_limit_enabled ? '已开启' : '已关闭'}
          toggle
          active={!!settings.rate_limit_enabled}
          onClick={() => onToggle('rate_limit_enabled')}
        />
      </section>

      <p className="message-control-note">窗口内累计权重超过限制时，当前消息会被删除，成员会被临时限制发言。</p>

      <strong className="message-control-section-label">选项</strong>
      <section className="settings-list message-control-toggle-list">
        <SettingRow
          icon={MessageCircle}
          title="操作时发送提示消息"
          value={settings.rate_limit_notify ? '已开启' : '已关闭'}
          toggle
          active={!!settings.rate_limit_notify}
          onClick={() => onToggle('rate_limit_notify')}
        />
        <SettingRow
          icon={Image}
          title="将媒体组视为一条消息"
          description="同一媒体组只累计一次权重"
          value={settings.rate_limit_media_group_as_one ? '已开启' : '已关闭'}
          toggle
          active={!!settings.rate_limit_media_group_as_one}
          onClick={() => onToggle('rate_limit_media_group_as_one')}
        />
        <SettingRow
          icon={MessageCircle}
          title="触发回复"
          description="达到频率上限后发送的模板"
          value={settings.rate_limit_notify ? '已配置' : '已关闭'}
          onClick={() => onEdit(replyEditor('rate_limit_reply', '频率限制触发回复', settings.rate_limit_reply || defaultRateLimitReply))}
        />
      </section>

      <strong className="message-control-section-label">限制参数</strong>
      <section className="settings-list">
        <SettingRow icon={Clock3} title="统计窗口" value={`${settings.rate_limit_window_seconds} 秒`} onClick={() => onEdit(numberEditor('rate_limit_window_seconds', settings))} />
        <SettingRow icon={Hash} title="最大消息权重" value={String(settings.rate_limit_max_weight)} onClick={() => onEdit(numberEditor('rate_limit_max_weight', settings))} />
        <SettingRow icon={ShieldAlert} title="限制时长" value={durationText(settings.rate_limit_restrict_seconds)} onClick={() => onEdit(numberEditor('rate_limit_restrict_seconds', settings))} />
      </section>

      <strong className="message-control-section-label">按类型设置消息权重</strong>
      <section className="settings-list">
        {weightRows.map((item) => (
          <SettingRow
            key={item.key}
            icon={item.icon}
            title={item.label}
            value={`${settings.rate_weights[item.key] || 1} 倍`}
            onClick={() => !saving && onEdit(weightEditor(item, settings))}
          />
        ))}
      </section>
      <p className="message-control-note">例如媒体权重设为 2，则一条图片、视频或 GIF 相当于两条普通文本消息。</p>
    </>
  )
}

function MessageControlSheet(props) {
  return <DialogPresence open={props.open}>{props.open && <MessageControlSheetBody {...props} />}</DialogPresence>
}

function MessageControlSheetBody({ open, title, onClose, children }) {
  if (!open) return null
  return (
    <DialogBackdrop className="sheet-backdrop message-control-backdrop" onMouseDown={onClose}>
      <div
        className="setting-sheet nm-setting-sheet message-control-sheet"
        role="dialog"
        aria-modal="true"
        aria-label={title}
        onMouseDown={(event) => event.stopPropagation()}
      >
        <header className="nm-setting-sheet-header">
          <div>
            <h2>{title}</h2>
          </div>
          <button className="icon-button" type="button" title="关闭" onClick={onClose}><X size={18} /></button>
        </header>
        <div className="nm-setting-sheet-body message-control-sheet-body">{children}</div>
      </div>
    </DialogBackdrop>
  )
}

function commandEditor(settings) {
  return {
    kind: 'command',
    key: 'command_delete_mode',
    title: '删除指令消息',
    description: '选择群内指令消息的清理范围',
    type: 'select',
    options: commandModes,
    value: settings.command_delete_mode
  }
}

function whitelistEditor(settings) {
  return {
    kind: 'whitelist',
    key: 'channel_whitelist',
    title: '频道白名单',
    description: '每行填写一个频道 ID，最多 100 个',
    type: 'textarea',
    value: (settings.channel_whitelist || []).join('\n')
  }
}

function numberEditor(key, settings) {
  return { kind: 'number', key, type: 'number', value: String(settings[key]), ...numericEditors[key] }
}

function weightEditor(item, settings) {
  return {
    kind: 'weight',
    key: item.key,
    title: `${item.label}消息权重`,
    description: '设置该类型消息占用的频率额度',
    type: 'select',
    options: weightOptions,
    value: String(settings.rate_weights[item.key] || 1)
  }
}

function actionEditor(key, title, description, value) {
  return { kind: 'action', key, title, description, type: 'select', options: longTextActions, value: value || 'none' }
}

function replyEditor(key, title, value) {
  return { kind: 'reply', key, title, description: '支持 HTML，以及 {username}、{user_id}、{duration} 等变量', type: 'textarea', value: value || '' }
}

function longTextActionLabel(value) {
  return longTextActions.find((item) => item.value === value)?.label || '不额外处罚'
}

function parseChannelIds(value) {
  const values = String(value || '').split(/[\s,，]+/).filter(Boolean)
  const items = []
  for (const valueItem of values) {
    if (!/^-?\d+$/.test(valueItem)) return { error: `频道 ID“${valueItem}”格式不正确` }
    const id = Number(valueItem)
    if (!Number.isSafeInteger(id)) return { error: `频道 ID“${valueItem}”超出有效范围` }
    if (!items.includes(id)) items.push(id)
  }
  if (items.length > 100) return { error: '频道白名单最多保存 100 个频道' }
  return { items }
}

// Summary rows read like the other status values (已关闭), the option list keeps 关闭.
function commandModeLabel(value) {
  if (!value || value === 'off') return '已关闭'
  return commandModes.find((item) => item.value === value)?.label || '已关闭'
}

function enabledTypeCount(values = {}) {
  return autoDeleteTypes.filter((item) => !!values?.[item.key]).length
}

function controlEnabled(settings) {
  return !!settings.auto_delete_types?.sender_chat || !!settings.auto_delete_types?.long_text || !!settings.auto_delete_enabled || settings.command_delete_mode !== 'off' || !!settings.rate_limit_enabled
}

function durationText(seconds) {
  const value = Number(seconds || 0)
  if (value % 3600 === 0) return `${value / 3600} 小时`
  if (value % 60 === 0) return `${value / 60} 分钟`
  return `${value} 秒`
}
