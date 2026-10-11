import { useEffect, useState } from 'react'
import { Ban, Clock3, ShieldAlert, Terminal, Users } from 'lucide-react'
import { adminApi } from '../../api.js'
import { SettingRow, SettingSheet } from './SettingSheet.jsx'

const boolOptions = [
  { value: 1, label: '开启' },
  { value: 0, label: '关闭' }
]

const roleOptions = [
  { value: 'super_admin', label: '超级管理员' },
  { value: 'admin', label: '管理员' },
  { value: 'member', label: '普通用户' }
]

const warnActionOptions = [
  { value: 'temp_mute', label: '临时禁言' },
  { value: 'perm_mute', label: '永久禁言' },
  { value: 'kick', label: '踢出' },
  { value: 'ban', label: '踢出 + Ban' }
]

const dbanDeleteModeOptions = [
  { value: 'all', label: '所有消息', description: '使用 Telegram 原生能力删除该用户所有消息' },
  { value: 'days', label: '按天', description: '删除系统记录到的最近若干天消息' },
  { value: 'count', label: '按消息条数', description: '删除系统记录到的最近若干条消息' }
]

const reportNotifyModeOptions = [
  { value: 'private', label: '私信管理员', description: '向本群已配置的 Bot 管理员私信发送举报通知' },
  { value: 'group_mention', label: '群内 @ 管理', description: '在群内回复被举报消息并 @ 已配置管理员' },
  { value: 'both', label: '私信 + 群内', description: '同时私信管理员并在群内 @ 管理' }
]

const commandSections = [
  {
    key: 'mute',
    title: '/mute',
    actionName: '禁言',
    icon: Terminal,
    note: '支持回复消息执行禁言，也支持直接填写用户 ID、时长和原因。临时禁言最长 30 天。'
  },
  {
    key: 'warn',
    title: '/warn',
    actionName: '警告',
    icon: ShieldAlert,
    note: '支持回复消息或直接填写用户 ID 记录警告。达到设定次数后自动执行处罚，并重新开始累计。'
  },
  {
    key: 'ban',
    title: '/ban',
    actionName: '封禁用户',
    icon: Ban,
    note: '封禁指定用户。支持回复消息执行，也支持直接填写用户 ID 和原因。'
  },
  {
    key: 'dban',
    title: '/dban',
    actionName: '封禁并删除消息',
    icon: Ban,
    note: '封禁指定用户，并按后台配置删除消息。按天/条数模式只能删除系统记录到的消息。'
  },
  {
    key: 'kick',
    title: '/kick',
    actionName: '踢出用户',
    icon: Ban,
    note: '将指定用户踢出群，但不保留封禁状态。支持回复消息或填写用户 ID。'
  },
  {
    key: 'unmute',
    title: '/unmute',
    actionName: '解除禁言',
    icon: Terminal,
    note: '解除指定用户的禁言限制。支持回复消息或填写用户 ID。'
  },
  {
    key: 'unban',
    title: '/unban',
    actionName: '解除封禁',
    icon: Ban,
    note: '解除指定用户的封禁状态。支持回复消息或填写用户 ID。'
  },
  {
    key: 'unwarn',
    title: '/unwarn',
    actionName: '解除最近一次警告',
    icon: ShieldAlert,
    note: '移除指定用户最近一次警告记录。当前实现按累计次数回退一次。'
  },
  {
    key: 'report',
    title: '/report',
    actionName: '举报消息',
    icon: ShieldAlert,
    note: '仅回复消息时生效，可带原因，例如 /report ad。默认仅普通成员可用，管理员不会触发。'
  }
]

export default function CommandManager({ chatId = 0, group }) {
  const [settings, setSettings] = useState(defaultSettings())
  const [editor, setEditor] = useState(null)
  const [error, setError] = useState('')

  async function load() {
    const data = await adminApi.moderationCommands(chatId)
    setSettings(normalizeSettings(data))
  }

  useEffect(() => {
    setError('')
    load().catch((err) => setError(err.message))
  }, [chatId])

  async function saveValue(value) {
    const stringFields = new Set(['warn_action', 'dban_delete_mode', 'report_notify_mode'])
    const next = {
      ...settings,
      [editor.key]: editor.type === 'number'
        ? Math.max(Number(value || 1), 1)
        : stringFields.has(editor.key)
          ? value
          : Number(value)
    }
    const saved = await adminApi.saveModerationCommands(chatId, next)
    setSettings(normalizeSettings(saved))
    setEditor(null)
  }

  async function toggleValue(key) {
    const next = {
      ...settings,
      [key]: settings[key] ? 0 : 1
    }
    setError('')
    try {
      const saved = await adminApi.saveModerationCommands(chatId, next)
      setSettings(normalizeSettings(saved))
    } catch (err) {
      setError(err.message)
    }
  }

  async function toggleAllowedRole(commandKey, role) {
    const key = `${commandKey}_allowed_roles`
    const current = parseRoles(settings[key])
    const nextRoles = current.includes(role)
      ? current.filter((item) => item !== role)
      : [...current, role]
    if (!nextRoles.length) return
    const next = {
      ...settings,
      [key]: serializeRoles(nextRoles),
      [`${commandKey}_allow_members`]: nextRoles.includes('member') ? 1 : 0
    }
    if (commandKey === 'report') {
      next.report_allow_admins = nextRoles.includes('super_admin') || nextRoles.includes('admin') ? 1 : 0
      next.report_allow_members = nextRoles.includes('member') ? 1 : 0
    }
    setError('')
    try {
      const saved = await adminApi.saveModerationCommands(chatId, next)
      setSettings(normalizeSettings(saved))
    } catch (err) {
      setError(err.message)
    }
  }

  return (
    <div className="admin-page command-page">
      <header className="nm-manager-toolbar">
        <div className="nm-manager-title">
          <span className="nm-manager-mini-icon"><Terminal size={16} /></span>
          <span>
            <h1>指令管理</h1>
            <small>{group?.title || '当前群'} · 群内管理命令</small>
          </span>
        </div>
        <span className={hasEnabledCommand(settings) ? 'badge pass' : 'badge fail'}>
          {hasEnabledCommand(settings) ? '已启用' : '已停用'}
        </span>
      </header>
      {error && <p className="error-text">{error}</p>}
      {commandSections.map((command) => (
        <CommandSection
          command={command}
          key={command.key}
          settings={settings}
          setEditor={setEditor}
          toggleValue={toggleValue}
          toggleAllowedRole={toggleAllowedRole}
        />
      ))}
      <SettingSheet
        open={!!editor}
        title={editor?.title}
        description={editor?.description}
        type={editor?.type || 'select'}
        options={editor?.options || boolOptions}
        value={editor ? settings[editor.key] : 0}
        onClose={() => setEditor(null)}
        onConfirm={saveValue}
      />
    </div>
  )
}

function defaultSettings() {
  return {
    ...Object.fromEntries(commandSections.flatMap(({ key }) => [
      [`${key}_enabled`, 1],
      [`${key}_allow_members`, key === 'report' ? 1 : 0],
      [`${key}_allowed_roles`, key === 'report' ? 'member' : 'super_admin,admin']
    ])),
    report_allow_admins: 0,
    dban_delete_mode: 'all',
    dban_delete_days: 1,
    dban_delete_count: 20,
    report_notify_mode: 'private',
    warn_threshold: 3,
    warn_action: 'temp_mute',
    warn_action_duration_minutes: 10
  }
}

function normalizeSettings(data = {}) {
  const normalized = {
    // Keep the loaded version and row snapshot so saves can be applied as patches.
    ...data,
    ...defaultSettings(),
    warn_threshold: Math.max(Number(data.warn_threshold ?? 3), 1),
    warn_action: data.warn_action || 'temp_mute',
    warn_action_duration_minutes: Math.max(Number(data.warn_action_duration_minutes ?? 10), 1),
    report_allow_admins: Number(data.report_allow_admins ?? 0),
    dban_delete_mode: data.dban_delete_mode || 'all',
    dban_delete_days: Math.max(Number(data.dban_delete_days ?? 1), 1),
    dban_delete_count: Math.max(Number(data.dban_delete_count ?? 20), 1),
    report_notify_mode: data.report_notify_mode || 'private'
  }
  commandSections.forEach(({ key }) => {
    normalized[`${key}_enabled`] = Number(data[`${key}_enabled`] ?? 1)
    normalized[`${key}_allow_members`] = Number(data[`${key}_allow_members`] ?? 0)
    normalized[`${key}_allowed_roles`] = normalizeRolesValue(
      data[`${key}_allowed_roles`],
      key === 'report' ? 'member' : 'super_admin,admin',
      Number(data[`${key}_allow_members`] ?? (key === 'report' ? 1 : 0))
    )
  })
  return normalized
}

function warnActionLabel(value) {
  return warnActionOptions.find((item) => item.value === value)?.label || value
}

function dbanDeleteModeLabel(value) {
  return dbanDeleteModeOptions.find((item) => item.value === value)?.label || value
}

function reportNotifyModeLabel(value) {
  return reportNotifyModeOptions.find((item) => item.value === value)?.label || value
}

function parseRoles(value) {
  const allowed = new Set(roleOptions.map((item) => item.value))
  return String(value || '')
    .split(',')
    .map((item) => item.trim())
    .filter((item) => allowed.has(item))
}

function serializeRoles(values) {
  const set = new Set(values)
  return roleOptions.filter((item) => set.has(item.value)).map((item) => item.value).join(',')
}

function normalizeRolesValue(value, fallback, legacyAllowMembers = 0) {
  const roles = parseRoles(value)
  if (roles.length) return serializeRoles(roles)
  if (legacyAllowMembers) return 'super_admin,admin,member'
  return fallback
}

function rolesLabel(value) {
  const roles = parseRoles(value)
  if (roles.length === roleOptions.length) return '全部'
  return roleOptions.filter((item) => roles.includes(item.value)).map((item) => item.label).join('、') || '未配置'
}

function hasEnabledCommand(settings) {
  return commandSections.some(({ key }) => settings[`${key}_enabled`])
}

function CommandRoleRow({ value, commandTitle, onToggle }) {
  const roles = parseRoles(value)
  return (
    <div className="setting-row command-role-row">
      <span className="setting-icon"><Users size={18} /></span>
      <span className="setting-copy">
        <strong>谁可用</strong>
        <small>{commandTitle} 当前允许：{rolesLabel(value)}</small>
      </span>
      <span className="command-role-actions">
        {roleOptions.map((role) => (
          <button
            className={roles.includes(role.value) ? 'command-role-chip active' : 'command-role-chip'}
            type="button"
            key={role.value}
            onClick={() => onToggle(role.value)}
          >
            {role.label}
          </button>
        ))}
      </span>
    </div>
  )
}

function CommandSection({ command, settings, setEditor, toggleValue, toggleAllowedRole }) {
  const Icon = command.icon
  const enabledKey = `${command.key}_enabled`
  const rolesKey = `${command.key}_allowed_roles`
  return (
    <>
      <section className="section-band spam-note">
        <h2>{command.title}</h2>
        <p>{command.note}</p>
      </section>
      <section className="settings-list">
        <SettingRow
          icon={Icon}
          title={`${command.title} 指令`}
          description={`关闭后本群不会执行 ${command.title} ${command.actionName}指令`}
          value={settings[enabledKey] ? '已启用' : '已停用'}
          toggle
          active={!!settings[enabledKey]}
          onClick={() => toggleValue(enabledKey)}
        />
        <CommandRoleRow
          value={settings[rolesKey]}
          commandTitle={command.title}
          onToggle={(role) => toggleAllowedRole(command.key, role)}
        />
        {command.key === 'warn' && (
          <>
            <SettingRow
              icon={ShieldAlert}
              title="触发次数"
              description="用户累计多少次 warn 后触发处罚"
              value={`${settings.warn_threshold} 次`}
              onClick={() => setEditor({ key: 'warn_threshold', title: '触发次数', description: '达到该次数后执行下方配置的处罚，并清零重新累计。', type: 'number' })}
            />
            <SettingRow
              icon={Ban}
              title="触发处罚"
              description="累计警告达到触发次数后的自动处置"
              value={warnActionLabel(settings.warn_action)}
              onClick={() => setEditor({ key: 'warn_action', title: '触发处罚', description: '选择累计警告达到阈值后的处罚动作。', type: 'select', options: warnActionOptions })}
            />
            {settings.warn_action === 'temp_mute' && (
              <SettingRow
                icon={Clock3}
                title="禁言时间"
                description="触发临时禁言时持续多少分钟"
                value={`${settings.warn_action_duration_minutes} 分钟`}
                onClick={() => setEditor({ key: 'warn_action_duration_minutes', title: '禁言时间', description: '触发临时禁言时持续多少分钟。', type: 'number' })}
              />
            )}
          </>
        )}
        {command.key === 'dban' && (
          <>
            <SettingRow
              icon={Ban}
              title="删除消息范围"
              description="选择 /dban 封禁时要删除哪些消息"
              value={dbanDeleteModeLabel(settings.dban_delete_mode)}
              onClick={() => setEditor({ key: 'dban_delete_mode', title: '删除消息范围', description: '所有消息会使用 Telegram 原生全量删除；按天/条数仅作用于系统记录到的消息。', type: 'select', options: dbanDeleteModeOptions })}
            />
            {settings.dban_delete_mode === 'days' && (
              <SettingRow
                icon={Clock3}
                title="删除最近天数"
                description="删除系统记录到的最近多少天消息"
                value={`${settings.dban_delete_days} 天`}
                onClick={() => setEditor({ key: 'dban_delete_days', title: '删除最近天数', description: '仅删除 Bot 已记录到的目标用户消息。', type: 'number' })}
              />
            )}
            {settings.dban_delete_mode === 'count' && (
              <SettingRow
                icon={Clock3}
                title="删除最近条数"
                description="删除系统记录到的最近多少条消息"
                value={`${settings.dban_delete_count} 条`}
                onClick={() => setEditor({ key: 'dban_delete_count', title: '删除最近条数', description: '仅删除 Bot 已记录到的目标用户消息。', type: 'number' })}
              />
            )}
          </>
        )}
        {command.key === 'report' && (
          <>
            <SettingRow
              icon={ShieldAlert}
              title="举报通知方式"
              description="配置举报提交后如何推送给管理员"
              value={reportNotifyModeLabel(settings.report_notify_mode)}
              onClick={() => setEditor({ key: 'report_notify_mode', title: '举报通知方式', description: '私信和群内 @ 都使用“群组管理员”中配置且启用的用户 ID。', type: 'select', options: reportNotifyModeOptions })}
            />
          </>
        )}
      </section>
    </>
  )
}
