import { X } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { DialogBackdrop, DialogPresence } from './DialogPresence.jsx'

/**
 * Edits the Telegram app (api_id and api_hash) that the cleanup account and
 * the local Bot API server share. Both values are saved together, so a
 * different app replaces the old one in one step. The hash is never shown:
 * left empty, the saved one is kept.
 */
export default function TelegramAppSheet(props) {
  return <DialogPresence open={props.open}>{props.open && <TelegramAppBody {...props} />}</DialogPresence>
}

function TelegramAppBody({ apiID, hasHash, onClose, onSave }) {
  const [draft, setDraft] = useState({ api_id: apiID || '', api_hash: '' })
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)
  const busy = useRef(false)

  useEffect(() => {
    function handleKeyDown(event) {
      if (event.key === 'Escape' && !busy.current) onClose()
    }
    document.addEventListener('keydown', handleKeyDown)
    return () => document.removeEventListener('keydown', handleKeyDown)
  }, [onClose])

  async function submit(event) {
    event.preventDefault()
    if (busy.current) return
    const id = draft.api_id.trim()
    const hash = draft.api_hash.trim()
    if (!/^[1-9][0-9]*$/.test(id)) {
      setError('api_id 必须是正整数')
      return
    }
    if (!hash && !hasHash) {
      setError('请填写 api_hash')
      return
    }
    if (hash && !/^[0-9a-fA-F]{32}$/.test(hash)) {
      setError('api_hash 应为 32 位十六进制字符')
      return
    }
    busy.current = true
    setSaving(true)
    setError('')
    try {
      await onSave(hash ? { telegram_api_id: id, telegram_api_hash: hash } : { telegram_api_id: id })
    } catch (err) {
      setError(err.message)
    } finally {
      busy.current = false
      setSaving(false)
    }
  }

  const field = (key, title, props = {}) => (
    <label className="nm-form-list nm-sheet-field-list" key={key}>
      <span className="nm-form-list-title">{title}</span>
      <input value={draft[key]} autoComplete="off" onChange={(event) => setDraft({ ...draft, [key]: event.target.value })} {...props} />
    </label>
  )

  const sheet = (
    <DialogBackdrop className="sheet-backdrop setting-backdrop" onMouseDown={() => { if (!busy.current) onClose() }}>
      <form className="setting-sheet nm-setting-sheet" role="dialog" aria-modal="true" aria-label="Telegram API" data-draft-saving={saving || undefined} onSubmit={submit} onMouseDown={(event) => event.stopPropagation()}>
        <header className="nm-setting-sheet-header">
          <div>
            <h2>Telegram API</h2>
            <p>在 https://my.telegram.org/apps 申请。保存前会向 Telegram 校验；换成另一个应用的 api_id 时，清理账号会退出登录。</p>
          </div>
          <button className="icon-button" type="button" disabled={saving} onClick={onClose} title="关闭">
            <X size={18} />
          </button>
        </header>
        <div className="nm-setting-sheet-body">
          <fieldset disabled={saving} style={{ border: 0, margin: 0, padding: 0, minWidth: 0 }}>
            {field('api_id', 'api_id', { inputMode: 'numeric', placeholder: '例如 12345678', required: true, autoFocus: true })}
            {field('api_hash', 'api_hash', { type: 'password', placeholder: hasHash ? '已配置，留空则不修改' : '32 位十六进制字符', required: !hasHash })}
          </fieldset>
          {saving && <p className="captcha-config-status">正在向 Telegram 校验…</p>}
          {error && <p className="error-text nm-setting-sheet-error" role="alert">{error}</p>}
        </div>
        <footer className="nm-setting-sheet-actions">
          <button className="secondary-button" type="button" disabled={saving} onClick={onClose}>取消</button>
          <button className="primary-button" type="submit" disabled={saving}>保存</button>
        </footer>
      </form>
    </DialogBackdrop>
  )

  const modalRoot = typeof document === 'undefined' ? null : document.getElementById('admin-feature-modal-root')
  return modalRoot ? createPortal(sheet, modalRoot) : sheet
}
