import { ShieldCheck } from 'lucide-react'
import { quizApi } from '../../api.js'
import CaptchaWidget, { captchaProviderLabel } from '../../CaptchaWidget.jsx'

export default function TurnstileStep({
  token,
  provider = 'turnstile',
  siteKey,
  recaptchaAction = 'telegram_join_verify',
  onNext,
  onError
}) {
  async function verify(responseToken, action) {
    await quizApi.captchaVerify(token, responseToken, provider, action)
    onNext()
  }

  return (
    <div className="quiz-step center-panel captcha-step">
      <ShieldCheck size={42} />
      <h1>完成人机验证</h1>
      <p>{captchaProviderLabel(provider)} 验证通过后将进入下一步。</p>
      <CaptchaWidget provider={provider} siteKey={siteKey} recaptchaAction={recaptchaAction} onToken={verify} onError={onError} />
    </div>
  )
}
