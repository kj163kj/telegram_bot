import { useEffect, useState } from 'react'
import { AtSign, Fingerprint, KeyRound, ShieldCheck, Trash2, UserRound } from 'lucide-react'
import { adminApi } from '../../api.js'
import { createPasskeyCredential } from '../../webauthn.js'
import { SettingSheet } from './SettingSheet.jsx'

export default function ProfileManager({ user, onSessionChange }) {
  const [passkeys, setPasskeys] = useState([])
  const [passkeyName, setPasskeyName] = useState(() => navigator.userAgentData?.platform || '当前设备')
  const [binding, setBinding] = useState(false)
  const [usernameForm, setUsernameForm] = useState({ username: user?.username || '', currentPassword: '' })
  const [savingUsername, setSavingUsername] = useState(false)
  const [passwords, setPasswords] = useState({ current: '', next: '', confirm: '' })
  const [savingPassword, setSavingPassword] = useState(false)
  const [feedback, setFeedback] = useState(null)
  const [error, setError] = useState('')
  const [removing, setRemoving] = useState(null)
  // Pending Passkey action waiting for the identity dialog: { kind: 'bind' } or { kind: 'remove', item }.
  const [identityRequest, setIdentityRequest] = useState(null)

  async function confirmIdentity(password) {
    if (!password) throw new Error('请填写当前密码以确认身份')
    const data = await adminApi.reauthenticate(password)
    if (data.access_token) localStorage.setItem('admin_token', data.access_token)
    onSessionChange?.(data)
  }

  async function submitIdentity(password) {
    const request = identityRequest
    await confirmIdentity(password)
    setIdentityRequest(null)
    if (request?.kind === 'bind') await bindPasskey()
    if (request?.kind === 'remove') await removePasskey(request.item)
  }

  async function loadPasskeys() {
    const data = await adminApi.passkeys()
    setPasskeys(data.items || [])
  }

  useEffect(() => {
    loadPasskeys().catch((err) => setError(err.message))
  }, [])

  useEffect(() => {
    setUsernameForm((current) => ({ ...current, username: user?.username || '' }))
  }, [user?.username])

  async function bindPasskey() {
    setError('')
    setFeedback(null)
    setBinding(true)
    try {
      const options = await adminApi.passkeyRegistrationOptions()
      const credential = await createPasskeyCredential(options.public_key)
      await adminApi.verifyPasskeyRegistration(options.challenge_id, passkeyName.trim() || 'Passkey', credential)
      await loadPasskeys()
      setFeedback({ title: 'Passkey 已绑定', detail: `${passkeyName.trim() || '当前设备'} 现在可以用于登录` })
    } catch (err) {
      if (err?.name !== 'NotAllowedError') setError(err.message || 'Passkey 绑定失败')
    } finally {
      setBinding(false)
    }
  }

  function requestRemovePasskey(item) {
    if (removing || !window.confirm(`移除 Passkey「${item.name}」？`)) return
    setError('')
    setIdentityRequest({ kind: 'remove', item })
  }

  async function removePasskey(item) {
    setRemoving(item.id)
    setError('')
    try {
      await adminApi.deletePasskey(item.id)
      await loadPasskeys()
      setFeedback({ title: 'Passkey 已移除', detail: `${item.name} 已不能再用于登录` })
    } catch (err) {
      setError(err.message)
    } finally { setRemoving(null) }
  }

  async function changePassword(event) {
    event.preventDefault()
    setError('')
    setFeedback(null)
    const passwordBytes = new TextEncoder().encode(passwords.next).length
    if (passwordBytes < 16 || passwordBytes > 72) {
      setError('新密码需要 16 至 72 字节')
      return
    }
    if (passwords.next !== passwords.confirm) {
      setError('两次输入的新密码不一致')
      return
    }
    setSavingPassword(true)
    try {
      await adminApi.changePassword(passwords.current, passwords.next)
      setPasswords({ current: '', next: '', confirm: '' })
      localStorage.removeItem('admin_token')
      window.location.assign('/admin/login')
    } catch (err) {
      setError(err.message)
    } finally {
      setSavingPassword(false)
    }
  }

  async function changeUsername(event) {
    event.preventDefault()
    setError('')
    setFeedback(null)
    const username = usernameForm.username.trim()
    if (username.length < 2 || username.length > 64) {
      setError('用户名需要 2 至 64 个字符')
      return
    }
    if (/\s/.test(username)) {
      setError('用户名不能包含空白字符')
      return
    }
    if (username === user?.username) {
      setError('新用户名不能与当前用户名相同')
      return
    }

    setSavingUsername(true)
    try {
      const data = await adminApi.changeUsername(username, usernameForm.currentPassword)
      if (data.access_token) localStorage.setItem('admin_token', data.access_token)
      setUsernameForm({ username: data.user?.username || username, currentPassword: '' })
      onSessionChange?.(data)
      setFeedback({ title: '登录用户名已更新', detail: `下次登录请使用 ${data.user?.username || username}` })
    } catch (err) {
      setError(err.message)
    } finally {
      setSavingUsername(false)
    }
  }

  return (
    <div className="profile-manager">
      <section className="profile-summary">
        <span className="profile-avatar"><UserRound size={24} /></span>
        <span>
          <strong>{user?.display_name || user?.username || '管理员'}</strong>
          <small>@{user?.username || 'unknown'} · {roleLabel(user?.role)}</small>
          {user?.telegram_user_id && <small>Telegram ID: {user.telegram_user_id}</small>}
        </span>
      </section>

      {error && <p className="error-text profile-message">{error}</p>}
      {feedback && (
        <div className="profile-feedback">
          <ShieldCheck size={17} />
          <span><strong>{feedback.title}</strong><small>{feedback.detail}</small></span>
        </div>
      )}

      <section className="profile-security-section">
        <header>
          <span><AtSign size={17} /></span>
          <div><strong>登录用户名</strong><small>修改账号密码和 Passkey 登录使用的用户名</small></div>
        </header>
        <form className="profile-password-form" onSubmit={changeUsername}>
          <label>
            <span>新用户名</span>
            <input type="text" value={usernameForm.username} minLength="2" maxLength="64" autoComplete="username" onChange={(event) => setUsernameForm({ ...usernameForm, username: event.target.value })} required />
          </label>
          <label>
            <span>当前密码</span>
            <input type="password" value={usernameForm.currentPassword} autoComplete="current-password" onChange={(event) => setUsernameForm({ ...usernameForm, currentPassword: event.target.value })} required />
          </label>
          <button className="primary-button" type="submit" disabled={savingUsername}>
            <AtSign size={16} />{savingUsername ? '保存中…' : '更新用户名'}
          </button>
        </form>
      </section>

      <section className="profile-security-section">
        <header>
          <span><KeyRound size={17} /></span>
          <div><strong>登录密码</strong><small>修改账号密码登录使用的密码</small></div>
        </header>
        <form className="profile-password-form" onSubmit={changePassword}>
          <label>
            <span>当前密码</span>
            <input type="password" value={passwords.current} autoComplete="current-password" onChange={(event) => setPasswords({ ...passwords, current: event.target.value })} required />
          </label>
          <label>
            <span>新密码</span>
            <input type="password" value={passwords.next} autoComplete="new-password" onChange={(event) => setPasswords({ ...passwords, next: event.target.value })} required />
          </label>
          <label>
            <span>确认新密码</span>
            <input type="password" value={passwords.confirm} autoComplete="new-password" onChange={(event) => setPasswords({ ...passwords, confirm: event.target.value })} required />
          </label>
          <button className="primary-button" type="submit" disabled={savingPassword}>
            <KeyRound size={16} />{savingPassword ? '保存中…' : '更新密码'}
          </button>
        </form>
      </section>

      <section className="profile-security-section passkey-section">
        <header>
          <span><Fingerprint size={17} /></span>
          <div><strong>Passkey</strong><small>使用设备验证代替密码登录</small></div>
        </header>
        <div className="passkey-bind-row">
          <input value={passkeyName} maxLength="255" placeholder="例如：办公室电脑" onChange={(event) => setPasskeyName(event.target.value)} />
          <button className="primary-button" type="button" onClick={() => { setError(''); setIdentityRequest({ kind: 'bind' }) }} disabled={binding}>
            <Fingerprint size={16} />{binding ? '绑定中…' : '绑定'}
          </button>
        </div>
        <div className="passkey-list">
          {passkeys.map((item) => (
            <article className="passkey-item" key={item.id}>
              <span className="passkey-item-icon"><Fingerprint size={17} /></span>
              <span>
                <strong>{item.name}</strong>
                <small>绑定于 {formatDate(item.created_at)}{item.last_used_at ? ` · 最近使用 ${formatDate(item.last_used_at)}` : ''}</small>
              </span>
              <button className="icon-button danger" type="button" title="移除 Passkey" disabled={binding || removing !== null} onClick={() => requestRemovePasskey(item)}>
                <Trash2 size={16} />
              </button>
            </article>
          ))}
          {!passkeys.length && <p className="passkey-empty">尚未绑定 Passkey</p>}
        </div>
      </section>

      <SettingSheet
        open={!!identityRequest}
        title="确认身份"
        description={identityRequest?.kind === 'remove' ? `输入当前密码后移除 Passkey「${identityRequest.item.name}」` : '输入当前密码后开始绑定 Passkey'}
        type="password"
        value=""
        confirmText={identityRequest?.kind === 'remove' ? '确认移除' : '确认并绑定'}
        onClose={() => setIdentityRequest(null)}
        onConfirm={submitIdentity}
      />
    </div>
  )
}

function roleLabel(role) {
  return role === 'super_admin' ? '超级管理员' : '管理员'
}

function formatDate(value) {
  if (!value) return '未知时间'
  const date = new Date(String(value).replace(' ', 'T'))
  if (Number.isNaN(date.getTime())) return String(value)
  return new Intl.DateTimeFormat('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' }).format(date)
}
