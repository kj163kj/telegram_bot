import { useEffect, useMemo, useState } from 'react'
import { Check, KeyRound, LockKeyhole, Save, ShieldCheck, Send, Server } from 'lucide-react'
import { adminApi } from '../../api.js'

const providers = [
  { value: 'turnstile', label: 'Cloudflare Turnstile', description: 'Cloudflare 托管的人机验证', siteKey: 'cf_turnstile_site_key', secret: 'cf_turnstile_secret' },
  { value: 'recaptcha_v3', label: 'Google reCAPTCHA v3', description: '无感评分验证，适合验证页面', siteKey: 'recaptcha_site_key', secret: 'recaptcha_secret' },
  { value: 'hcaptcha', label: 'hCaptcha', description: '复选式人机挑战验证', siteKey: 'hcaptcha_site_key', secret: 'hcaptcha_secret' }
]

const emptyValues = {
  bot_token: '',
  site_url: '',
  captcha_provider: 'turnstile',
  cf_turnstile_site_key: '',
  cf_turnstile_secret: '',
  recaptcha_site_key: '',
  recaptcha_secret: '',
  recaptcha_min_score: '0.5',
  recaptcha_action: 'telegram_join_verify'
}

export default function InitialSetup({ user, values, onComplete }) {
  const [form, setForm] = useState({ ...emptyValues, ...(values || {}), username: user?.username || 'admin', current_password: '', new_password: '', confirm_password: '' })
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    setForm((current) => ({
      ...current,
      ...emptyValues,
      ...(values || {}),
      username: current.username || user?.username || 'admin'
    }))
  }, [user?.username, values])

  const provider = useMemo(
    () => providers.find((item) => item.value === form.captcha_provider) || providers[0],
    [form.captcha_provider]
  )

  function update(key, value) {
    setForm((current) => ({ ...current, [key]: value }))
  }

  async function submit(event) {
    event.preventDefault()
    setError('')
    if ((!form.bot_token.trim() && !values?.has_secret?.bot_token) || !form.site_url.trim()) {
      setError('请填写 Bot Token 和公开站点地址')
      return
    }
    if (!form[provider.siteKey]?.trim() || (!form[provider.secret]?.trim() && !values?.has_secret?.[provider.secret])) {
      setError(`请填写 ${provider.label} 的 Site Key 和 Secret`)
      return
    }
    if (form.new_password !== form.confirm_password) {
      setError('两次输入的新密码不一致')
      return
    }
    setSaving(true)
    const passwordBytes = new TextEncoder().encode(form.new_password).length
    if (passwordBytes < 16 || passwordBytes > 72) { setError('密码需要 16-72 字节'); setSaving(false); return }
    try {
      const payload = { ...form }
      delete payload.confirm_password
      const data = await adminApi.initialSetup(payload)
      onComplete(data)
    } catch (err) {
      setError(err.message)
    } finally {
      setSaving(false)
    }
  }

  return (
    <main className="verify-shell setup-shell admin-auth-shell">
      <form className="panel setup-panel" onSubmit={submit}>
        <header className="setup-header">
          <div className="setup-brand-mark"><Server size={23} /></div>
          <div>
            <span className="setup-kicker">nmVerify</span>
            <h1>完成首次配置</h1>
            <p>保存后 Bot 会自动连接并开始工作。</p>
          </div>
        </header>

        <section className="setup-section">
          <div className="setup-section-title"><Send size={17} /><span><strong>Telegram Bot</strong><small>用于接收群组事件和发送验证消息</small></span></div>
          <label className="setup-field">
            <span>Bot Token</span>
            <input type="password" value={form.bot_token} onChange={(event) => update('bot_token', event.target.value)} placeholder={values?.has_secret?.bot_token ? '已配置，留空保留' : '从 BotFather 获取'} autoComplete="off" />
          </label>
          <label className="setup-field">
            <span>公开站点地址</span>
            <input type="url" value={form.site_url} onChange={(event) => update('site_url', event.target.value)} placeholder="https://verify.example.com" autoComplete="url" />
            <small>必须能从 Telegram 访问，且反向代理需要使用 HTTPS。</small>
          </label>
        </section>

        <section className="setup-section">
          <div className="setup-section-title"><ShieldCheck size={17} /><span><strong>人机验证</strong><small>验证页面使用的 CAPTCHA 服务</small></span></div>
          <div className="setup-field">
            <span>验证码供应商</span>
            <div className="setup-provider-options" role="radiogroup" aria-label="验证码供应商">
              {providers.map((item) => {
                const active = form.captcha_provider === item.value
                return (
                  <button
                    className={active ? 'setup-provider-option active' : 'setup-provider-option'}
                    type="button"
                    role="radio"
                    aria-checked={active}
                    key={item.value}
                    onClick={() => update('captcha_provider', item.value)}
                  >
                    <span className="setup-provider-copy">
                      <strong>{item.label}</strong>
                      <small>{item.description}</small>
                    </span>
                    <span className="setup-provider-check">{active && <Check size={16} />}</span>
                  </button>
                )
              })}
            </div>
          </div>
          <label className="setup-field">
            <span>Site Key</span>
            <input value={form[provider.siteKey] || ''} onChange={(event) => update(provider.siteKey, event.target.value)} autoComplete="off" />
          </label>
          <label className="setup-field">
            <span>Secret</span>
            <input type="password" value={form[provider.secret] || ''} onChange={(event) => update(provider.secret, event.target.value)} placeholder={values?.has_secret?.[provider.secret] ? '已配置，留空保留' : ''} autoComplete="off" />
          </label>
          {form.captcha_provider === 'recaptcha_v3' && (
            <div className="setup-inline-fields">
              <label className="setup-field"><span>最低评分</span><input value={form.recaptcha_min_score} onChange={(event) => update('recaptcha_min_score', event.target.value)} inputMode="decimal" /></label>
              <label className="setup-field"><span>Action</span><input value={form.recaptcha_action} onChange={(event) => update('recaptcha_action', event.target.value)} /></label>
            </div>
          )}
        </section>

        <section className="setup-section">
          <div className="setup-section-title"><LockKeyhole size={17} /><span><strong>管理员账号</strong><small>首次配置后使用新密码登录后台</small></span></div>
          <div className="setup-inline-fields">
            <label className="setup-field"><span>用户名</span><input value={form.username} onChange={(event) => update('username', event.target.value)} autoComplete="username" /></label>
            <label className="setup-field"><span>当前密码</span><input type="password" value={form.current_password} onChange={(event) => update('current_password', event.target.value)} autoComplete="current-password" /></label>
          </div>
          <div className="setup-inline-fields">
            <label className="setup-field"><span>新密码</span><input type="password" value={form.new_password} onChange={(event) => update('new_password', event.target.value)} autoComplete="new-password" /></label>
            <label className="setup-field"><span>确认新密码</span><input type="password" value={form.confirm_password} onChange={(event) => update('confirm_password', event.target.value)} autoComplete="new-password" /></label>
          </div>
        </section>

        {error && <p className="error-text setup-error">{error}</p>}
        <button className="primary-button setup-submit" type="submit" disabled={saving}>
          {saving ? <Check size={18} /> : <Save size={18} />}
          {saving ? '保存中...' : '保存并进入后台'}
        </button>
        <p className="setup-note"><KeyRound size={14} />使用部署时配置的初始管理员账号登录。</p>
      </form>
    </main>
  )
}
