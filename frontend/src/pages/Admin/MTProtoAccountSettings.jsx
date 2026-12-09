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
 * (super administrators only). Login takes api_id, api_hash and the phone,
 * then the code Telegram sends to the account and, if set, the two-step
 * verification password.
 */
export default function MTProtoAccountSettings() {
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
  }, [])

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

  return (
    <div className="mtproto-account-settings">
      {error && <p className="error-text">{error}</p>}
      <div className="stat-grid mtproto-account-stats">
        <Stat label="登录状态" value={account ? statusLabels[status] || status : '正在读取…'} />
        <Stat label="账号" value={active ? account.account_name || account.account_user_id : account?.configured ? account.phone : '—'} />
        <Stat label="设备标识" value={account?.device || 'iPad'} />
      </div>
      <SettingSection title="账号">
        <SettingRow
          icon={LogIn}
          title={active ? '重新登录' : pending ? '继续登录' : '登录账号'}
          description="填写 api_id、api_hash 和手机号，再输入 Telegram 发送的验证码"
          value=""
          onClick={() => setLogin(true)}
        />
        {active && (
          <SettingRow icon={LogOut} title="退出登录" description="在 Telegram 结束这个会话，并删除服务器上保存的登录" value={busy ? '正在退出…' : ''} onClick={logout} />
        )}
      </SettingSection>
      {account?.last_error && <p className="error-text" role="status">最近错误：{account.last_error}</p>}
      <section className="section-band mtproto-account-notes">
        <h2>使用说明</h2>
        <ul>
          {account?.configured && <li>当前凭据：api_id {account.api_id} · 手机号 {account.phone}</li>}
          <li>api_id 和 api_hash 在 https://my.telegram.org/apps 申请。</li>
          <li>这个账号只读取群成员和已移除用户列表，不做任何修改；它需要是群管理员（查看已移除用户需要管理员身份）。</li>
          <li>移出和解封由机器人通过 Bot API 执行，机器人需要“封禁用户”权限。</li>
          <li>登录会话加密保存在服务器上，持有会话即可操作这个账号，建议使用专门的管理账号。</li>
        </ul>
      </section>
      <MTProtoLoginSheet
        open={login}
        initialStep={status === 'code_sent' ? 'code' : status === 'password_needed' ? 'password' : 'credentials'}
        account={account}
        onClose={() => setLogin(false)}
        onDone={async () => { setLogin(false); await load().catch((err) => setError(err.message)) }}
      />
    </div>
  )
}

function Stat({ label, value }) {
  return <div className="stat-card"><span>{label}</span><strong>{value}</strong></div>
}

function MTProtoLoginSheet(props) {
  return <DialogPresence open={props.open}>{props.open && <MTProtoLoginBody {...props} />}</DialogPresence>
}

function MTProtoLoginBody({ initialStep, account, onClose, onDone }) {
  const [step, setStep] = useState(initialStep)
  const [draft, setDraft] = useState({ api_id: account?.api_id ? String(account.api_id) : '', api_hash: '', phone: '', code: '', password: '' })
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
      if (step === 'credentials') {
        await adminApi.mtprotoSendCode({ api_id: Number(draft.api_id), api_hash: draft.api_hash.trim(), phone: draft.phone.trim() })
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
    credentials: { title: '登录 Telegram 用户账号', hint: 'Telegram 会把验证码发送到这个账号的已登录设备（或短信）。', action: '获取验证码' },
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
            {step === 'credentials' && [
              field('api_id', 'api_id', { inputMode: 'numeric', placeholder: '例如 12345678', required: true }),
              field('api_hash', 'api_hash', { type: 'password', placeholder: '32 位字符', required: true }),
              field('phone', '手机号', { type: 'tel', placeholder: '带国际区号，例如 +8613800000000', required: true })
            ]}
            {step === 'code' && field('code', '验证码', { inputMode: 'numeric', placeholder: '5 位数字', required: true, autoFocus: true })}
            {step === 'password' && field('password', '两步验证密码', { type: 'password', required: true, autoFocus: true })}
          </fieldset>
          {saving && <p className="captcha-config-status">正在连接 Telegram…</p>}
          {error && <p className="error-text nm-setting-sheet-error" role="alert">{error}</p>}
        </div>
        <footer className="nm-setting-sheet-actions">
          {step === 'credentials'
            ? <button className="secondary-button" type="button" disabled={saving} onClick={onClose}>取消</button>
            : <button className="secondary-button" type="button" disabled={saving} onClick={() => { setError(''); setStep('credentials') }}>重新获取验证码</button>}
          <button className="primary-button" type="submit" disabled={saving}>{copy.action}</button>
        </footer>
      </form>
    </DialogBackdrop>
  )

  const modalRoot = typeof document === 'undefined' ? null : document.getElementById('admin-feature-modal-root')
  return modalRoot ? createPortal(sheet, modalRoot) : sheet
}
