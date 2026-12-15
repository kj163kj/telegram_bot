import { useEffect, useMemo, useRef, useState } from 'react'
import { Bot, BrainCircuit, ChevronRight, Globe2, Image, KeyRound, Palette, Plus, Power, ShieldCheck, Text, Trash2, X, PlugZap } from 'lucide-react'
import { adminApi } from '../../api.js'
import { SettingRow, SettingSheet } from './SettingSheet.jsx'
import GroupGuardSettings from './GroupGuardSettings.jsx'
import MTProtoAccountSettings from './MTProtoAccountSettings.jsx'
import LocalBotAPISettings from './LocalBotAPISettings.jsx'
import TelegramAppSheet from './TelegramAppSheet.jsx'
import { SettingSection } from './SettingsLayout.jsx'
import CaptchaConfigSheet from './CaptchaConfigSheet.jsx'
import { DialogBackdrop, DialogPresence } from './DialogPresence.jsx'

const fields = {
  bot_token: {
    title: 'Telegram Bot Token',
    description: '修改后 Bot 会自动重新初始化',
    type: 'password',
    icon: Bot
  },
  telegram_proxy_url: {
    title: '代理地址',
    description: '请填写服务器（或容器）可访问的完整地址，例如 http://proxy:3128 或 socks5://proxy:1080。需要认证时，可在主机前加入用户名:密码@。',
    type: 'password',
    icon: PlugZap
  },
  site_url: {
    title: '公开站点地址',
    description: 'Telegram 验证链接和 Bot Webhook 使用，必须是完整的 http 或 https 地址',
    type: 'url',
    icon: Globe2
  },
  site_name: {
    title: '网站名称',
    description: '显示在后台侧栏和浏览器标题中',
    type: 'text',
    icon: Text
  },
  site_logo_url: {
    title: 'Logo 图片',
    description: '上传 PNG / JPG / WebP / GIF，留空则使用默认 Bot 图标',
    type: 'file',
    icon: Image
  },
  site_font_url: {
    title: '全局字体',
    description: '上传 woff2 / woff / ttf / otf 字体，默认使用 MiSans',
    type: 'file',
    icon: Palette
  },
  self_delete_minutes: {
    title: '自删时间',
    description: '机器人发出消息后多少分钟删除，范围 1-2880',
    type: 'number',
    icon: Trash2
  },
  cf_turnstile_site_key: {
    title: 'Turnstile Site Key',
    description: 'Mini App 前端加载 Cloudflare Turnstile 使用',
    type: 'text',
    icon: ShieldCheck
  },
  cf_turnstile_secret: {
    title: 'Turnstile Secret',
    description: '后端校验 Cloudflare challenge 使用',
    type: 'password',
    icon: KeyRound
  },
  recaptcha_site_key: {
    title: 'reCAPTCHA Site Key',
    description: 'Google reCAPTCHA v3 前端执行验证使用',
    type: 'text',
    icon: ShieldCheck
  },
  recaptcha_secret: {
    title: 'reCAPTCHA Secret',
    description: '后端调用 Google siteverify 使用',
    type: 'password',
    icon: KeyRound
  },
  recaptcha_min_score: {
    title: 'reCAPTCHA 最低分',
    description: '0 到 1，低于该分数则拒绝验证',
    type: 'number',
    icon: ShieldCheck
  },
  recaptcha_action: {
    title: 'reCAPTCHA Action',
    description: '前后端共同校验的动作名',
    type: 'text',
    icon: ShieldCheck
  },
  hcaptcha_site_key: {
    title: 'hCaptcha Site Key',
    description: 'Mini App 前端加载 hCaptcha 使用',
    type: 'text',
    icon: ShieldCheck
  },
  hcaptcha_secret: {
    title: 'hCaptcha Secret',
    description: '后端调用 hCaptcha siteverify 使用',
    type: 'password',
    icon: KeyRound
  }
}

const captchaProviders = [
  {
    value: 'turnstile',
    title: 'Cloudflare Turnstile',
    description: 'Cloudflare 托管的人机验证',
    fields: ['cf_turnstile_site_key', 'cf_turnstile_secret']
  },
  {
    value: 'recaptcha_v3',
    title: 'Google reCAPTCHA v3',
    description: '无感评分验证，需配置分数阈值',
    fields: ['recaptcha_site_key', 'recaptcha_secret', 'recaptcha_min_score', 'recaptcha_action']
  },
  {
    value: 'hcaptcha',
    title: 'hCaptcha',
    description: 'hCaptcha 复选式挑战验证',
    fields: ['hcaptcha_site_key', 'hcaptcha_secret']
  }
]

const aiFormats = [
  { value: 'openai_responses', label: 'OpenAI Responses API', description: '使用 responses.create 格式' },
  { value: 'openai_chat_completions', label: 'OpenAI Chat Completions', description: '使用 chat.completions.create 格式' },
  { value: 'anthropic', label: 'Anthropic API', description: '使用 messages.create 格式' }
]

const anthropicReasoningEfforts = [
  { value: 'low', label: '低（low）' },
  { value: 'medium', label: '中（medium）' },
  { value: 'high', label: '高（high）' },
  { value: 'xhigh', label: '极高（xhigh）' },
  { value: 'max', label: '最高（max）' }
]

const openAiReasoningEfforts = [
  { value: 'none', label: '关闭（none）' },
  { value: 'minimal', label: '最低（minimal）' },
  ...anthropicReasoningEfforts
]

function reasoningEffortOptions(format) {
  return format === 'anthropic' ? anthropicReasoningEfforts : openAiReasoningEfforts
}

function reasoningEffortLabel(format, value) {
  return reasoningEffortOptions(format).find((option) => option.value === value)?.label || value
}

const blankAiModel = {
  name: '',
  api_format: 'openai_responses',
  model: '',
  reasoning_effort: '',
  base_url: '',
  api_key: '',
  stream_enabled: 1,
  active: 0,
  backup: 0,
  timeout_seconds: 15,
  daily_call_limit: 10000
}

const sectionCopy = {
  appearance: {
    title: '个性化',
    subtitle: '自定义网站名称、Logo 和全局字体。'
  },
  system: {
    title: '系统配置',
    subtitle: '管理 Bot Token、公开站点地址，以及清理账号和本地 Bot API 共用的 Telegram API。'
  },
  telegram_proxy: {
    title: 'Telegram 代理',
    subtitle: '支持 HTTP 和 SOCKS5 代理，清除后恢复直连。'
  },
  self_delete: {
    title: '自删功能',
    subtitle: '机器人发出消息后按设定时间自动删除。'
  },
  group_guard: {
    title: '防拉群',
    subtitle: '控制谁可以将 Bot 添加到新群，并处理待审批群组。'
  },
  captcha: {
    title: '人机验证',
    subtitle: '选择验证码供应商并填写密钥。保存前需要用新配置完成一次验证，通过后才会用于入群申请。'
  },
  ai_models: {
    title: 'AI模型',
    subtitle: '管理群组审核使用的模型。'
  },
}

export default function Settings({ section = 'system', onAppearanceChange }) {
  const [values, setValues] = useState({})
  const [editor, setEditor] = useState(null)
  const [captchaEditor, setCaptchaEditor] = useState(false)
  const [selectedProvider, setSelectedProvider] = useState('turnstile')
  const [uploading, setUploading] = useState('')
  const [error, setError] = useState('')
  // Counts saves of the Telegram API: a new api_id logs the cleanup
  // account out, so its section reads the account again.
  const [appSaves, setAppSaves] = useState(0)
  const currentSection = sectionCopy[section] ? section : 'system'

  useEffect(() => {
    const controller = new AbortController()
    adminApi.settings(controller.signal)
      .then((data) => {
        setValues(data)
        setSelectedProvider(data.captcha_provider || 'turnstile')
      })
      .catch((err) => { if (!controller.signal.aborted) setError(err.message) })
    return () => controller.abort()
  }, [])

  useEffect(() => {
    setError('')
    setEditor(null)
    setCaptchaEditor(false)
  }, [currentSection])

  const activeProvider = useMemo(() => (
    captchaProviders.find((item) => item.value === selectedProvider) || captchaProviders[0]
  ), [selectedProvider])

  async function saveSettings(next, extra) {
    setError('')
    await adminApi.saveSettings(next, extra)
    setValues(next)
  }

  // The server saves a new captcha configuration only with an answer that
  // passes when checked against it.
  async function saveCaptchaConfig(patch, responseToken) {
    await saveSettings({ ...values, ...patch }, { captcha_verification: { token: responseToken } })
  }

  async function saveValue(value) {
    const { key, clear } = editor
    const next = { ...values, [key]: value }
    if (key === 'telegram_proxy_url') {
      next[key] = clear ? '' : value.trim()
      if (!clear && !next[key]) throw new Error('请输入代理地址')
      next.has_secret = { [key]: false, ...values.has_secret }
    }
    await saveSettings(next)
    if (['site_name', 'site_logo_url', 'site_font_family', 'site_font_url'].includes(key)) {
      onAppearanceChange?.(next)
    }
    setEditor(null)
  }

  async function uploadAppearanceAsset(assetType, file) {
    setError('')
    setUploading(assetType)
    try {
      const uploaded = await adminApi.uploadAppearance(assetType, file)
      const patch = assetType === 'font'
        ? {
            site_font_url: uploaded.url || '',
            site_font_family: uploaded.font_family || '"UploadedSiteFont", "MiSans VF", MiSans, "PingFang SC", "Microsoft Yahei", HanHei SC, Arial, system-ui, sans-serif'
          }
        : { site_logo_url: uploaded.url || '' }
      const next = { ...values, ...patch }
      await saveSettings(next)
      onAppearanceChange?.(next)
    } catch (err) {
      setError(err.message)
    } finally {
      setUploading('')
    }
  }

  function chooseProvider(provider) {
    setError('')
    setSelectedProvider(provider.value)
  }

  async function saveTelegramApp(patch) {
    await saveSettings({ ...values, ...patch })
    setAppSaves((count) => count + 1)
  }

  async function toggleLocalBotAPI() {
    const next = { ...values, local_bot_api_enabled: String(values.local_bot_api_enabled) === '1' ? '0' : '1' }
    try { await saveSettings(next) } catch (err) { setError(err.message) }
  }

  async function toggleSelfDelete() {
    const next = {
      ...values,
      self_delete_enabled: String(values.self_delete_enabled) === '1' ? '0' : '1'
    }
    try { await saveSettings(next) } catch (err) { setError(err.message) }
  }

  return (
    <div className="admin-page">
      <FeatureIntro
        title={sectionCopy[currentSection].title}
        subtitle={sectionCopy[currentSection].subtitle}
      />
      {error && <p className="error-text">{error}</p>}
      <fieldset disabled={values._version === undefined} style={{ border: 0, padding: 0, margin: 0, minWidth: 0 }}>
      {currentSection === 'appearance' ? (
        <AppearanceSettings values={values} uploading={uploading} onEdit={setEditor} onUpload={uploadAppearanceAsset} />
      ) : currentSection === 'telegram_proxy' ? (
        <TelegramProxySettings configured={Boolean(values.has_secret?.telegram_proxy_url)} onEdit={setEditor} />
      ) : currentSection === 'self_delete' ? (
        <SelfDeleteSettings values={values} onToggle={toggleSelfDelete} onEdit={setEditor} />
      ) : currentSection === 'group_guard' ? (
        <GroupGuardSettings />
      ) : currentSection === 'captcha' ? (
        <CaptchaSettings
          activeProvider={activeProvider}
          selectedProvider={selectedProvider}
          values={values}
          onChooseProvider={chooseProvider}
          onEdit={() => setCaptchaEditor(true)}
        />
      ) : currentSection === 'ai_models' ? (
        <AiModelSettings />
      ) : (
        <SystemSettings values={values} appSaves={appSaves} onEdit={setEditor} onSaveApp={saveTelegramApp} onToggleLocal={toggleLocalBotAPI} />
      )}
      </fieldset>
      <SettingSheet
        open={!!editor}
        title={editor?.title}
        description={editor?.description}
        type={editor?.type}
        options={editor?.options || []}
        value={editor && editor.key !== 'telegram_proxy_url' ? values[editor.key] || '' : ''}
        confirmText={editor?.clear ? '清除代理' : undefined}
        renderFields={editor?.clear ? () => null : null}
        onClose={() => setEditor(null)}
        onConfirm={saveValue}
      />
      <CaptchaConfigSheet
        open={captchaEditor}
        provider={activeProvider}
        fields={fields}
        values={values}
        applied={activeProvider.value === appliedProvider(values)}
        onClose={() => setCaptchaEditor(false)}
        onSave={saveCaptchaConfig}
      />
    </div>
  )
}

function appliedProvider(values) {
  return values.captcha_provider || 'turnstile'
}

// 系统配置: the bot's own credentials, the Telegram API (api_id and
// api_hash) that the cleanup account and the local Bot API server share,
// and those two.
function SystemSettings({ values, appSaves, onEdit, onSaveApp, onToggleLocal }) {
  const [editingApp, setEditingApp] = useState(false)
  const apiID = String(values.telegram_api_id || '').trim()
  const hasHash = Boolean(values.has_secret?.telegram_api_hash)
  const appConfigured = Boolean(apiID) && hasHash
  const appValue = appConfigured ? `已配置 · ${apiID}` : apiID ? '缺少 api_hash' : hasHash ? '缺少 api_id' : '未设置'

  return (
    <>
      <SettingSection title="机器人">
        <SettingRow
          icon={fields.bot_token.icon}
          title={fields.bot_token.title}
          description={fields.bot_token.description}
          value={values.has_secret?.bot_token ? '已配置' : displayValue(values.bot_token, fields.bot_token)}
          onClick={() => onEdit({ key: 'bot_token', ...fields.bot_token })}
        />
        <SettingRow
          icon={fields.site_url.icon}
          title={fields.site_url.title}
          description={fields.site_url.description}
          value={displayValue(values.site_url, fields.site_url)}
          onClick={() => onEdit({ key: 'site_url', ...fields.site_url })}
        />
      </SettingSection>
      <SettingSection title="Telegram API" description="清理账号和本地 Bot API 共用这一组凭据">
        <SettingRow
          icon={KeyRound}
          title="api_id 与 api_hash"
          description="在 my.telegram.org 申请，保存前会向 Telegram 校验"
          value={appValue}
          onClick={() => setEditingApp(true)}
        />
      </SettingSection>
      <LocalBotAPISettings values={values} appConfigured={appConfigured} onToggle={onToggleLocal} />
      <MTProtoAccountSettings appConfigured={appConfigured} refreshKey={appSaves} />
      <section className="section-band">
        <h2>说明</h2>
        <ul className="system-config-notes">
          <li>Telegram API 在 https://my.telegram.org/apps 申请，清理账号和本地 Bot API 共用。换成另一个应用的 api_id 时，清理账号会退出登录，需要重新登录。</li>
          <li>本地 Bot API：启用后，机器人在本机运行 Telegram 官方的 Bot API 服务器，通过 MTProto 直连机器人所属的数据中心，请求和消息不再绕经 api.telegram.org。切换时机器人会先退出官方服务器；官方服务器在之后 10 分钟内拒绝该机器人登录，所以停用后最长约 10 分钟收不到消息。</li>
          <li>清理注销账号时，清理账号需要群管理员权限以读取群成员和已移除用户列表。移出和解封由机器人通过 Bot API 执行，机器人需要“封禁用户”权限。</li>
          <li>超级管理员在「频道联动」中确认绑定或解除时，清理账号会修改 Telegram 讨论组设置。该账号需同时管理频道和超级群。</li>
          <li>清理账号的登录会话加密保存在服务器上，持有会话即可操作这个账号，建议使用专门的管理账号。</li>
        </ul>
      </section>
      <TelegramAppSheet
        open={editingApp}
        apiID={apiID}
        hasHash={hasHash}
        onClose={() => setEditingApp(false)}
        onSave={async (patch) => { await onSaveApp(patch); setEditingApp(false) }}
      />
    </>
  )
}

function TelegramProxySettings({ configured, onEdit }) {
  const proxy = fields.telegram_proxy_url
  return (
    <section className="settings-list">
      <SettingRow
        icon={proxy.icon}
        title={proxy.title}
        description="HTTP 或 SOCKS5"
        value={configured ? '已配置' : '未配置 · 直连'}
        onClick={() => onEdit({ key: 'telegram_proxy_url', ...proxy })}
      />
      {configured && (
        <SettingRow
          icon={Trash2}
          title="清除代理"
          description="恢复 Telegram 直连"
          danger
          onClick={() => onEdit({
            key: 'telegram_proxy_url',
            title: '清除 Telegram 代理',
            description: '清除后，服务端对 Telegram 的请求将恢复直连。',
            clear: true
          })}
        />
      )}
    </section>
  )
}

function SelfDeleteSettings({ values, onToggle, onEdit }) {
  const enabled = String(values.self_delete_enabled || '0') === '1'
  const minutes = Math.max(Number(values.self_delete_minutes || 5), 1)
  return (
    <section className="settings-list">
      <SettingRow
        icon={Trash2}
        title="自删开关"
        description="全局最高优先级，覆盖后续其他消息删除规则"
        value={enabled ? '已启用' : '已停用'}
        toggle
        active={enabled}
        onClick={onToggle}
      />
      <SettingRow
        icon={fields.self_delete_minutes.icon}
        title={fields.self_delete_minutes.title}
        description={fields.self_delete_minutes.description}
        value={`${minutes} 分钟`}
        onClick={() => onEdit({ key: 'self_delete_minutes', ...fields.self_delete_minutes })}
      />
    </section>
  )
}

function AppearanceSettings({ values, uploading, onEdit, onUpload }) {
  const logoInputRef = useRef(null)
  const fontInputRef = useRef(null)

  function pickFile(assetType, event) {
    const file = event.target.files?.[0]
    event.target.value = ''
    if (file) onUpload(assetType, file)
  }

  return (
    <section className="settings-list appearance-settings-list">
      <div className="appearance-preview">
        <span className="appearance-preview-logo">
          {values.site_logo_url ? <img alt="" src={values.site_logo_url} /> : <Bot size={26} />}
        </span>
        <span>
          <strong>{values.site_name || 'nmVerify'}</strong>
          <small style={{ fontFamily: values.site_font_family || undefined }}>Telegram Join Guard</small>
        </span>
      </div>
      <input
        className="appearance-upload-input"
        type="file"
        accept="image/png,image/jpeg,image/webp,image/gif"
        ref={logoInputRef}
        onChange={(event) => pickFile('logo', event)}
      />
      <input
        className="appearance-upload-input"
        type="file"
        accept=".woff2,.woff,.ttf,.otf,font/woff2,font/woff,font/ttf,font/otf"
        ref={fontInputRef}
        onChange={(event) => pickFile('font', event)}
      />
      <div className="appearance-setting-group">
        <SettingRow
          icon={fields.site_name.icon}
          title={fields.site_name.title}
          description={fields.site_name.description}
          value={displayValue(values.site_name, fields.site_name)}
          onClick={() => onEdit({ key: 'site_name', ...fields.site_name })}
        />
        <SettingRow
          icon={fields.site_logo_url.icon}
          title={fields.site_logo_url.title}
          description={fields.site_logo_url.description}
          value={uploading === 'logo' ? '上传中…' : values.site_logo_url ? '已上传' : '未设置'}
          onClick={() => logoInputRef.current?.click()}
        />
        <SettingRow
          icon={fields.site_font_url.icon}
          title={fields.site_font_url.title}
          description={fields.site_font_url.description}
          value={uploading === 'font' ? '上传中…' : fontValue(values)}
          onClick={() => fontInputRef.current?.click()}
        />
      </div>
    </section>
  )
}

function AiModelSettings() {
  const [items, setItems] = useState([])
  const [form, setForm] = useState(blankAiModel)
  const [editing, setEditing] = useState(null)
  const [showEditor, setShowEditor] = useState(false)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const lock = useRef(false)
  const [testResult, setTestResult] = useState('')

  async function mutate(action) {
    if (lock.current) return
    lock.current = true
    setBusy(true)
    setError('')
    try { await action() } catch (err) { setError(err.message) }
    finally { lock.current = false; setBusy(false) }
  }

  async function load() {
    const data = await adminApi.aiModels()
    setItems(data.items || [])
  }

  useEffect(() => {
    load().catch((err) => setError(err.message))
  }, [])

  useEffect(() => {
    if (!showEditor) return
    function handleKeyDown(event) {
      if (event.key === 'Escape') {
        setShowEditor(false)
        setEditing(null)
      }
    }
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [showEditor])

  function openEditor(item = null) {
    setError('')
    setEditing(item)
    setForm(item ? {
      name: item.name || '',
      api_format: item.api_format || 'openai_responses',
      model: item.model || '',
      reasoning_effort: item.reasoning_effort || '',
      base_url: item.base_url || '',
      api_key: item.api_key || '',
      stream_enabled: Number(item.stream_enabled ?? 1),
      active: Number(item.active ?? 0),
      backup: Number(item.backup ?? 0),
      timeout_seconds: Number(item.timeout_seconds ?? 15),
      daily_call_limit: Number(item.daily_call_limit ?? 10000)
    } : blankAiModel)
    setShowEditor(true)
  }

  function update(key, value) {
    setForm((prev) => {
      const next = { ...prev, [key]: value }
      if (key === 'api_format' && !reasoningEffortOptions(value).some((option) => option.value === next.reasoning_effort)) {
        next.reasoning_effort = ''
      }
      return next
    })
  }

  async function save(event) {
    event.preventDefault()
    if (!form.name.trim() || !form.model.trim()) {
      setError('请填写配置名称和模型名')
      return
    }
    const payload = {
      ...form,
      expected_version: editing?.version,
      name: form.name.trim(),
      model: form.model.trim(),
      base_url: form.base_url.trim(),
      api_key: form.api_key.trim(),
      stream_enabled: Number(form.stream_enabled ? 1 : 0),
      active: Number(form.active ? 1 : 0),
      // A model made primary stops being the backup.
      backup: Number(!form.active && form.backup ? 1 : 0)
    }
    await mutate(async () => {
      if (editing) await adminApi.updateAiModel(editing.id, payload)
      else await adminApi.createAiModel(payload)
      setShowEditor(false)
      setEditing(null)
      setForm(blankAiModel)
      await load()
    })
  }

  async function activate(item) {
    await mutate(async () => {
      if (item.active) await adminApi.deactivateAiModel(item.id)
      else await adminApi.activateAiModel(item.id)
      await load()
    })
  }

  async function toggleBackup(item) {
    await mutate(async () => {
      await adminApi.setAiModelBackup(item.id, !item.backup)
      await load()
    })
  }

  async function remove(item) {
    if (!window.confirm(`删除模型 ${item.name}？`)) return
    await mutate(async () => { await adminApi.deleteAiModel(item.id); await load() })
  }

  return (
    <div className="ai-model-settings">
      <header className="nm-manager-toolbar ai-model-toolbar">
        <div className="nm-manager-title">
          <span className="nm-manager-mini-icon"><BrainCircuit size={16} /></span>
          <span>
            <h1>AI模型配置</h1>
            <small>{items.length} 个模型 · 可设一个备用</small>
          </span>
        </div>
        <button className="primary-button compact nm-manager-add" type="button" onClick={() => openEditor()}>
          <Plus size={16} />新增模型
        </button>
      </header>
      {error && <p className="error-text">{error}</p>}
      {testResult && <p role="status">{testResult}</p>}
      <section className="settings-list ai-model-list">
        {items.map((item) => (
          <article className="question-card nm-question-item ai-model-card" key={item.id} onDoubleClick={() => openEditor(item)}>
            <header>
              <span className="question-index-icon"><BrainCircuit size={15} /></span>
              <strong>{item.name}</strong>
              <span className={item.active ? 'badge pass' : item.backup ? 'badge warn' : 'badge fail'}>{item.active ? '主用' : item.backup ? '备用' : '停用'}</span>
            </header>
            <div className="question-options-preview">
              <span className="answer-chip active">{formatLabel(item.api_format)}</span>
              <span className="answer-chip">{item.model}</span>
              {item.reasoning_effort && <span className="answer-chip">思考等级 {reasoningEffortLabel(item.api_format, item.reasoning_effort)}</span>}
              <span className="answer-chip">{item.stream_enabled ? '流式' : '非流式'}</span>
              <span className="answer-chip">今日 {item.calls_today || 0} / {item.daily_call_limit}</span>
              <span className="answer-chip">{item.timeout_seconds} 秒超时</span>
              {item.down_since && <span className="badge fail">{item.active || item.backup ? '不可用 · 每分钟探测' : '不可用'}</span>}
              {item.base_url && <span className="answer-chip">{maskUrl(item.base_url)}</span>}
            </div>
            {item.down_since && item.health_error && <p className="muted" style={{ overflowWrap: 'anywhere' }}>最近错误：{item.health_error}</p>}
            <footer>
              <button className="secondary-button compact" type="button" onClick={() => openEditor(item)}>编辑</button>
              <button className="secondary-button compact" type="button" disabled={busy} onClick={() => activate(item)}>
                <Power size={15} />{item.active ? '停用' : '设为主用'}
              </button>
              {!item.active && (
                <button className="secondary-button compact" type="button" disabled={busy} onClick={() => toggleBackup(item)}>
                  {item.backup ? '取消备用' : '设为备用'}
                </button>
              )}
              <button className="icon-button" type="button" disabled={busy} title="测试连接" onClick={() => mutate(async () => {
                setTestResult('')
                try {
                  const result = await adminApi.testAiModel(item.id)
                  setTestResult(`${item.name} · 连接成功 · ${result.latency_ms} ms`)
                } finally {
                  await load()
                }
              })}><PlugZap size={18} /></button>
              <button className="icon-button danger" type="button" disabled={busy} onClick={() => remove(item)} title="删除"><Trash2 size={18} /></button>
            </footer>
          </article>
        ))}
        {!items.length && (
          <section className="nm-empty-state ai-model-empty">
            <div className="nm-empty-icon"><BrainCircuit size={34} /></div>
            <h2>暂无模型</h2>
            <p>添加 OpenAI 或 Anthropic 模型配置。设一个主用模型，可再设一个备用模型，主用失败时自动切换。</p>
            <button className="primary-button compact" type="button" onClick={() => openEditor()}>
              <Plus size={16} />新增模型
            </button>
          </section>
        )}
      </section>
      <DialogPresence open={showEditor}>{showEditor && (
        <AiModelEditor
          editing={editing}
          busy={busy}
          error={error}
          form={form}
          onClose={() => { if (!busy) setShowEditor(false) }}
          onSave={save}
          onUpdate={update}
        />
      )}</DialogPresence>
    </div>
  )
}

function AiModelEditor({ editing, form, onClose, onSave, onUpdate, busy, error }) {
  return (
    <DialogBackdrop className="sheet-backdrop keyword-backdrop" onMouseDown={onClose}>
      <form className="setting-sheet question-sheet keyword-sheet ai-model-sheet" role="dialog" aria-modal="true" aria-label={editing ? '编辑AI模型' : '新增AI模型'} onSubmit={onSave} onMouseDown={(event) => event.stopPropagation()}>
        <header>
          <div>
            <h2>{editing ? '编辑AI模型' : '新增AI模型'}</h2>
          </div>
          <button className="icon-button" type="button" onClick={onClose} title="关闭"><X size={18} /></button>
        </header>
        <section className="nm-form-list">
          {error && <p className="error-text" role="alert">{error}</p>}
          <label className="nm-form-item nm-form-item-input">
            <span>
              <strong>配置名称</strong>
              <small>后台展示用名称</small>
            </span>
            <input value={form.name} onChange={(event) => onUpdate('name', event.target.value)} autoFocus />
          </label>
          <label className="nm-form-item nm-form-item-input">
            <span>
              <strong>模型名</strong>
              <small>填写服务商提供的模型 ID</small>
            </span>
            <input value={form.model} onChange={(event) => onUpdate('model', event.target.value)} />
          </label>
          <label className="nm-form-item nm-form-item-input">
            <span>
              <strong>Base URL</strong>
              <small>可留空，或填写兼容代理地址</small>
            </span>
            <input value={form.base_url} placeholder={defaultBaseUrl(form.api_format)} onChange={(event) => onUpdate('base_url', event.target.value)} />
          </label>
          <label className="nm-form-item nm-form-item-input">
            <span>
              <strong>API Key</strong>
              <small>仅保存，不在前端业务中使用</small>
            </span>
            <input type="password" value={form.api_key} onChange={(event) => onUpdate('api_key', event.target.value)} />
          </label>
          <label className="nm-form-item nm-form-item-input">
            <span>
              <strong>调用超时（秒）</strong>
              <small>单次请求最长等待时间，范围 1 至 30 秒</small>
            </span>
            <input type="number" min="1" max="30" value={form.timeout_seconds} onChange={(event) => onUpdate('timeout_seconds', Number(event.target.value))} />
          </label>
          <label className="nm-form-item nm-form-item-input">
            <span>
              <strong>每日调用上限</strong>
              <small>按 UTC 日计数，用完后当天按 AI 不可用处理</small>
            </span>
            <input type="number" min="1" max="1000000" value={form.daily_call_limit} onChange={(event) => onUpdate('daily_call_limit', Number(event.target.value))} />
          </label>
        </section>
        <section className="nm-form-list keyword-choice-list">
          <strong className="nm-form-list-title">接口格式</strong>
          <div className="ai-format-list">
            {aiFormats.map((item) => (
              <button
                className={form.api_format === item.value ? 'sheet-option active' : 'sheet-option'}
                type="button"
                key={item.value}
                onClick={() => onUpdate('api_format', item.value)}
              >
                <strong>{item.label}</strong>
                <small>{item.description}</small>
              </button>
            ))}
          </div>
        </section>
        <section className="nm-form-list">
          <label className="nm-form-item nm-form-item-input">
            <span>
              <strong id="ai-reasoning-effort-label">思考等级</strong>
              <small id="ai-reasoning-effort-help">
                {form.api_format === 'anthropic' ? '请选择支持自适应思考的模型及其支持的等级。' : '可用等级因模型而异。'}
              </small>
            </span>
            <select aria-labelledby="ai-reasoning-effort-label" aria-describedby="ai-reasoning-effort-help" value={form.reasoning_effort} onChange={(event) => onUpdate('reasoning_effort', event.target.value)}>
              <option value="">模型默认</option>
              {reasoningEffortOptions(form.api_format).map(({ value, label }) => (
                <option key={value} value={value}>{label}</option>
              ))}
            </select>
          </label>
        </section>
        <button className={form.stream_enabled ? 'nm-toggle-row active' : 'nm-toggle-row'} type="button" onClick={() => onUpdate('stream_enabled', form.stream_enabled ? 0 : 1)}>
          <span className="nm-toggle-copy">
            <strong>流式传输</strong>
            <small>{form.stream_enabled ? '保存为支持 stream 模式' : '保存为非流式模式'}</small>
          </span>
          <span className="nm-switch" aria-hidden="true"><i /></span>
        </button>
        <button className={form.active ? 'nm-toggle-row active' : 'nm-toggle-row'} type="button" onClick={() => onUpdate('active', form.active ? 0 : 1)}>
          <span className="nm-toggle-copy">
            <strong>设为主用模型</strong>
            <small>{form.active ? '保存后取代当前的主用模型' : form.backup ? '当前为备用模型，主用失败时使用' : '保存后先不启用'}</small>
          </span>
          <span className="nm-switch" aria-hidden="true"><i /></span>
        </button>
        <div className="keyword-sheet-actions">
          <button className="primary-button" type="submit" disabled={busy}><Plus size={18} />{busy ? '保存中' : editing ? '保存模型' : '创建模型'}</button>
        </div>
      </form>
    </DialogBackdrop>
  )
}

function CaptchaSettings({ activeProvider, selectedProvider, values, onChooseProvider, onEdit }) {
  const applied = activeProvider.value === appliedProvider(values)
  return (
    <div className="captcha-settings-panel">
      <section className="captcha-provider-list">
        {captchaProviders.map((provider) => {
          const active = selectedProvider === provider.value
          return (
            <div className="captcha-provider-cell" key={provider.value}>
              <button
                className={active ? 'captcha-provider-button active' : 'captcha-provider-button'}
                type="button"
                onClick={() => onChooseProvider(provider)}
              >
                <span className="captcha-provider-icon"><ShieldCheck size={16} /></span>
                <span>
                  <strong>{provider.title}</strong>
                  <small>{provider.value === appliedProvider(values) ? `使用中 · ${provider.description}` : provider.description}</small>
                </span>
                <ChevronRight size={14} />
              </button>
            </div>
          )
        })}
      </section>

      <section className="settings-list captcha-current-list">
        <div className="captcha-current-header">
          <strong>{activeProvider.title}</strong>
          <small>{applied ? '入群申请正在使用这一组配置' : '尚未启用：用这一组配置完成一次验证后才会用于入群申请'}</small>
        </div>
        {activeProvider.fields.map((key) => {
          const meta = fields[key]
          return (
            <SettingRow
              key={key}
              icon={meta.icon}
              title={meta.title}
              description={meta.description}
              value={values.has_secret?.[key] ? '已配置' : displayValue(values[key], meta)}
              onClick={onEdit}
            />
          )
        })}
        <SettingRow
          icon={ShieldCheck}
          title={applied ? '修改配置' : '验证并启用'}
          description={applied ? '填写新的密钥，验证通过后保存' : `用 ${activeProvider.title} 完成一次验证后启用`}
          value=""
          onClick={onEdit}
        />
      </section>
    </div>
  )
}

function FeatureIntro({ title, subtitle }) {
  return (
    <section className="feature-intro">
      <div className="feature-icon"><KeyRound size={34} /></div>
      <h1>{title}</h1>
      <p>{subtitle}</p>
    </section>
  )
}

function displayValue(value, meta) {
  if (meta.type === 'select') {
    return meta.options?.find((item) => item.value === value)?.label || '未设置'
  }
  return maskValue(String(value ?? ''))
}

function fontValue(values) {
  if (values.site_font_url) return '已上传'
  if (values.site_font_family && !values.site_font_family.includes('MiSans')) return '已自定义'
  return '默认 MiSans'
}

function maskValue(value) {
  if (!value) return '未设置'
  if (value.length <= 8) return '已设置'
  return `${value.slice(0, 4)}…${value.slice(-4)}`
}

function formatLabel(value) {
  return aiFormats.find((item) => item.value === value)?.label || value
}

function maskUrl(value) {
  if (!value) return ''
  return value.replace(/^https?:\/\//, '').replace(/\/$/, '')
}

function defaultBaseUrl(format) {
  if (format === 'anthropic') return 'https://api.anthropic.com'
  return 'https://api.openai.com/v1'
}
