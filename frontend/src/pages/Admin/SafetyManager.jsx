import { useEffect, useRef, useState } from 'react'
import { Clock3, Link2, ShieldAlert, ShieldCheck, Users } from 'lucide-react'
import { adminApi } from '../../api.js'
import { SettingRow, SettingSheet } from './SettingSheet.jsx'

const fields = [
  ['raid_window_seconds', '申请统计窗口', 10, 3600, '秒'], ['raid_threshold', '申请告警门槛', 2, 1000, '人'],
  ['observation_minutes', '新成员观察期', 1, 1440, '分钟'], ['observation_rate_per_minute', '观察期每分钟上限', 1, 1000, '条'],
  ['observation_mute_minutes', '观察规则禁言时长', 1, 43200, '分钟'], ['duplicate_ad_threshold', '重复链接内容门槛', 2, 100, '条']
]
const strategies = [{ value: 'observe', label: '观察并通知' }, { value: 'warn', label: '记录警告' }, { value: 'temp_mute', label: '临时禁言' }]

export default function SafetyManager({ chatId, group }) {
  const [values, setValues] = useState(null)
  const [protection, setProtection] = useState(null)
  const [editor, setEditor] = useState(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [capabilities, setCapabilities] = useState(null)
  const [capabilityError, setCapabilityError] = useState('')
  const guard = useRef(false)
  useEffect(() => {
    const controller = new AbortController()
    Promise.all([adminApi.groupSettings(chatId, controller.signal), adminApi.protection(chatId, controller.signal)]).then(([settings, state]) => { if (!controller.signal.aborted) { setValues(settings); setProtection(state) } }).catch((err) => { if (err.name !== 'AbortError') setError(err.message) })
    if (chatId !== 0) adminApi.groupCapabilities(chatId, controller.signal).then(setCapabilities).catch((err) => { if (!controller.signal.aborted) setCapabilityError(err.message) })
    return () => controller.abort()
  }, [chatId])
  async function run(operation) {
    if (guard.current) return
    guard.current = true; setBusy(true); setError('')
    try { await operation() } catch (err) { setError(err.message); throw err } finally { guard.current = false; setBusy(false) }
  }
  async function change(key, value) {
    await run(async () => { const next = { ...values, [key]: String(value) }; await adminApi.saveGroupSettings(chatId, next); setValues(next); setEditor(null) })
  }
  async function protect() {
    await run(async () => { const data = await adminApi.setProtection(chatId, !protection.active, protection.version); setProtection(data) })
  }
  const click = (operation) => operation().catch(() => {})
  return <div className="admin-page">
    <header className="nm-manager-toolbar"><div className="nm-manager-title"><ShieldCheck size={18} /><span><h1>群安全</h1><small>{group?.title || '默认配置'}</small></span></div></header>
    {error && <p className="error-text">{error}</p>}
    {capabilityError && <p className="error-text">{capabilityError}</p>}
    {capabilities?.available && <section className="table-list"><strong>Bot 群权限 · {capabilities.is_forum ? '话题群' : capabilities.type}</strong>{[['can_delete_messages', '删除消息'], ['can_restrict_members', '限制成员'], ['can_invite_users', '批准入群'], ['can_manage_topics', '管理话题']].map(([key, label]) => <div className="table-row" key={key}><span>{label}</span><span className={capabilities[key] ? 'badge pass' : 'badge fail'}>{capabilities[key] ? '已授权' : '未授权'}</span></div>)}</section>}
    {!values || !protection ? <p className="muted">正在读取配置...</p> : <fieldset disabled={busy} style={{ border: 0, padding: 0, margin: 0, minWidth: 0 }}>
      {chatId !== 0 && <section className="settings-list"><SettingRow icon={ShieldAlert} title="临时答题保护" value={protection.active ? `截至 ${new Date(protection.until_at).toLocaleTimeString()}` : '未启用'} toggle active={!!protection.active} onClick={() => click(protect)} /><small>{protection.active ? '当前申请使用完整答题验证' : ''}</small></section>}
      <section className="settings-list">
        {[[ 'raid_alert_enabled', '入群申请量告警', Users ], ['observation_enabled', '新成员观察', Clock3], ['observation_link_enabled', '观察期链接检测', Link2], ['duplicate_ad_enabled', '重复链接内容检测', Link2]].map(([key, title, icon]) => <SettingRow key={key} icon={icon} title={title} value={values[key] === '1' ? '已开启' : '已关闭'} toggle active={values[key] === '1'} onClick={() => click(() => change(key, values[key] === '1' ? '0' : '1'))} />)}
        {fields.map(([key, title, min, max, unit]) => <SettingRow key={key} icon={Clock3} title={title} value={`${values[key]} ${unit}`} onClick={() => setEditor({ key, title, min, max, type: 'number' })} />)}
        {[[ 'observation_action', '新成员命中策略' ], ['duplicate_ad_action', '重复内容命中策略' ]].map(([key, title]) => <SettingRow key={key} icon={ShieldCheck} title={title} value={strategies.find((item) => item.value === values[key])?.label} onClick={() => setEditor({ key, title, type: 'select' })} />)}
      </section>
    </fieldset>}
    <SettingSheet open={!!editor} title={editor?.title} type={editor?.type} value={values?.[editor?.key] || ''} options={strategies} onClose={() => setEditor(null)} onConfirm={async (value) => { if (editor.type === 'number' && (!Number.isInteger(Number(value)) || Number(value) < editor.min || Number(value) > editor.max)) throw new Error(`请输入 ${editor.min} 至 ${editor.max} 之间的整数`); await change(editor.key, value) }} />
  </div>
}
