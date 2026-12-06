import { useEffect, useRef, useState } from 'react'
import { Turnstile } from '@marsidev/react-turnstile'

// The action join requests are checked against (see the API's checkCaptcha).
const TURNSTILE_ACTION = 'telegram_join_verify'

/**
 * Renders the captcha of `provider` with `siteKey` and hands each answer to
 * `onToken(responseToken, action)`, which returns a promise. When it rejects,
 * the hCaptcha widget is reset for a fresh challenge and `onError` receives
 * the message. Used by the join page and by the admin page, which checks a
 * new configuration before saving it.
 */
export default function CaptchaWidget({
  provider = 'turnstile',
  siteKey,
  recaptchaAction = TURNSTILE_ACTION,
  onToken,
  onError
}) {
  const [loading, setLoading] = useState(false)
  const [scriptReady, setScriptReady] = useState(false)
  const hcaptchaRef = useRef(null)
  const hcaptchaWidget = useRef(null)
  const verifying = useRef(false)
  const callbacks = useRef({ onToken, onError })
  callbacks.current = { onToken, onError }
  const reportError = (message) => callbacks.current.onError(message)

  async function handleSuccess(responseToken, action = '') {
    if (verifying.current) return
    verifying.current = true
    setLoading(true)
    try {
      await callbacks.current.onToken(responseToken, action)
    } catch (err) {
      // A token is single-use: offer a fresh challenge after a rejection.
      if (provider === 'hcaptcha' && hcaptchaWidget.current !== null) {
        try { window.hcaptcha?.reset?.(hcaptchaWidget.current) } catch { /* widget already gone */ }
      }
      reportError(err.message)
    } finally {
      verifying.current = false
      setLoading(false)
    }
  }

  useEffect(() => {
    setScriptReady(false)
    if (!siteKey || provider === 'turnstile') return
    const ready = provider === 'recaptcha_v3' ? loadRecaptcha(siteKey) : loadHcaptcha()
    ready.then(() => setScriptReady(true)).catch((err) => reportError(
      err.message === RECAPTCHA_KEY_CHANGED ? '页面已加载另一个 reCAPTCHA Site Key，请刷新页面后再验证' : '人机验证脚本加载失败'
    ))
  }, [provider, siteKey])

  useEffect(() => {
    if (provider !== 'hcaptcha' || !scriptReady || !siteKey || !hcaptchaRef.current || !window.hcaptcha) return
    hcaptchaRef.current.innerHTML = ''
    const widgetId = window.hcaptcha.render(hcaptchaRef.current, {
      sitekey: siteKey,
      callback: (captchaToken) => handleSuccess(captchaToken),
      'error-callback': () => reportError('hCaptcha 验证失败'),
      'expired-callback': () => reportError('hCaptcha 验证已过期，请重试')
    })
    hcaptchaWidget.current = widgetId
    return () => {
      hcaptchaWidget.current = null
      try {
        window.hcaptcha?.remove?.(widgetId)
      } catch {
        // hCaptcha may already have removed the widget during navigation.
      }
    }
  }, [provider, scriptReady, siteKey])

  function runRecaptcha() {
    if (!window.grecaptcha) {
      reportError('reCAPTCHA 尚未加载完成')
      return
    }
    setLoading(true)
    window.grecaptcha.ready(() => {
      window.grecaptcha
        .execute(siteKey, { action: recaptchaAction })
        .then((captchaToken) => handleSuccess(captchaToken, recaptchaAction))
        .catch(() => reportError('reCAPTCHA 验证失败'))
        .finally(() => setLoading(false))
    })
  }

  if (!siteKey) return <p className="error-text">后台尚未配置 {captchaProviderLabel(provider)} Site Key</p>
  if (provider === 'turnstile') {
    return <Turnstile siteKey={siteKey} options={{ action: TURNSTILE_ACTION }} onSuccess={handleSuccess} onError={() => reportError('Turnstile 验证失败，请重试')} onExpire={() => reportError('Turnstile 验证已过期，请重试')} />
  }
  if (provider === 'recaptcha_v3') {
    return (
      <button className="primary-button" type="button" disabled={!scriptReady || loading} onClick={runRecaptcha}>
        {loading ? '验证中...' : '开始验证'}
      </button>
    )
  }
  return <div className="captcha-widget" ref={hcaptchaRef}>{!scriptReady && '正在加载 hCaptcha...'}</div>
}

export function captchaProviderLabel(provider) {
  if (provider === 'recaptcha_v3') return 'Google reCAPTCHA v3'
  if (provider === 'hcaptcha') return 'hCaptcha'
  return 'Cloudflare Turnstile'
}

// reCAPTCHA v3 loads for one site key per page; another key needs a reload.
const RECAPTCHA_KEY_CHANGED = 'recaptcha-key-changed'
let recaptchaSiteKey = ''

function loadRecaptcha(siteKey) {
  if (recaptchaSiteKey && recaptchaSiteKey !== siteKey) return Promise.reject(new Error(RECAPTCHA_KEY_CHANGED))
  recaptchaSiteKey = siteKey
  return loadScript('google-recaptcha-v3-script', `https://www.google.com/recaptcha/api.js?render=${encodeURIComponent(siteKey)}`)
    .catch((err) => { recaptchaSiteKey = ''; throw err })
}

// hCaptcha's api.js keeps loading after its script element fires "load";
// render() is only safe once the API calls the onload callback.
const HCAPTCHA_ONLOAD = '__nmVerifyHcaptchaOnload'
let hcaptchaApi = null

function loadHcaptcha() {
  if (hcaptchaApi) return hcaptchaApi
  hcaptchaApi = new Promise((resolve, reject) => {
    const timer = window.setTimeout(() => fail(new Error('hCaptcha API did not finish loading')), 20000)
    function fail(err) {
      window.clearTimeout(timer)
      hcaptchaApi = null
      document.getElementById('hcaptcha-script')?.remove()
      reject(err)
    }
    window[HCAPTCHA_ONLOAD] = () => { window.clearTimeout(timer); resolve() }
    loadScript('hcaptcha-script', `https://js.hcaptcha.com/1/api.js?render=explicit&onload=${HCAPTCHA_ONLOAD}`).catch(fail)
  })
  return hcaptchaApi
}

function loadScript(id, src) {
  return new Promise((resolve, reject) => {
    const existing = document.getElementById(id)
    if (existing) {
      if (existing.dataset.loaded === '1') resolve()
      else {
        existing.addEventListener('load', resolve, { once: true })
        existing.addEventListener('error', () => { existing.remove(); reject(new Error('captcha script failed')) }, { once: true })
      }
      return
    }
    const script = document.createElement('script')
    script.id = id
    script.src = src
    script.async = true
    script.defer = true
    script.onload = () => {
      script.dataset.loaded = '1'
      resolve()
    }
    script.onerror = () => { script.remove(); reject(new Error('captcha script failed')) }
    document.head.appendChild(script)
  })
}
