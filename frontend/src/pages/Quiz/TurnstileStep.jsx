import { useEffect, useRef, useState } from 'react'
import { Turnstile } from '@marsidev/react-turnstile'
import { ShieldCheck } from 'lucide-react'
import { quizApi } from '../../api.js'

export default function TurnstileStep({
  token,
  provider = 'turnstile',
  siteKey,
  recaptchaAction = 'telegram_join_verify',
  onNext,
  onError
}) {
  const [loading, setLoading] = useState(false)
  const [scriptReady, setScriptReady] = useState(false)
  const hcaptchaRef = useRef(null)
  const hcaptchaWidget = useRef(null)
  const verifying = useRef(false)

  async function handleSuccess(responseToken, action = '') {
    if (verifying.current) return
    verifying.current = true
    setLoading(true)
    try {
      await quizApi.captchaVerify(token, responseToken, provider, action)
      onNext()
    } catch (err) {
      // A token is single-use: offer a fresh challenge after a rejection.
      if (provider === 'hcaptcha' && hcaptchaWidget.current !== null) {
        try { window.hcaptcha?.reset?.(hcaptchaWidget.current) } catch { /* widget already gone */ }
      }
      onError(err.message)
    } finally {
      verifying.current = false
      setLoading(false)
    }
  }

  useEffect(() => {
    setScriptReady(false)
    if (!siteKey || provider === 'turnstile') return
    const ready = provider === 'recaptcha_v3'
      ? loadScript('google-recaptcha-v3-script', `https://www.google.com/recaptcha/api.js?render=${encodeURIComponent(siteKey)}`)
      : loadHcaptcha()
    ready.then(() => setScriptReady(true)).catch(() => onError('人机验证脚本加载失败'))
  }, [provider, siteKey, onError])

  useEffect(() => {
    if (provider !== 'hcaptcha' || !scriptReady || !siteKey || !hcaptchaRef.current || !window.hcaptcha) return
    hcaptchaRef.current.innerHTML = ''
    const widgetId = window.hcaptcha.render(hcaptchaRef.current, {
      sitekey: siteKey,
      callback: (captchaToken) => handleSuccess(captchaToken),
      'error-callback': () => onError('hCaptcha 验证失败'),
      'expired-callback': () => onError('hCaptcha 验证已过期，请重试')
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
      onError('reCAPTCHA 尚未加载完成')
      return
    }
    setLoading(true)
    window.grecaptcha.ready(() => {
      window.grecaptcha
        .execute(siteKey, { action: recaptchaAction })
        .then((captchaToken) => handleSuccess(captchaToken, recaptchaAction))
        .catch(() => onError('reCAPTCHA 验证失败'))
        .finally(() => setLoading(false))
    })
  }

  const providerName = providerLabel(provider)

  return (
    <div className="quiz-step center-panel captcha-step">
      <ShieldCheck size={42} />
      <h1>完成人机验证</h1>
      <p>{providerName} 验证通过后将进入下一步。</p>
      {!siteKey ? (
        <p className="error-text">后台尚未配置 {providerName} Site Key</p>
      ) : provider === 'turnstile' ? (
        <Turnstile siteKey={siteKey} options={{ action: 'telegram_join_verify' }} onSuccess={handleSuccess} onError={() => onError('Turnstile 验证失败，请重试')} onExpire={() => onError('Turnstile 验证已过期，请重试')} />
      ) : provider === 'recaptcha_v3' ? (
        <button className="primary-button" disabled={!scriptReady || loading} onClick={runRecaptcha}>
          {loading ? '验证中...' : '开始验证'}
        </button>
      ) : (
        <div className="captcha-widget" ref={hcaptchaRef}>{!scriptReady && '正在加载 hCaptcha...'}</div>
      )}
    </div>
  )
}

function providerLabel(provider) {
  if (provider === 'recaptcha_v3') return 'Google reCAPTCHA v3'
  if (provider === 'hcaptcha') return 'hCaptcha'
  return 'Cloudflare Turnstile'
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
