import { CheckCircle2, Plus, Trash2, X } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { DialogBackdrop, DialogPresence } from './DialogPresence.jsx'

export default function VerificationSuccessEditor(props) {
  return <DialogPresence open={props.open}>{props.open && <VerificationSuccessEditorBody {...props} />}</DialogPresence>
}

function VerificationSuccessEditorBody({
  open,
  title,
  editorKey = title,
  message,
  buttons,
  onClose,
  onSave,
  retentionSeconds = 30
}) {
  const [draftMessage, setDraftMessage] = useState(message || '')
  const [draftButtons, setDraftButtons] = useState(buttons || [])
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)
  const session = useRef(null)
  const submitting = useRef(false)

  useEffect(() => {
    if (!open) {
      session.current = null
      return
    }
    // Initialize a new editing session, not every freshly parsed buttons array.
    if (session.current && session.current.key === editorKey) return
    session.current = { key: editorKey }
    setDraftMessage(message || '')
    setDraftButtons(Array.isArray(buttons) ? buttons : [])
    setError('')
  }, [open, editorKey, message, buttons])

  if (!open) return null

  function requestClose() {
    if (!submitting.current) onClose()
  }

  function updateButton(index, key, value) {
    setDraftButtons((current) => current.map((button, buttonIndex) => (
      buttonIndex === index ? { ...button, [key]: value } : button
    )))
  }

  function addButton() {
    if (draftButtons.length >= 8) return
    setDraftButtons((current) => [...current, { text: '', url: '' }])
  }

  function removeButton(index) {
    setDraftButtons((current) => current.filter((_, buttonIndex) => buttonIndex !== index))
  }

  async function submit(event) {
    event.preventDefault()
    if (submitting.current) return
    const normalizedMessage = draftMessage.trim()
    const normalizedButtons = draftButtons.map((button) => ({
      text: String(button.text || '').trim(),
      url: String(button.url || '').trim()
    }))
    if (!normalizedMessage) {
      setError('消息内容不能为空')
      return
    }
    const incomplete = normalizedButtons.find((button) => !button.text || !button.url)
    if (incomplete) {
      setError('按钮文字和跳转链接都需要填写')
      return
    }
    if (normalizedButtons.some((button) => !validButtonUrl(button.url))) {
      setError('按钮链接必须使用 http://、https:// 或 tg://')
      return
    }
    submitting.current = true
    setSaving(true)
    setError('')
    try {
      await onSave(normalizedMessage, normalizedButtons)
    } catch (err) {
      setError(err.message)
    } finally {
      submitting.current = false
      setSaving(false)
    }
  }

  const content = (
    <DialogBackdrop className="sheet-backdrop setting-backdrop" onMouseDown={requestClose}>
      <form className="setting-sheet nm-setting-sheet verification-success-sheet" role="dialog" aria-modal="true" aria-label={title} data-draft-saving={saving || undefined} onSubmit={submit} onMouseDown={(event) => event.stopPropagation()}>
        <header className="nm-setting-sheet-header">
          <div>
            <h2>{title}</h2>
            <p>支持 Telegram HTML，以及 {'{username}'} {'{group_name}'} {'{user_id}'} {'{cooldown}'}</p>
          </div>
          <button className="icon-button" type="button" disabled={saving} onClick={requestClose} title="关闭"><X size={18} /></button>
        </header>
        <div className="nm-setting-sheet-body verification-success-body">
          <section className="nm-form-list">
            <label className="nm-form-item nm-form-item-input keyword-textarea-item">
              <span>
                <strong>消息内容</strong>
                <small>发送后保留 {retentionSeconds} 秒</small>
              </span>
              <textarea rows="5" maxLength="4096" value={draftMessage} onChange={(event) => setDraftMessage(event.target.value)} autoFocus />
            </label>
          </section>
          <section className="nm-form-list verification-success-buttons">
            <div className="nm-form-list-title keyword-button-title">
              <strong>跳转按钮</strong>
              <button className="secondary-button compact keyword-add-button" type="button" disabled={draftButtons.length >= 8} onClick={addButton}>
                <Plus size={14} />添加按钮
              </button>
            </div>
            {draftButtons.map((button, index) => (
              <div className="keyword-button-row" key={index}>
                <input maxLength="64" value={button.text} placeholder={`按钮 ${index + 1}`} onChange={(event) => updateButton(index, 'text', event.target.value)} />
                <input value={button.url} placeholder="https:// 或 tg://" onChange={(event) => updateButton(index, 'url', event.target.value)} />
                <button className="icon-button danger" type="button" onClick={() => removeButton(index)} title="删除按钮"><Trash2 size={18} /></button>
              </div>
            ))}
            {!draftButtons.length && <p className="verification-success-empty">未添加按钮</p>}
          </section>
          {!!draftButtons.length && (
            <section className="verification-success-preview">
              <strong className="nm-form-list-title">按钮预览</strong>
              <div>
                {draftButtons.map((button, index) => (
                  <span key={index}>{button.text || `按钮 ${index + 1}`}</span>
                ))}
              </div>
            </section>
          )}
          {error && <p className="error-text nm-setting-sheet-error">{error}</p>}
        </div>
        <footer className="nm-setting-sheet-actions">
          <button className="secondary-button" type="button" disabled={saving} onClick={requestClose}>取消</button>
          <button className="primary-button" type="submit" disabled={saving}>
            <CheckCircle2 size={17} />{saving ? '保存中...' : '保存设置'}
          </button>
        </footer>
      </form>
    </DialogBackdrop>
  )

  const modalRoot = typeof document === 'undefined' ? null : document.getElementById('admin-feature-modal-root')
  return modalRoot ? createPortal(content, modalRoot) : content
}

function validButtonUrl(value) {
  try {
    const url = new URL(value)
    return ['http:', 'https:', 'tg:'].includes(url.protocol)
  } catch {
    return false
  }
}
