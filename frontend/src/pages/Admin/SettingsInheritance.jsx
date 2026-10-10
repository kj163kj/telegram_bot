import { RotateCcw } from 'lucide-react'
import { useState } from 'react'
import { adminApi } from '../../api.js'

export default function SettingsInheritance({ chatId, values, onChange }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const keys = Object.entries(values._overrides || {}).filter(([, override]) => override).map(([key]) => key)
  async function restore() {
    if (busy || !window.confirm(`将 ${keys.length} 项群配置恢复为全局默认值？`)) return
    setBusy(true)
    setError('')
    try {
      await adminApi.restoreGroupDefaults(chatId, values, keys)
      onChange(await adminApi.groupSettings(chatId))
    } catch (err) { setError(err.message) } finally { setBusy(false) }
  }
  return <>
    <div className="nm-manager-toolbar">
      <span className="badge">{keys.length ? `${keys.length} 项群覆盖` : '继承全局默认值'}</span>
      <button type="button" className="secondary-button compact" disabled={busy || !keys.length || values._version === undefined} onClick={restore}><RotateCcw size={14} />恢复默认</button>
    </div>
    {error && <p className="error-text">{error}</p>}
  </>
}
