import { useEffect, useRef, useState } from 'react'
import { Check, RefreshCw } from 'lucide-react'
import { adminApi } from '../../api.js'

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
  return <div className="admin-page">
    <h1>批量恢复默认配置</h1>{error && <p className="error-text">{error}</p>}
    <fieldset disabled={busy || !defaults} style={{ border: 0, padding: 0 }}>
      <section className="nm-form-list"><h2>群组</h2>{groups.filter((group) => Number(group.chat_id) < 0).map((group) => <label key={group.chat_id} className="nm-form-item"><input type="checkbox" checked={ids.includes(Number(group.chat_id))} onChange={() => toggle(Number(group.chat_id), ids, setIds)} />{group.title || group.chat_id}</label>)}</section>
      <section className="nm-form-list"><h2>配置项</h2>{Object.entries(defaults || {}).filter(([key]) => !key.startsWith('_')).map(([key, value]) => <label key={key} className="nm-form-item" style={{ overflowWrap: 'anywhere' }}><input type="checkbox" checked={keys.includes(key)} onChange={() => toggle(key, keys, setKeys)} /><span>{key}<small>{String(value).slice(0, 120)}</small></span></label>)}</section>
      <button className="secondary-button" disabled={!ids.length || !keys.length} onClick={() => run(async () => setPreview(await adminApi.previewBulkSettings({ chat_ids: ids, keys })))}><RefreshCw size={16} />预览差异</button>
    </fieldset>
    {preview && <section className="table-list">{preview.items.map((item) => <article className="question-card" key={item.chat_id}><strong>{groups.find((group) => Number(group.chat_id) === item.chat_id)?.title || item.chat_id}</strong>{item.changes.length ? item.changes.map((change) => <p key={change.key} style={{ overflowWrap: 'anywhere', whiteSpace: 'pre-wrap' }}>{change.key}: {change.before} → {change.after}</p>) : <p>已继承默认值</p>}</article>)}<button className="primary-button" disabled={busy} onClick={apply}><Check size={16} />应用差异</button></section>}
  </div>
}
