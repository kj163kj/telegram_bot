import { useEffect, useMemo, useState } from 'react'
import { Bot, Check, LoaderCircle, UserRound, UsersRound } from 'lucide-react'
import Notice from './Notice.jsx'
import TurnstileStep from './TurnstileStep.jsx'
import Questions from './Questions.jsx'
import Result from './Result.jsx'
import { quizApi } from '../../api.js'

export default function Quiz({ appearance }) {
  const token = useMemo(() => new URLSearchParams(window.location.search).get('token'), [])
  const initData = useMemo(() => window.Telegram?.WebApp?.initData || '', [])
  const [step, setStep] = useState('loading')
  const [profile, setProfile] = useState(null)
  const [config, setConfig] = useState(null)
  const [error, setError] = useState('')
  const [result, setResult] = useState(null)
  const [retry, setRetry] = useState(0)
  const [pollError, setPollError] = useState('')

  useEffect(() => {
    let active = true
    setError('')
    setResult(null)
    setStep('loading')
    window.Telegram?.WebApp?.ready?.()
    if (!token) {
      setError('验证链接缺少 token')
      return
    }
    Promise.all([quizApi.config(token), quizApi.validateToken(token, initData)])
      .then(async ([configData, data]) => {
        if (!active) return
        setConfig(configData)
        setProfile(data)
        if (data.approved) {
          setResult({ passed: true, approved: true, total: 0, score: 1 })
          setStep('result')
        } else if (data.expired || ['declined', 'superseded', 'legacy_completed'].includes(data.status)) {
          setError('该申请已结束，请返回 Telegram 重新申请')
        } else if (data.human_verification_completed) {
          setResult(pendingResult(configData.requires_channel_join))
          setStep('result')
        } else if (data.captcha_verified && configData.requires_questions) {
          setStep('questions')
        } else if (data.captcha_verified) {
          const outcome = await quizApi.submit(token, {})
          if (active) handleHumanComplete(outcome, configData)
        } else {
          setStep(firstHumanStep(configData))
        }
      })
      .catch((err) => { if (active) setError(err.message) })
    return () => { active = false }
  }, [token, initData, retry])

  async function finishWithoutQuestions() {
    try {
      const data = await quizApi.submit(token, {})
      handleHumanComplete(data)
    } catch (err) {
      setError(err.message)
    }
  }

  function handleHumanComplete(data, currentConfig = config) {
    setResult({ ...data, awaiting_approval: data.passed && !data.approved, awaiting_channel_join: data.passed && !data.approved && !!currentConfig?.requires_channel_join })
    setStep('result')
  }

  useEffect(() => {
    if ((!result?.awaiting_channel_join && !result?.awaiting_approval) || result?.approved) return undefined
    let active = true
    let checking = false
    let retryAt = 0
    let busyDelay = 4000
    const checkMembership = async () => {
      if (!active || checking || document.visibilityState === 'hidden' || Date.now() < retryAt) return
      checking = true
      try {
        const data = result?.awaiting_channel_join ? await quizApi.checkChannelMembership(token) : await quizApi.status(token)
        busyDelay = 4000
        if (active && data.approved) {
          setResult({ passed: true, approved: true, total: 0, score: 1, cooldown_seconds: 0 })
        } else if (active && data.terminal) {
          active = false
          setError('该申请已结束，请返回 Telegram 重新申请')
        }
        if (active) setPollError('')
      } catch (err) {
        if (!active) return
        setPollError(err.message)
        if (err.status === 409 && err.code === 'verification_busy') {
          retryAt = Date.now() + Math.min(30000, Math.max(busyDelay, (err.retryAfter || 0) * 1000))
          busyDelay = Math.min(busyDelay * 2, 30000)
        } else if (err.status === 429) {
          retryAt = Date.now() + (err.retryAfter || 60) * 1000
        } else if ([401, 403, 404, 409].includes(err.status)) {
          active = false
          setError(err.message)
        }
      } finally {
        checking = false
      }
    }
    const timer = window.setInterval(checkMembership, 4000)
    window.addEventListener('focus', checkMembership)
    document.addEventListener('visibilitychange', checkMembership)
    checkMembership()
    return () => {
      active = false
      window.clearInterval(timer)
      window.removeEventListener('focus', checkMembership)
      document.removeEventListener('visibilitychange', checkMembership)
    }
  }, [result?.awaiting_channel_join, result?.awaiting_approval, result?.approved, token])

  if (error) {
    return (
      <main className="verify-shell">
        <section className="panel center-panel verify-message-panel">
          <h1>验证暂不可用</h1>
          <p>{error}</p>
          <button className="secondary-button" onClick={() => setRetry((value) => value + 1)}>重试</button>
          <button className="secondary-button" onClick={() => window.Telegram?.WebApp?.close?.()}>返回 Telegram</button>
        </section>
      </main>
    )
  }

  if (step === 'loading') {
    return (
      <main className="verify-shell">
        <section className="panel center-panel verify-message-panel">
          <div className="verify-loading-spinner">
            <LoaderCircle className="spin" size={36} />
          </div>
          <h1>正在检查验证链接</h1>
          <p>请稍候，正在验证你的身份信息…</p>
        </section>
      </main>
    )
  }

  return (
    <main className="verify-shell">
      <section className="panel verify-panel">
        <div className="verify-header">
          <span className="verify-brand-mark">
            {appearance?.site_logo_url ? <img alt="" src={appearance.site_logo_url} /> : <Bot size={21} />}
          </span>
          <span className="verify-brand-copy">
            <strong>{appearance?.site_name || 'nmVerify'}</strong>
            <small>Telegram Join Guard</small>
          </span>
          {profile?.group_name && (
            <span className="verify-group">
              <UsersRound size={16} />
              <span className="verify-group-copy">
                <strong>{profile.group_name}</strong>
                {profile.group_username && (
                  <small>{profile.group_username.startsWith('@') ? profile.group_username : `@${profile.group_username}`}</small>
                )}
              </span>
            </span>
          )}
          <span className="verify-user">
            <UserRound size={16} />
            <span>
              <small>当前用户</small>
              <strong>{profile?.username ? `@${profile.username}` : profile?.first_name}</strong>
            </span>
          </span>
        </div>
        {step !== 'result' && <StepMeter step={step} config={config} />}
        {step === 'notice' && <Notice content={config?.notice_content || ''} onNext={() => setStep('turnstile')} />}
        {step === 'turnstile' && (
          <TurnstileStep
            token={token}
            provider={config?.captcha_provider || 'turnstile'}
            siteKey={config?.captcha_site_key || config?.turnstile_site_key || ''}
            recaptchaAction={config?.captcha_recaptcha_action || 'telegram_join_verify'}
            onNext={() => {
              if (config?.requires_questions) {
                setStep('questions')
              } else {
                finishWithoutQuestions()
              }
            }}
            onError={setError}
          />
        )}
        {step === 'questions' && (
          <Questions
            token={token}
            onComplete={(data) => {
              handleHumanComplete(data)
            }}
            onError={setError}
          />
        )}
        {pollError && <p className="error-text">{pollError}</p>}
        {step === 'result' && <Result result={result} />}
      </section>
    </main>
  )
}

function firstHumanStep(config) {
  return config?.requires_notice ? 'notice' : 'turnstile'
}

function pendingResult(requiresChannel) {
  return {
    passed: true,
    approved: false,
    awaiting_approval: true,
    awaiting_channel_join: !!requiresChannel,
    channel_join_required: !!requiresChannel,
    total: 0,
    score: 1,
    cooldown_seconds: 0
  }
}

function StepMeter({ step, config }) {
  const entries = []
  if (config?.requires_notice) entries.push(['notice', '须知'])
  entries.push(['turnstile', '人机验证'])
  if (config?.requires_questions) entries.push(['questions', '答题'])
  entries.push(['result', '结果'])
  const currentIndex = Math.max(entries.findIndex(([key]) => key === step), 0)
  return (
    <div className="step-meter">
      {entries.map(([key, label], index) => (
        <div className={`step${index < currentIndex ? ' complete' : ''}${index === currentIndex ? ' current' : ''}`} key={key}>
          <span>{index < currentIndex ? <Check size={13} /> : index + 1}</span>
          <small>{label}</small>
        </div>
      ))}
    </div>
  )
}
