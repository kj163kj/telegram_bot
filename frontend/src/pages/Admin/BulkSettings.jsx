import { useEffect, useRef, useState } from 'react'
import { Check, ListChecks, RefreshCw } from 'lucide-react'
import { adminApi } from '../../api.js'

const labels = {
  quiz_count: '题目数量', required_correct_count: '最低答对数量', pass_rate: '通过比例', cooldown_minutes: '验证失败冷却时间', quiz_expires_minutes: '验证有效期',
  welcome_message: '私聊验证邀请', group_welcome_message: '群内验证邀请', group_cooldown_message: '群内冷却提醒', notice_content: '答题须知', verification_mode: '验证模式',
  leave_notice_enabled: '退群提醒', leave_notice_template: '退群提醒内容', leave_ban_enabled: '退群封禁', leave_ban_duration_minutes: '退群封禁时长',
  require_channel_join: '要求加入频道', required_channel_chat_id: '验证频道', required_channel_url: '频道链接',
  raid_alert_enabled: '入群申请量告警', raid_window_seconds: '申请统计窗口', raid_threshold: '申请告警门槛',
  observation_enabled: '新成员观察', observation_minutes: '新成员观察期', observation_link_enabled: '观察期链接检测', observation_rate_per_minute: '观察期每分钟上限', observation_action: '新成员命中策略', observation_mute_minutes: '观察规则禁言时长',
  duplicate_ad_enabled: '重复链接内容检测', duplicate_ad_threshold: '重复内容门槛', duplicate_ad_action: '重复内容命中策略', duplicate_ad_mute_minutes: '重复内容禁言时长'
}
function labelFor(key) {
  const notice = /^verification_(success|failure|timeout)_(group|private)_(enabled|message|buttons)$/.exec(key)
  if (!notice) return labels[key] || key
  return `${{ success: '验证成功', failure: '验证失败', timeout: '验证超时' }[notice[1]]}${notice[2] === 'group' ? '群内' : '私聊'}${{ enabled: '通知', message: '通知内容', buttons: '通知按钮' }[notice[3]]}`
}

export default function BulkSettings({ groups }) {
  const [defaults, setDefaults] = useState(null)
  const [ids, setIds] = useState([])
  const [keys, setKeys] = useState([])
  const [preview, setPreview] = useState(null)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const guard = useRef(false)
  useEffect(() => { const controller = new AbortController(); adminApi.groupSettings(0, controller.signal).then(setDefaults).catch((err) => { if (!controller.signal.aborted) setError(err.message) }); return () => controller.abort() }, [])
  function toggle(value, values, setter) { setPreview(null); setter(values.includes(value) ? values.filter((item) => item !== value) : [...values, value]) }
  async function run(operation) { if (guard.current) return; guard.current = true; setBusy(true); setError(''); try { await operation() } catch (err) { setError(err.message) } finally { guard.current = false; setBusy(false) } }
  async function apply() {
    if (!window.confirm('将预览中的群配置恢复为当前全局默认值？')) return
    await run(async () => { await adminApi.applyBulkSettings({ chat_ids: ids, keys, defaults_version: preview.defaults_version, versions: Object.fromEntries(preview.items.map((item) => [item.chat_id, item.version])) }); setPreview(null) })
  }
  return <div className="admin-page bulk-settings-page">
    <header className="nm-manager-toolbar"><div className="nm-manager-title"><ListChecks size={18} /><span><h1>批量恢复默认配置</h1><small>全局</small></span></div></header>{error && <p className="error-text">{error}</p>}
    <fieldset disabled={busy || !defaults} style={{ border: 0, padding: 0 }}>
      <section className="nm-form-list"><h2 className="nm-form-list-title">群组</h2>{groups.filter((group) => Number(group.chat_id) < 0).map((group) => <label key={group.chat_id} className="nm-form-item"><input type="checkbox" checked={ids.includes(Number(group.chat_id))} onChange={() => toggle(Number(group.chat_id), ids, setIds)} /><span>{group.title || group.chat_id}</span></label>)}</section>
      <section className="nm-form-list"><h2 className="nm-form-list-title">配置项</h2>{Object.entries(defaults || {}).filter(([key]) => !key.startsWith('_')).map(([key, value]) => <label key={key} className="nm-form-item"><input type="checkbox" aria-label={labelFor(key)} checked={keys.includes(key)} onChange={() => toggle(key, keys, setKeys)} /><span>{labelFor(key)}<small>{String(value).slice(0, 120)}</small></span></label>)}</section>
      <button className="secondary-button" disabled={!ids.length || !keys.length} onClick={() => run(async () => setPreview(await adminApi.previewBulkSettings({ chat_ids: ids, keys })))}><RefreshCw size={16} />预览差异</button>
    </fieldset>
    {preview && <section className="table-list">{preview.items.map((item) => <article className="question-card" key={item.chat_id}><strong>{groups.find((group) => Number(group.chat_id) === item.chat_id)?.title || item.chat_id}</strong>{item.changes.length ? item.changes.map((change) => <p key={change.key} style={{ overflowWrap: 'anywhere', whiteSpace: 'pre-wrap' }}>{labelFor(change.key)}: {change.before} → {change.after}</p>) : <p>已继承默认值</p>}</article>)}<button className="primary-button" disabled={busy} onClick={apply}><Check size={16} />应用差异</button></section>}
  </div>
}
