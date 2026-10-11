import { useEffect, useMemo, useState } from 'react'
import { Clock3, Link2, Users } from 'lucide-react'
import { adminApi } from '../../api.js'
import { SettingRow, SettingSheet } from './SettingSheet.jsx'

const strategies = [
  { value: 'observe', label: '观察并通知' },
  { value: 'warn', label: '记录警告' },
  { value: 'temp_mute', label: '临时禁言' }
]
const policies = {
  raid: {
    title: '入群申请量告警', icon: Users, enabled: 'raid_alert_enabled',
    numbers: [['raid_window_seconds', '申请统计窗口（秒）', 10, 3600, '60'], ['raid_threshold', '申请告警门槛', 2, 1000, '20']]
  },
  observation: {
    title: '新成员观察', icon: Clock3, enabled: 'observation_enabled', action: 'observation_action', mute: 'observation_mute_minutes',
    numbers: [['observation_minutes', '新成员观察期（分钟）', 1, 1440, '10'], ['observation_rate_per_minute', '每分钟发言上限', 1, 1000, '5']],
    toggles: [['observation_link_enabled', '观察期链接检测', '1']]
  },
  duplicate: {
    title: '重复链接内容检测', icon: Link2, enabled: 'duplicate_ad_enabled', action: 'duplicate_ad_action', mute: 'duplicate_ad_mute_minutes',
    numbers: [['duplicate_ad_threshold', '十分钟内重复内容门槛', 2, 100, '3']]
  }
}

export default function PolicySetting({ kind, chatId, values: sharedValues, onSaved }) {
  const [loaded, setLoaded] = useState(null)
  const [open, setOpen] = useState(false)
  const [error, setError] = useState('')
  const policy = policies[kind]
  const values = sharedValues ?? loaded

  useEffect(() => {
    if (sharedValues !== undefined) return
    const controller = new AbortController()
    setLoaded(null)
    setError('')
    setOpen(false)
    adminApi.groupSettings(chatId, controller.signal).then((data) => {
      if (!controller.signal.aborted) setLoaded(data)
    }).catch((err) => { if (!controller.signal.aborted) setError(err.message) })
    return () => controller.abort()
  }, [chatId, sharedValues])

  const initial = useMemo(() => {
    const draft = { [policy.enabled]: values?.[policy.enabled] ?? '0' }
    for (const [key, , , , fallback] of policy.numbers) draft[key] = values?.[key] ?? fallback
    for (const [key, , fallback] of policy.toggles || []) draft[key] = values?.[key] ?? fallback
    if (policy.action) draft[policy.action] = values?.[policy.action] ?? 'observe'
    if (policy.mute) draft[policy.mute] = values?.[policy.mute] ?? '10'
    return draft
  }, [policy, values])

  async function save(draft) {
    const numbers = [...policy.numbers, ...(policy.mute ? [[policy.mute, '禁言时长（分钟）', 1, 43200]] : [])]
    for (const [key, label, min, max] of numbers) {
      const value = Number(draft[key])
      if (!Number.isInteger(value) || value < min || value > max) throw new Error(`${label}必须是 ${min} 至 ${max} 之间的整数`)
    }
    const next = { ...values, ...draft }
    await adminApi.saveGroupSettings(chatId, next)
    if (sharedValues === undefined) setLoaded(next)
    onSaved?.(next)
    setOpen(false)
  }

  return <>
    <fieldset disabled={values?._version === undefined} className="policy-setting-entry">
      <SettingRow icon={policy.icon} title={policy.title} value={values?._version === undefined ? '未加载' : values[policy.enabled] === '1' ? '已开启' : '已关闭'} onClick={() => setOpen(true)} />
    </fieldset>
    {error && <p className="error-text">{error}</p>}
    <SettingSheet open={open} title={policy.title} value={initial} confirmText="保存" onClose={() => setOpen(false)} onConfirm={save}
      sheetClassName="policy-settings-sheet"
      renderFields={(draft, setDraft) => {
        const change = (key, value) => setDraft((current) => ({ ...current, [key]: String(value) }))
        const enabled = draft[policy.enabled] === '1'
        const toggle = (key, label, focus = false) => {
          const checked = draft[key] === '1'
          return <label className="nm-form-item policy-toggle" key={key}>
            <span>{label}</span>
            <span className={checked ? 'nm-switch active' : 'nm-switch'} aria-hidden="true"><i /></span>
            <input className="policy-toggle-input" type="checkbox" autoFocus={focus} checked={checked} onChange={(event) => change(key, event.target.checked ? '1' : '0')} />
          </label>
        }
        const number = ([key, label, min, max]) => <label className="nm-form-item" key={key}>
          <span>{label}</span><input type="number" min={min} max={max} step="1" required value={draft[key]} onChange={(event) => change(key, event.target.value)} />
        </label>
        return <div className="nm-form-list policy-settings-fields">
          {toggle(policy.enabled, '启用', true)}
          <fieldset disabled={!enabled}>
            {policy.numbers.map(number)}
            {(policy.toggles || []).map(([key, label]) => toggle(key, label))}
            {policy.action && <label className="nm-form-item"><span>命中策略</span><select aria-label="命中策略" value={draft[policy.action]} onChange={(event) => change(policy.action, event.target.value)}>
              {strategies.map((strategy) => <option key={strategy.value} value={strategy.value}>{strategy.label}</option>)}
            </select></label>}
            {policy.mute && draft[policy.action] === 'temp_mute' && number([policy.mute, '禁言时长（分钟）', 1, 43200])}
          </fieldset>
        </div>
      }} />
  </>
}
