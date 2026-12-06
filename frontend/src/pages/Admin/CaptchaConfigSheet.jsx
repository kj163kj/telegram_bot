import { ShieldCheck, X } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import CaptchaWidget from '../../CaptchaWidget.jsx'
import { DialogBackdrop, DialogPresence } from './DialogPresence.jsx'

const defaults = { recaptcha_min_score: '0.5', recaptcha_action: 'telegram_join_verify' }

/**
 * Edits one provider's captcha configuration. "验证并保存" first shows the
 * captcha with the entered configuration; only an answer that passes saves
 * it (the server checks the answer with the same configuration) and makes
 * it the one join requests use.
 */
export default function CaptchaConfigSheet(props) {
  return <DialogPresence open={props.open}>{props.open && <CaptchaConfigSheetBody {...props} />}</DialogPresence>
}

function CaptchaConfigSheetBody({ provider, fields, values, applied, onClose, onSave }) {
  const isSecret = (key) => fields[key]?.type === 'password'
  const stored = (key) => String(values[key] ?? defaults[key] ?? '')
  const [draft, setDraft] = useState(() => Object.fromEntries(provider.fields.map((key) => [key, isSecret(key) ? '' : stored(key)])))
  const [step, setStep] = useState('edit')
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)
  const [attempt, setAttempt] = useState(0)
  const busy = useRef(false)
  const [siteKeyField, secretField] = provider.fields
  const title = `${provider.title} 配置`

  const requestClose = () => { if (!busy.current) onClose() }

  useEffect(() => {
    function handleKeyDown(event) {
      if (event.key === 'Escape') {
        event.preventDefault()
        if (!busy.current) onClose()
      }
    }
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [onClose])

  function changes() {
    const patch = applied ? {} : { captcha_provider: provider.value }
    for (const key of provider.fields) {
      const value = draft[key].trim()
      if (isSecret(key) ? value !== '' : value !== stored(key)) patch[key] = value
    }
    return patch
  }

  function startVerification(event) {
    event.preventDefault()
    const score = Number(draft.recaptcha_min_score)
    if (!draft[siteKeyField].trim()) setError('请填写 Site Key')
    else if (!draft[secretField].trim() && !values.has_secret?.[secretField]) setError('请填写 Secret')
    else if ('recaptcha_min_score' in draft && (draft.recaptcha_min_score.trim() === '' || !(score >= 0 && score <= 1))) setError('reCAPTCHA 最低分需在 0 到 1 之间')
    else if (Object.keys(changes()).length === 0) setError('配置没有变化')
    else {
      setError('')
      setStep('verify')
    }
  }

  async function save(responseToken) {
    busy.current = true
    setSaving(true)
    setError('')
    try {
      await onSave(changes(), responseToken)
      busy.current = false
      onClose()
    } catch (err) {
      setError(err.message)
      // Answers are single-use: show a fresh challenge for the next try.
      setAttempt((value) => value + 1)
    } finally {
      busy.current = false
      setSaving(false)
    }
  }

  const sheet = (
    <DialogBackdrop className="sheet-backdrop setting-backdrop" onMouseDown={requestClose}>
      <form className="setting-sheet nm-setting-sheet captcha-config-sheet" role="dialog" aria-modal="true" aria-label={title} data-draft-saving={saving || undefined} onSubmit={startVerification} onMouseDown={(event) => event.stopPropagation()}>
        <header className="nm-setting-sheet-header">
          <div>
            <h2>{title}</h2>
            <p>{step === 'edit'
              ? (applied ? '修改后需要先用新配置完成一次验证，通过后才会保存并用于入群申请。' : '填写后需要先用这一组配置完成一次验证，通过后才会保存并启用。')
              : '请完成一次人机验证。验证通过后才会保存，之后的入群申请将使用这一组配置。'}</p>
          </div>
          <button className="icon-button" type="button" disabled={saving} onClick={requestClose} title="关闭">
            <X size={18} />
          </button>
        </header>
        <div className="nm-setting-sheet-body">
          {step === 'edit' ? (
            <fieldset style={{ border: 0, margin: 0, padding: 0, minWidth: 0 }}>
              {provider.fields.map((key) => (
                <label className="nm-form-list nm-sheet-field-list" key={key}>
                  <span className="nm-form-list-title">{fields[key].title}</span>
                  <input
                    type={isSecret(key) ? 'password' : 'text'}
                    value={draft[key]}
                    placeholder={isSecret(key) && values.has_secret?.[key] ? '已配置，留空则保持不变' : defaults[key] || ''}
                    autoComplete="off"
                    onChange={(event) => setDraft({ ...draft, [key]: event.target.value })}
                  />
                </label>
              ))}
            </fieldset>
          ) : (
            <div className="captcha-config-check">
              <ShieldCheck size={28} />
              <CaptchaWidget
                key={attempt}
                provider={provider.value}
                siteKey={draft[siteKeyField].trim()}
                recaptchaAction={draft.recaptcha_action?.trim() || defaults.recaptcha_action}
                onToken={save}
                onError={setError}
              />
              {saving && <p className="captcha-config-status">正在验证并保存…</p>}
            </div>
          )}
          {error && <p className="error-text nm-setting-sheet-error" role="alert">{error}</p>}
        </div>
        <footer className="nm-setting-sheet-actions">
          {step === 'edit' ? (
            <>
              <button className="secondary-button" type="button" onClick={requestClose}>取消</button>
              <button className="primary-button" type="submit">验证并保存</button>
            </>
          ) : (
            <button className="secondary-button" type="button" disabled={saving} onClick={() => { setError(''); setStep('edit') }}>返回修改</button>
          )}
        </footer>
      </form>
    </DialogBackdrop>
  )

  const modalRoot = typeof document === 'undefined' ? null : document.getElementById('admin-feature-modal-root')
  return modalRoot ? createPortal(sheet, modalRoot) : sheet
}
