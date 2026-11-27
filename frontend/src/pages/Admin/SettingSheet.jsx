import { Check, ChevronRight, X } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { DialogBackdrop, DialogPresence } from './DialogPresence.jsx'

export function ChoiceRow({ title, description, options, value, onChange }) {
  return (
    <div className="nm-choice-row">
      <span className="nm-choice-copy">
        <strong>{title}</strong>
        {description && <small>{description}</small>}
      </span>
      <div className="nm-choice-options" role="radiogroup" aria-label={title}>
        {options.map((option) => {
          const active = value === option.value
          return (
            <button
              className={active ? 'nm-choice-pill active' : 'nm-choice-pill'}
              key={option.value}
              type="button"
              role="radio"
              aria-checked={active}
              onClick={() => onChange(option.value)}
            >
              {active && <Check size={13} />}
              <span>{option.label}</span>
            </button>
          )
        })}
      </div>
    </div>
  )
}

export function SettingRow({ icon: Icon, title, description, value, onClick, danger = false, toggle = false, active = false, disabled = false }) {
  const className = [
    'setting-row',
    danger ? 'danger' : '',
    toggle ? 'toggle-row' : ''
  ].filter(Boolean).join(' ')

  return (
    <button className={className} type="button" aria-label={toggle ? `${title} ${value}` : undefined} aria-pressed={toggle ? active : undefined} disabled={disabled} onClick={onClick}>
      <span className="setting-icon">{Icon && <Icon size={18} />}</span>
      <span className="setting-copy">
        <strong>{title}</strong>
        {description && <small>{description}</small>}
      </span>
      {toggle ? (
        <span className="setting-toggle-value">
          <span>{value}</span>
          <span className={active ? 'nm-switch active' : 'nm-switch'}><i /></span>
        </span>
      ) : (
        <>
          <span className="setting-value">{value}</span>
          <ChevronRight className="setting-chevron" size={14} />
        </>
      )}
    </button>
  )
}

export function SettingSheet(props) {
  return <DialogPresence open={props.open}>{props.open && <SettingSheetBody {...props} />}</DialogPresence>
}

function SettingSheetBody({
  open,
  title,
  description,
  type = 'text',
  value = '',
  options = [],
  confirmText = '完成',
  renderPreview = null,
  renderFields = null,
  error = '',
  sheetClassName = '',
  backdropClassName = '',
  onClose,
  onConfirm
}) {
  const [draft, setDraft] = useState(value ?? '')
  const [saving, setSaving] = useState(false)
  const [submitError, setSubmitError] = useState('')
  const submitting = useRef(false)
  const fieldRef = useRef(null)
  const requestClose = useCallback(() => {
    if (!submitting.current) onClose?.()
  }, [onClose])

  useEffect(() => {
    setDraft(value ?? '')
    setSubmitError('')
  }, [value, open])

  useEffect(() => {
    if (!open || !fieldRef.current) return
    const frame = requestAnimationFrame(() => {
      fieldRef.current?.focus?.({ preventScroll: true })
    })
    return () => cancelAnimationFrame(frame)
  }, [open, type])

  useEffect(() => {
    if (!open) return
    function handleKeyDown(event) {
      if (event.key === 'Escape') {
        event.preventDefault()
        requestClose()
      }
    }
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [open, requestClose])

  if (!open) return null

  async function submit(event) {
    event.preventDefault()
    if (submitting.current) return
    submitting.current = true
    setSaving(true)
    setSubmitError('')
    try { await onConfirm(draft) } catch (err) { setSubmitError(err.message) }
    finally { submitting.current = false; setSaving(false) }
  }

  const field = renderFields ? renderFields(draft, setDraft) : type === 'select' ? (
    <div className="sheet-options nm-sheet-option-list">
      {options.map((option) => {
        const active = draft === option.value
        return (
          <button
            className={active ? 'sheet-option nm-sheet-option active' : 'sheet-option nm-sheet-option'}
            key={option.value}
            type="button"
            onClick={() => setDraft(option.value)}
          >
            <span className="nm-sheet-option-copy">
              <strong>{option.label}</strong>
              {option.description && <small>{option.description}</small>}
            </span>
            <span className="nm-sheet-option-check">
              {active && <Check size={15} />}
            </span>
          </button>
        )
      })}
    </div>
  ) : type === 'textarea' ? (
    <label className="nm-form-list nm-sheet-field-list">
      <span className="nm-form-list-title">{title}</span>
      <textarea ref={fieldRef} value={draft} rows="8" onChange={(event) => setDraft(event.target.value)} />
    </label>
  ) : (
    <label className="nm-form-list nm-sheet-field-list">
      <span className="nm-form-list-title">{title}</span>
      <input ref={fieldRef} type={type} value={draft} onChange={(event) => setDraft(event.target.value)} />
    </label>
  )

  const sheet = (
    <DialogBackdrop className={['sheet-backdrop', 'setting-backdrop', backdropClassName].filter(Boolean).join(' ')} onMouseDown={requestClose}>
      <form className={[
        'setting-sheet',
        'nm-setting-sheet',
        sheetClassName,
        renderPreview ? 'with-preview' : ''
      ].filter(Boolean).join(' ')} role="dialog" aria-modal="true" aria-label={title} data-draft-saving={saving || undefined} onSubmit={submit} onMouseDown={(event) => event.stopPropagation()}>
        <header className="nm-setting-sheet-header">
          <div>
            <h2>{title}</h2>
            {description && <p>{description}</p>}
          </div>
          <button className="icon-button" type="button" disabled={saving} onClick={requestClose} title="关闭">
            <X size={18} />
          </button>
        </header>
        <div className="nm-setting-sheet-body">
          {renderPreview ? (
            <div className="nm-setting-editor-grid">
              <div className="nm-setting-editor-field">{field}</div>
              {renderPreview(draft)}
            </div>
          ) : renderFields ? <fieldset disabled={saving} style={{ border: 0, margin: 0, padding: 0, minWidth: 0 }}>{field}</fieldset> : field}
          {error && <p className="error-text nm-setting-sheet-error">{error}</p>}
          {submitError && <p className="error-text nm-setting-sheet-error">{submitError}</p>}
        </div>
        <footer className="nm-setting-sheet-actions">
          <button className="secondary-button" type="button" disabled={saving} onClick={requestClose}>取消</button>
          <button className="primary-button" type="submit" disabled={saving}>{saving ? '保存中…' : confirmText}</button>
        </footer>
      </form>
    </DialogBackdrop>
  )

  const modalRoot = typeof document === 'undefined' ? null : document.getElementById('admin-feature-modal-root')
  return modalRoot ? createPortal(sheet, modalRoot) : sheet
}
