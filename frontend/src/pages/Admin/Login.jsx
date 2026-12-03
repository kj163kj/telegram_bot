import { useEffect, useState } from 'react'
import { Bot, Fingerprint, LogIn, Send } from 'lucide-react'
import { adminApi } from '../../api.js'
import { getPasskeyCredential } from '../../webauthn.js'

function navigateAdmin(path) {
  const separator = path.includes('?') ? '&' : '?'
  window.location.replace(`${path}${separator}__nm=${Date.now()}`)
}

export default function Login({ appearance, onLogin }) {
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [setupUsername, setSetupUsername] = useState('')
  const [setupPassword, setSetupPassword] = useState('')
  const [setupMode, setSetupMode] = useState(false)
  const [loadingTelegram, setLoadingTelegram] = useState(false)
  const [loadingPasskey, setLoadingPasskey] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    const params = new URLSearchParams(window.location.search)
    if (!params.get('hash') || !params.get('id')) return
    const loginData = Object.fromEntries(params.entries())
    // The signed login data opens a session; keep it out of browser history.
    window.history.replaceState(window.history.state, '', window.location.pathname)
    telegramLogin({ login_data: loginData })
  }, [])

  function finishLogin(data) {
    localStorage.setItem('admin_token', data.access_token)
    if (data.requires_setup) {
      setSetupMode(true)
      setSetupUsername(data.user?.username?.startsWith('tg_') ? '' : data.user?.username || '')
      return
    }
    navigateAdmin('/admin')
  }

  async function submit(event) {
    event.preventDefault()
    setError('')
    try {
      const data = await adminApi.login(username, password)
      finishLogin(data)
    } catch (err) {
      setError(err.message)
    }
  }

  async function telegramLogin(payload) {
    setError('')
    setLoadingTelegram(true)
    try {
      const data = await adminApi.telegramLogin(payload)
      finishLogin(data)
    } catch (err) {
      setError(err.message)
    } finally {
      setLoadingTelegram(false)
    }
  }

  async function loginWithTelegram() {
    const initData = window.Telegram?.WebApp?.initData || ''
    if (!initData) {
      setError('请在 Telegram 内打开后台，或通过 Telegram Login Widget 回跳到后台地址。')
      return
    }
    await telegramLogin({ init_data: initData })
  }

  async function loginWithPasskey() {
    if (!username.trim()) {
      setError('请先输入用户名')
      return
    }
    setError('')
    setLoadingPasskey(true)
    try {
      const options = await adminApi.passkeyLoginOptions(username.trim())
      const credential = await getPasskeyCredential(options.public_key)
      const data = await adminApi.passkeyLoginVerify(options.challenge_id, credential)
      finishLogin(data)
    } catch (err) {
      if (err?.name !== 'NotAllowedError') setError(err.message || 'Passkey 登录失败')
    } finally {
      setLoadingPasskey(false)
    }
  }

  async function completeSetup(event) {
    event.preventDefault()
    setError('')
    try {
      const data = await adminApi.completeFirstLogin(setupUsername, setupPassword)
      localStorage.setItem('admin_token', data.access_token)
      navigateAdmin('/admin')
    } catch (err) {
      setError(err.message)
    }
  }

  if (setupMode) {
    return (
      <main className="verify-shell admin-auth-shell">
        <form className="panel login-panel" onSubmit={completeSetup}>
          <LoginBrand appearance={appearance} />
          <h1>设置管理员账号</h1>
          <p className="muted">已通过 Telegram 识别身份，首次登录需要设置后续使用的账号密码。</p>
          <label>
            用户名
            <input value={setupUsername} onChange={(event) => setSetupUsername(event.target.value)} autoComplete="username" />
          </label>
          <label>
            密码
            <input value={setupPassword} type="password" onChange={(event) => setSetupPassword(event.target.value)} autoComplete="new-password" />
          </label>
          {error && <p className="error-text">{error}</p>}
          <button className="primary-button">
            <LogIn size={18} />
            完成设置
          </button>
        </form>
      </main>
    )
  }

  return (
    <main className="verify-shell admin-auth-shell">
      <form className="panel login-panel" onSubmit={submit}>
        <LoginBrand appearance={appearance} />
        <h1>管理员登录</h1>
        <label>
          用户名
          <input value={username} onChange={(event) => setUsername(event.target.value)} autoComplete="username" />
        </label>
        <label>
          密码
          <input value={password} type="password" onChange={(event) => setPassword(event.target.value)} autoComplete="current-password" />
        </label>
        {error && <p className="error-text">{error}</p>}
        <button className="primary-button">
          <LogIn size={18} />
          登录
        </button>
        <button className="secondary-button" type="button" onClick={loginWithPasskey} disabled={loadingPasskey}>
          <Fingerprint size={18} />
          {loadingPasskey ? '验证中…' : 'Passkey 登录'}
        </button>
        <button className="secondary-button" type="button" onClick={loginWithTelegram} disabled={loadingTelegram}>
          <Send size={18} />
          {loadingTelegram ? '识别中…' : 'Telegram 登录'}
        </button>
      </form>
    </main>
  )
}

function LoginBrand({ appearance }) {
  return (
    <div className="login-brand" aria-label={appearance?.site_name || 'nmVerify'}>
      <span className="login-brand-mark">
        {appearance?.site_logo_url
          ? <img alt="" src={appearance.site_logo_url} />
          : <Bot size={23} />}
      </span>
      <strong>{appearance?.site_name || 'nmVerify'}</strong>
    </div>
  )
}
