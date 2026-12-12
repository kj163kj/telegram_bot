import { LogIn, LogOut, X } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { adminApi } from '../../api.js'
import { DialogBackdrop, DialogPresence } from './DialogPresence.jsx'
import { SettingRow } from './SettingSheet.jsx'
import { SettingSection } from './SettingsLayout.jsx'

const statusLabels = {
  active: '已登录',
  code_sent: '等待输入验证码',
  password_needed: '等待输入两步验证密码',
  logged_out: '未登录'
}

/**
 * The Telegram user account that clears deleted accounts out of groups
 * (系统配置 → 清理账号, super administrators only). It logs in with the
 * Telegram API shared with the local Bot API server: login takes the phone,
 * then the code Telegram sends to the account and, if set, the two-step
 * verification password. refreshKey changes when that Telegram API is
 * saved, which may have logged the account out.
 */
export default function MTProtoAccountSettings({ appConfigured, refreshKey }) {
  const [account, setAccount] = useState(null)
  const [error, setError] = useState('')
  const [login, setLogin] = useState(false)
  const [busy, setBusy] = useState(false)

  async function load(signal) {
    setAccount(await adminApi.mtprotoAccount(signal))
  }

  useEffect(() => {
    const controller = new AbortController()
    load(controller.signal).catch((err) => { if (!controller.signal.aborted) setError(err.message) })
    return () => controller.abort()
  }, [refreshKey])

  async function logout() {
    if (busy || !window.confirm('退出后定期清理会暂停，直到重新登录。确定退出这个账号？')) return
    setBusy(true)
    setError('')
    try {
      await adminApi.mtprotoLogout()
      await load()
    } catch (err) {
      setError(err.message)
    } finally {
      setBusy(false)
    }
  }

  const status = account?.status || 'logged_out'
  const active = status === 'active'
  const pending = status === 'code_sent' || status === 'password_needed'

  const statusText = !account ? '正在读取…' : active ? `已登录 · ${account.account_name || account.account_user_id}` : statusLabels[status] || status
  const loginTitle = active ? '重新登录' : pending ? '继续登录' : '登录账号'

  return (
    <SettingSection title="清理账号" description="清理注销账号用的 Telegram 用户账号，设备显示为 iPad">
      {error && <p className="error-text system-config-error">{error}</p>}
      <SettingRow
        icon={LogIn}
        title={loginTitle}
        description={appConfigured ? '填写手机号，再输入 Telegram 发送的验证码' : '先填写上方的 Telegram API'}
        value={statusText}
        disabled={!appConfigured}
        onClick={() => setLogin(true)}
      />
      {active && (
        <SettingRow icon={LogOut} title="退出登录" description="在 Telegram 结束这个会话，并删除服务器上保存的登录" value={busy ? '正在退出…' : ''} onClick={logout} />
      )}
      {account?.last_error && <p className="error-text system-config-error" role="status">最近错误：{account.last_error}</p>}
      <MTProtoLoginSheet
        open={login}
        initialStep={status === 'code_sent' ? 'code' : status === 'password_needed' ? 'password' : 'phone'}
        onClose={() => setLogin(false)}
        onDone={async () => { setLogin(false); await load().catch((err) => setError(err.message)) }}
      />
    </SettingSection>
  )
}

function MTProtoLoginSheet(props) {
  return <DialogPresence open={props.open}>{props.open && <MTProtoLoginBody {...props} />}</DialogPresence>
}

function MTProtoLoginBody({ initialStep, onClose, onDone }) {
  const [step, setStep] = useState(initialStep)
  const [draft, setDraft] = useState({ phone: '', code: '', password: '' })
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
    busy.current = true
    setSaving(true)
    setError('')
    try {
      if (step === 'phone') {
        await adminApi.mtprotoSendCode({ phone: draft.phone.trim() })
        setStep('code')
      } else if (step === 'code') {
        const result = await adminApi.mtprotoSignIn(draft.code.trim())
        if (result.status === 'password_needed') setStep('password')
        else await onDone()
      } else {
        await adminApi.mtprotoPassword(draft.password)
        await onDone()
      }
    } catch (err) {
      setError(err.message)
    } finally {
      busy.current = false
      setSaving(false)
    }
  }

  const copy = {
    phone: { title: '登录 Telegram 用户账号', hint: '使用 系统配置 中的 Telegram API 登录。Telegram 会把验证码发送到这个账号的已登录设备（或短信）。', action: '获取验证码' },
    code: { title: '输入验证码', hint: '请输入 Telegram 发送给这个账号的验证码。', action: '登录' },
    password: { title: '输入两步验证密码', hint: '这个账号开启了两步验证，请输入它的密码。', action: '确认' }
  }[step]
  const field = (key, title, props = {}) => (
    <label className="nm-form-list nm-sheet-field-list" key={key}>
      <span className="nm-form-list-title">{title}</span>
      <input value={draft[key]} autoComplete="off" onChange={(event) => setDraft({ ...draft, [key]: event.target.value })} {...props} />
    </label>
  )

  const sheet = (
    <DialogBackdrop className="sheet-backdrop setting-backdrop" onMouseDown={() => { if (!busy.current) onClose() }}>
      <form className="setting-sheet nm-setting-sheet mtproto-login-sheet" role="dialog" aria-modal="true" aria-label={copy.title} data-draft-saving={saving || undefined} onSubmit={submit} onMouseDown={(event) => event.stopPropagation()}>
        <header className="nm-setting-sheet-header">
          <div>
            <h2>{copy.title}</h2>
            <p>{copy.hint}</p>
          </div>
          <button className="icon-button" type="button" disabled={saving} onClick={onClose} title="关闭">
            <X size={18} />
          </button>
        </header>
        <div className="nm-setting-sheet-body">
          <fieldset disabled={saving} style={{ border: 0, margin: 0, padding: 0, minWidth: 0 }}>
            {step === 'phone' && field('phone', '手机号', { type: 'tel', placeholder: '带国际区号，例如 +8613800000000', required: true, autoFocus: true })}
            {step === 'code' && field('code', '验证码', { inputMode: 'numeric', placeholder: '5 位数字', required: true, autoFocus: true })}
            {step === 'password' && field('password', '两步验证密码', { type: 'password', required: true, autoFocus: true })}
          </fieldset>
          {saving && <p className="captcha-config-status">正在连接 Telegram…</p>}
          {error && <p className="error-text nm-setting-sheet-error" role="alert">{error}</p>}
        </div>
        <footer className="nm-setting-sheet-actions">
          {step === 'phone'
            ? <button className="secondary-button" type="button" disabled={saving} onClick={onClose}>取消</button>
            : <button className="secondary-button" type="button" disabled={saving} onClick={() => { setError(''); setStep('phone') }}>重新获取验证码</button>}
          <button className="primary-button" type="submit" disabled={saving}>{copy.action}</button>
        </footer>
      </form>
    </DialogBackdrop>
  )

  const modalRoot = typeof document === 'undefined' ? null : document.getElementById('admin-feature-modal-root')
  return modalRoot ? createPortal(sheet, modalRoot) : sheet
}
