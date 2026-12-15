const API_BASE = import.meta.env.VITE_API_BASE || ''

export const defaultAppearance = {
  site_name: 'nmVerify',
  site_logo_url: '',
  site_font_family: '"MiSans VF", MiSans, "PingFang SC", "Microsoft Yahei", HanHei SC, Arial, system-ui, sans-serif',
  site_font_url: ''
}

const mutations = new Map()
const settingsSnapshot = Symbol('settingsSnapshot')
const rowSnapshot = Symbol('rowSnapshot')
const entityVersions = new Map()
const entitySnapshots = new Map()
let pendingRequests = 0
const adminReads = new Set()
export function cancelAdminReads() { for (const controller of adminReads) controller.abort(); adminReads.clear() }
export function hasPendingMutation() { return mutations.size > 0 }

function request(path, options = {}) {
  const base = path.replace(/\/(toggle|activate|deactivate|backup|unbackup)$/, '')
  if (options.method === 'PUT' && entitySnapshots.has(path) && typeof options.body === 'string') {
    const body = JSON.parse(options.body)
    const prior = entitySnapshots.get(path)
    if (!body.values) {
      const version = body.expected_version ?? body.version ?? prior.version
      if (version !== prior.version) return Promise.reject(new Error('配置已更新，请刷新后重试'))
      const values = Object.fromEntries(Object.entries(body).filter(([key, value]) => !['id', 'chat_id', 'version', 'expected_version', 'created_at', 'updated_at', 'has_secret'].includes(key) && !(key === 'api_key' && !value) && JSON.stringify(value) !== JSON.stringify(prior[key])))
      options = { ...options, body: JSON.stringify({ values, expected_version: version }) }
    }
  }
  if (typeof options.body === 'string' && ['PUT', 'PATCH'].includes(options.method)) {
    const body = JSON.parse(options.body)
    if (Number.isSafeInteger(body.expected_version)) options = { ...options, headers: { ...options.headers, 'X-Expected-Version': String(body.expected_version) } }
  }
  if (['PUT', 'PATCH', 'DELETE'].includes(options.method) && !options.headers?.['X-Expected-Version'] && entityVersions.has(base)) options = { ...options, headers: { ...options.headers, 'X-Expected-Version': String(entityVersions.get(base)) } }
  const mutation = !['GET', 'HEAD'].includes(options.method || 'GET')
  const key = `${options.method || 'GET'}:${path}`
  if (mutation && mutations.has(key)) {
    const active = mutations.get(key)
    if (active.body === options.body) return active.operation
    return Promise.reject(new Error('正在保存，请稍后重试'))
  }
  pendingRequests += 1
  window.dispatchEvent(new CustomEvent('api-pending', { detail: pendingRequests }))
  const operation = performRequest(path, options).finally(() => {
    if (mutation) mutations.delete(key)
    pendingRequests -= 1
    window.dispatchEvent(new CustomEvent('api-pending', { detail: pendingRequests }))
  })
  if (mutation) mutations.set(key, { body: options.body, operation })
  return operation
}

async function performRequest(path, options = {}) {
  const submittingForm = document.activeElement?.closest('form')
  const isFormData = typeof FormData !== 'undefined' && options.body instanceof FormData
  const headers = {
    ...(path.startsWith('/api/quiz/') && window.Telegram?.WebApp?.initData ? { 'X-Telegram-Init-Data': window.Telegram.WebApp.initData } : {}),
    ...(isFormData ? {} : { 'Content-Type': 'application/json' }),
    ...(options.headers || {})
  }
  const controller = new AbortController()
  const adminRead = path.startsWith('/api/admin/') && !['/api/admin/me', '/api/admin/groups', '/api/admin/setup-status'].includes(path) && ['GET', 'HEAD'].includes(options.method || 'GET')
  if (adminRead) adminReads.add(controller)
  const timer = setTimeout(() => controller.abort(new Error('请求超时，请重试')), 25000)
  const abort = () => controller.abort(options.signal?.reason)
  options.signal?.addEventListener('abort', abort, { once: true })
  if (options.signal?.aborted) abort()
  let response
  try { response = await fetch(`${API_BASE}${path}`, {
    ...options,
    headers,
    signal: controller.signal
  }) } finally { clearTimeout(timer); options.signal?.removeEventListener('abort', abort); adminReads.delete(controller) }
  const data = await response.json().catch(() => ({}))
  if (!response.ok) {
    const error = new Error(data.detail || `请求失败 (${response.status})`)
    error.status = response.status
    error.code = data.code
    const retryAfter = Number(response.headers.get('Retry-After'))
    error.retryAfter = Number.isFinite(retryAfter) && retryAfter > 0 ? Math.min(retryAfter, 3600) : 0
    error.requestId = data.request_id || response.headers.get('X-Request-ID')
    if (path.startsWith('/api/admin/')) window.dispatchEvent(new CustomEvent('api-error', { detail: { path, message: error.message } }))
    if (response.status === 401 && path.startsWith('/api/admin/') && options.headers?.Authorization) {
      localStorage.removeItem('admin_token')
      window.dispatchEvent(new Event('admin-session-expired'))
    }
    throw error
  }
  rememberVersions(path, data)
  if (!['GET', 'HEAD'].includes(options.method || 'GET') && submittingForm && !path.endsWith('/keyword-preview') && !path.endsWith('/test')) window.dispatchEvent(new CustomEvent('admin-draft-saved', { detail: { form: submittingForm } }))
  return data
}

function rememberVersions(path, data) {
  const clean = path.split('?')[0]
  if (Number.isSafeInteger(data.version)) entityVersions.set(clean, data.version)
  const collections = { '/api/admin/questions': 'questions', '/api/admin/keyword-rules': 'keyword-rules', '/api/admin/keyword-replies': 'keyword-replies', '/api/admin/ai-models': 'ai-models' }
  let resource = collections[clean]
  if (/\/scheduled-restrictions$/.test(clean)) resource = 'scheduled-restrictions'
  if (/\/bot-admins$/.test(clean)) resource = 'bot-admins'
  const remember = (name, item) => { if (Number.isSafeInteger(item.version)) { const key = `/api/admin/${name}/${item.id}`; entityVersions.set(key, item.version); entitySnapshots.set(key, JSON.parse(JSON.stringify(item))) } }
  if (resource) for (const item of data.items || []) remember(resource, item)
  if (/\/spam-filter$/.test(clean)) for (const item of data.rules || []) remember('spam-filter/rules', item)
  const scheduledToggle = /^\/api\/admin\/scheduled-restrictions\/(\d+)\/toggle$/.exec(clean)
  if (scheduledToggle && String(data.item?.id) === scheduledToggle[1]) remember('scheduled-restrictions', data.item)
  if (entityVersions.size > 5000) { entityVersions.clear(); entitySnapshots.clear() }
}

function attachRow(path, values) {
  values[rowSnapshot] = { path, values: JSON.parse(JSON.stringify(values)) }
  return values
}
async function loadRow(path, signal) { return attachRow(path, await request(path, { headers: authHeaders(), signal })) }
async function saveRow(path, values) {
  const prior = values[rowSnapshot]
  if (!prior || prior.path !== path || !Number.isSafeInteger(values.version)) throw new Error('配置尚未加载，请刷新后重试')
  const patch = Object.fromEntries(Object.entries(values).filter(([key, value]) => !['version', 'chat_id', 'id', 'created_at', 'updated_at'].includes(key) && JSON.stringify(prior.values[key]) !== JSON.stringify(value)))
  const result = await request(path, { method: 'PUT', headers: { ...authHeaders(), 'X-Expected-Version': String(values.version) }, body: JSON.stringify({ values: patch, expected_version: values.version }) })
  return attachRow(path, result)
}

function authHeaders() {
  const token = localStorage.getItem('admin_token')
  return token ? { Authorization: `Bearer ${token}` } : {}
}

async function loadSettings(path, signal) {
  const values = await request(path, { headers: authHeaders(), signal })
  values[settingsSnapshot] = { path, values: Object.fromEntries(Object.entries(values)) }
  return values
}

// `extra` adds fields to the request, such as the captcha answer that proves a
// new captcha configuration.
async function saveSettings(path, values, inherit = [], extra = {}) {
  const baseline = values[settingsSnapshot]
  if (!baseline || baseline.path !== path || !Number.isSafeInteger(values._version)) throw new Error('配置尚未加载，请刷新后重试')
  const patch = Object.fromEntries(Object.entries(values).filter(([key, value]) => !key.startsWith('_') && key !== 'has_secret' && baseline.values[key] !== value))
  const result = await request(path, { method: 'PUT', headers: authHeaders(), body: JSON.stringify({ values: patch, expected_version: values._version, inherit, ...extra }) })
  values._version = result.version
  for (const key of Object.keys(patch)) {
    if (values._overrides) values._overrides = { ...values._overrides, [key]: true }
    if (values.has_secret && key in values.has_secret) {
      values.has_secret = { ...values.has_secret, [key]: !!values[key] }
      delete values[key]
    }
  }
  values[settingsSnapshot] = { path, values: Object.fromEntries(Object.entries(values)) }
  return result
}

export const quizApi = {
  status: (token) => request(`/api/quiz/status?token=${encodeURIComponent(token)}`),
  appearance: () => request('/api/quiz/appearance'),
  config: (token) => request(`/api/quiz/config?token=${encodeURIComponent(token)}`),
  validateToken: (token, initData) => request('/api/quiz/validate-token', {
    method: 'POST',
    body: JSON.stringify({ token, init_data: initData })
  }),
  captchaVerify: (token, responseToken, provider, action = '') => request('/api/quiz/captcha-verify', {
    method: 'POST',
    body: JSON.stringify({ token, response_token: responseToken, provider, action })
  }),
  checkChannelMembership: (token) => request('/api/quiz/channel-membership', {
    method: 'POST',
    body: JSON.stringify({ token })
  }),
  questions: (token) => request(`/api/quiz/questions?token=${encodeURIComponent(token)}`),
  submit: (token, answers) => request('/api/quiz/submit', {
    method: 'POST',
    body: JSON.stringify({ token, answers })
  })
}

export const adminApi = {
  takeoverReview: (id) => request(`/api/admin/reviews/${id}/takeover`, { method: 'POST', headers: authHeaders() }),
  previewBulkSettings: (payload) => request('/api/admin/groups/settings/preview', { method: 'POST', headers: authHeaders(), body: JSON.stringify(payload) }),
  applyBulkSettings: (payload) => request('/api/admin/groups/settings/apply', { method: 'POST', headers: authHeaders(), body: JSON.stringify(payload) }),
  failedTasks: (chatId = 0, page = 1, signal) => request(`/api/admin/failed-tasks?chat_id=${encodeURIComponent(chatId)}&page=${page}&page_size=10`, { headers: authHeaders(), signal }),
  confirmAction: (item, messageId = 0) => request('/api/admin/actions/confirm', { method: 'POST', headers: authHeaders(), body: JSON.stringify({ event_key: item.id, step_key: item.step_key, confirmed: true, message_id: messageId }) }),
  retryFailedTask: (item) => request(`/api/admin/failed-tasks/${item.kind}/${encodeURIComponent(item.id)}/retry`, { method: 'POST', headers: authHeaders() }),
  reconcileAction: (item) => request('/api/admin/actions/reconcile', { method: 'POST', headers: authHeaders(), body: JSON.stringify({ event_key: item.id, step_key: item.step_key }) }),
  archiveFailedTasks: (payload) => request('/api/admin/failed-tasks/archive', { method: 'POST', headers: authHeaders(), body: JSON.stringify(payload) }),
  reconcileAllActions: (chatId = 0) => request('/api/admin/actions/reconcile-all', { method: 'POST', headers: authHeaders(), body: JSON.stringify({ chat_id: Number(chatId) || 0 }) }),
  logout: () => request('/api/admin/logout', { method: 'POST', headers: authHeaders() }),
  reauthenticate: (password) => request('/api/admin/reauthenticate', { method: 'POST', headers: authHeaders(), body: JSON.stringify({ password }) }),
  login: (username, password) => request('/api/admin/login', {
    method: 'POST',
    body: JSON.stringify({ username, password })
  }),
  passkeyLoginOptions: (username) => request('/api/admin/passkey-login/options', {
    method: 'POST',
    body: JSON.stringify({ username })
  }),
  passkeyLoginVerify: (challengeId, credential) => request('/api/admin/passkey-login/verify', {
    method: 'POST',
    body: JSON.stringify({ challenge_id: challengeId, credential })
  }),
  telegramLogin: (payload) => request('/api/admin/telegram-login', {
    method: 'POST',
    body: JSON.stringify(payload)
  }),
  setupStatus: () => request('/api/admin/setup-status', { headers: authHeaders() }),
  initialSetup: (payload) => request('/api/admin/initial-setup', {
    method: 'POST',
    headers: authHeaders(),
    body: JSON.stringify(payload)
  }),
  completeFirstLogin: (username, password) => request('/api/admin/complete-first-login', {
    method: 'POST',
    headers: authHeaders(),
    body: JSON.stringify({ username, password })
  }),
  me: () => request('/api/admin/me', { headers: authHeaders() }),
  changePassword: (currentPassword, newPassword) => request('/api/admin/change-password', {
    method: 'POST',
    headers: authHeaders(),
    body: JSON.stringify({ current_password: currentPassword, new_password: newPassword })
  }),
  changeUsername: (username, currentPassword) => request('/api/admin/change-username', {
    method: 'POST',
    headers: authHeaders(),
    body: JSON.stringify({ username, current_password: currentPassword })
  }),
  passkeys: () => request('/api/admin/passkeys', { headers: authHeaders() }),
  passkeyRegistrationOptions: () => request('/api/admin/passkeys/register/options', {
    method: 'POST',
    headers: authHeaders()
  }),
  verifyPasskeyRegistration: (challengeId, name, credential) => request('/api/admin/passkeys/register/verify', {
    method: 'POST',
    headers: authHeaders(),
    body: JSON.stringify({ challenge_id: challengeId, name, credential })
  }),
  deletePasskey: (id) => request(`/api/admin/passkeys/${id}`, {
    method: 'DELETE',
    headers: authHeaders()
  }),
  stats: (chatId = 0) => request(`/api/admin/stats?chat_id=${encodeURIComponent(chatId)}`, { headers: authHeaders() }),
  pending: () => request('/api/admin/pending', { headers: authHeaders() }),
  approve: (userId, chatId, token) => request(`/api/admin/approve/${userId}`, {
    method: 'POST',
    headers: authHeaders(),
    body: JSON.stringify({ chat_id: chatId, token })
  }),
  decline: (userId, chatId, token) => request(`/api/admin/decline/${userId}`, {
    method: 'POST',
    headers: authHeaders(),
    body: JSON.stringify({ chat_id: chatId, token })
  }),
  groups: () => request('/api/admin/groups', { headers: authHeaders() }),
  discussion: (chatId, signal) => request(`/api/admin/groups/${chatId}/discussion`, { headers: authHeaders(), signal }),
  saveDiscussion: (chatId, channelId, version, settings, confirmDisableComments = false) => request(`/api/admin/groups/${chatId}/discussion`, {
    method: 'PUT', headers: authHeaders(),
    body: JSON.stringify({ channel_id: channelId, expected_version: version, settings, confirm_disable_comments: confirmDisableComments || undefined })
  }),
  groupSettings: (chatId, signal) => loadSettings(`/api/admin/groups/${chatId}/settings`, signal),
  saveGroupSettings: (chatId, values) => saveSettings(`/api/admin/groups/${chatId}/settings`, values),
  restoreGroupDefaults: (chatId, values, keys) => saveSettings(`/api/admin/groups/${chatId}/settings`, values, keys),
  leaveGroup: (chatId) => request(`/api/admin/groups/${chatId}/leave`, { method: 'POST', headers: authHeaders(), body: '{}' }),
  setGroupStatus: (chatId, enabled) => request(`/api/admin/groups/${chatId}/status`, {
    method: 'PATCH',
    headers: authHeaders(),
    body: JSON.stringify({ enabled })
  }),
  questions: (chatId = 0, page = 1, q = '', signal) => request(`/api/admin/questions?page_size=50&page=${page}&q=${encodeURIComponent(q)}&chat_id=${encodeURIComponent(chatId)}`, { headers: authHeaders(), signal }),
  exportQuestions: (chatId) => request(`/api/admin/questions/export?chat_id=${encodeURIComponent(chatId)}`, { headers: authHeaders() }),
  importQuestions: (chatId, items, dryRun = true) => request('/api/admin/questions/import', { method: 'POST', headers: authHeaders(), body: JSON.stringify({ chat_id: chatId, items, dry_run: dryRun }) }),
  createQuestion: (payload) => request('/api/admin/questions', {
    method: 'POST',
    headers: authHeaders(),
    body: JSON.stringify(payload)
  }),
  updateQuestion: (id, payload) => request(`/api/admin/questions/${id}`, {
    method: 'PUT',
    headers: authHeaders(),
    body: JSON.stringify(payload)
  }),
  deleteQuestion: (id) => request(`/api/admin/questions/${id}`, {
    method: 'DELETE',
    headers: authHeaders()
  }),
  toggleQuestion: (id) => request(`/api/admin/questions/${id}/toggle`, {
    method: 'PATCH',
    headers: authHeaders()
  }),
  keywordRules: (chatId = 0) => request(`/api/admin/keyword-rules?chat_id=${encodeURIComponent(chatId)}`, { headers: authHeaders() }),
  createKeywordRule: (payload) => request('/api/admin/keyword-rules', {
    method: 'POST',
    headers: authHeaders(),
    body: JSON.stringify(payload)
  }),
  updateKeywordRule: (id, payload) => request(`/api/admin/keyword-rules/${id}`, {
    method: 'PUT',
    headers: authHeaders(),
    body: JSON.stringify(payload)
  }),
  deleteKeywordRule: (id) => request(`/api/admin/keyword-rules/${id}`, {
    method: 'DELETE',
    headers: authHeaders()
  }),
  toggleKeywordRule: (id) => request(`/api/admin/keyword-rules/${id}/toggle`, {
    method: 'PATCH',
    headers: authHeaders()
  }),
  keywordReplies: (chatId = 0) => request(`/api/admin/keyword-replies?chat_id=${encodeURIComponent(chatId)}`, { headers: authHeaders() }),
  createKeywordReply: (payload) => request('/api/admin/keyword-replies', {
    method: 'POST',
    headers: authHeaders(),
    body: JSON.stringify(payload)
  }),
  updateKeywordReply: (id, payload) => request(`/api/admin/keyword-replies/${id}`, {
    method: 'PUT',
    headers: authHeaders(),
    body: JSON.stringify(payload)
  }),
  deleteKeywordReply: (id) => request(`/api/admin/keyword-replies/${id}`, {
    method: 'DELETE',
    headers: authHeaders()
  }),
  toggleKeywordReply: (id) => request(`/api/admin/keyword-replies/${id}/toggle`, {
    method: 'PATCH',
    headers: authHeaders()
  }),
  telegramTransport: () => request('/api/admin/telegram-transport', { headers: authHeaders() }),
  settings: (signal) => loadSettings('/api/admin/settings', signal),
  saveSettings: (values, extra) => saveSettings('/api/admin/settings', values, [], extra),
  groupGuard: () => request('/api/admin/group-guard', { headers: authHeaders() }),
  mtprotoAccount: (signal) => request('/api/admin/mtproto', { headers: authHeaders(), signal }),
  mtprotoSendCode: (payload) => request('/api/admin/mtproto/code', { method: 'POST', headers: authHeaders(), body: JSON.stringify(payload) }),
  mtprotoSignIn: (code) => request('/api/admin/mtproto/sign-in', { method: 'POST', headers: authHeaders(), body: JSON.stringify({ code }) }),
  mtprotoPassword: (password) => request('/api/admin/mtproto/password', { method: 'POST', headers: authHeaders(), body: JSON.stringify({ password }) }),
  mtprotoLogout: () => request('/api/admin/mtproto/logout', { method: 'POST', headers: authHeaders() }),
  deletedCleanup: (chatId, signal) => request(`/api/admin/groups/${chatId}/deleted-cleanup`, { headers: authHeaders(), signal }),
  runDeletedCleanup: (chatId) => request(`/api/admin/groups/${chatId}/deleted-cleanup/run`, { method: 'POST', headers: authHeaders() }),
  keywordPreview: (payload) => request('/api/admin/keyword-preview', {method:'POST', headers:authHeaders(), body:JSON.stringify(payload)}),
  reviews: (chatId = 0, status = 'pending', signal, page = 1) => request(`/api/admin/reviews?chat_id=${encodeURIComponent(chatId)}&status=${encodeURIComponent(status)}&page=${page}&page_size=20`, { headers: authHeaders(), signal }),
  resetReviewDecision: (id, close = false) => request(`/api/admin/reviews/${id}/reset-decision`, { method: 'POST', headers: authHeaders(), body: JSON.stringify({ close }) }),
  claimReview: (id) => request(`/api/admin/reviews/${id}/claim`, { method: 'POST', headers: authHeaders() }),
  releaseReview: (id) => request(`/api/admin/reviews/${id}/release`, { method: 'POST', headers: authHeaders() }),
  retryReview: (id) => request(`/api/admin/reviews/${id}/retry`, { method: 'POST', headers: authHeaders() }),
  resolveReview: (id, status, resolution = '', action = 'none', minutes = 0) => request(`/api/admin/reviews/${id}/resolve`, { method: 'POST', headers: authHeaders(), body: JSON.stringify({ status, resolution, action, minutes }) }),
  saveGroupGuardMode: (mode, expected_version) => request('/api/admin/group-guard/mode', {
    method: 'PUT',
    headers: authHeaders(),
    body: JSON.stringify({ mode, expected_version })
  }),
  approveGroupGuardRequest: (id, expected_version) => request(`/api/admin/group-guard/requests/${id}/approve`, {
    method: 'POST',
    headers: authHeaders(), body: JSON.stringify({ expected_version })
  }),
  denyGroupGuardRequest: (id, expected_version) => request(`/api/admin/group-guard/requests/${id}/deny`, {
    method: 'POST',
    headers: authHeaders(), body: JSON.stringify({ expected_version })
  }),
  uploadAppearance: (assetType, file) => {
    const form = new FormData()
    form.set('asset_type', assetType)
    form.set('file', file)
    return request('/api/admin/uploads/appearance', {
      method: 'POST',
      headers: authHeaders(),
      body: form
    })
  },
  aiModels: () => request('/api/admin/ai-models', { headers: authHeaders() }),
  testAiModel: (id) => request(`/api/admin/ai-models/${id}/test`, { method: 'POST', headers: authHeaders() }),
  createAiModel: (payload) => request('/api/admin/ai-models', {
    method: 'POST',
    headers: authHeaders(),
    body: JSON.stringify(payload)
  }),
  updateAiModel: (id, payload) => request(`/api/admin/ai-models/${id}`, {
    method: 'PUT',
    headers: authHeaders(),
    body: JSON.stringify(payload)
  }),
  deleteAiModel: (id) => request(`/api/admin/ai-models/${id}`, {
    method: 'DELETE',
    headers: authHeaders()
  }),
  activateAiModel: (id) => request(`/api/admin/ai-models/${id}/activate`, {
    method: 'PATCH',
    headers: authHeaders()
  }),
  deactivateAiModel: (id) => request(`/api/admin/ai-models/${id}/deactivate`, {
    method: 'PATCH',
    headers: authHeaders()
  }),
  setAiModelBackup: (id, backup) => request(`/api/admin/ai-models/${id}/${backup ? 'backup' : 'unbackup'}`, {
    method: 'PATCH',
    headers: authHeaders()
  }),
  adminUsers: () => request('/api/admin/admin-users', { headers: authHeaders() }),
  createAdminUser: (payload) => request('/api/admin/admin-users', {
    method: 'POST',
    headers: authHeaders(),
    body: JSON.stringify(payload)
  }),
  updateAdminUser: (id, payload) => request(`/api/admin/admin-users/${id}`, {
    method: 'PUT',
    headers: authHeaders(),
    body: JSON.stringify(payload)
  }),
  deleteAdminUser: (id) => request(`/api/admin/admin-users/${id}`, {
    method: 'DELETE',
    headers: authHeaders()
  }),
  spamFilter: async (chatId, signal) => { const data = await request(`/api/admin/groups/${chatId}/spam-filter`, { headers: authHeaders(), signal }); data.settings = attachRow(`/api/admin/groups/${chatId}/spam-filter/settings`, data.settings); return data },
  saveSpamFilterSettings: (chatId, payload) => saveRow(`/api/admin/groups/${chatId}/spam-filter/settings`, payload),
  spamKeywordPreview: (chatId, payload) => request(`/api/admin/groups/${chatId}/spam-filter/keyword-preview`, { method: 'POST', headers: authHeaders(), body: JSON.stringify(payload) }),
  updateSpamFilterRule: (id, payload) => request(`/api/admin/spam-filter/rules/${id}`, {
    method: 'PUT',
    headers: authHeaders(),
    body: JSON.stringify(payload)
  }),
  groupBotAdmins: (chatId) => request(`/api/admin/groups/${chatId}/bot-admins`, { headers: authHeaders() }),
  createGroupBotAdmin: (chatId, payload) => request(`/api/admin/groups/${chatId}/bot-admins`, {
    method: 'POST',
    headers: authHeaders(),
    body: JSON.stringify(payload)
  }),
  updateGroupBotAdmin: (id, payload) => request(`/api/admin/bot-admins/${id}`, {
    method: 'PUT',
    headers: authHeaders(),
    body: JSON.stringify(payload)
  }),
  deleteGroupBotAdmin: (id) => request(`/api/admin/bot-admins/${id}`, {
    method: 'DELETE',
    headers: authHeaders()
  }),
  moderationCommands: (chatId, signal) => loadRow(`/api/admin/groups/${chatId}/moderation-commands`, signal),
  saveModerationCommands: (chatId, payload) => saveRow(`/api/admin/groups/${chatId}/moderation-commands`, payload),
  messageControl: (chatId, signal) => loadRow(`/api/admin/groups/${chatId}/message-control`, signal),
  saveMessageControl: (chatId, payload) => saveRow(`/api/admin/groups/${chatId}/message-control`, payload),
  scheduledRestrictions: (chatId) => request(`/api/admin/groups/${chatId}/scheduled-restrictions`, { headers: authHeaders() }),
  createScheduledRestriction: (chatId, payload) => request(`/api/admin/groups/${chatId}/scheduled-restrictions`, {
    method: 'POST',
    headers: authHeaders(),
    body: JSON.stringify(payload)
  }),
  updateScheduledRestriction: (id, payload) => request(`/api/admin/scheduled-restrictions/${id}`, {
    method: 'PUT',
    headers: authHeaders(),
    body: JSON.stringify(payload)
  }),
  toggleScheduledRestriction: (id, active) => request(`/api/admin/scheduled-restrictions/${id}/toggle`, {
    method: 'PATCH',
    headers: authHeaders(),
    body: JSON.stringify({ active })
  }),
  deleteScheduledRestriction: (id) => request(`/api/admin/scheduled-restrictions/${id}`, {
    method: 'DELETE',
    headers: authHeaders()
  }),
  logs: (params = {}) => {
    const query = new URLSearchParams()
    Object.entries(params).forEach(([key, value]) => {
      if (value !== undefined && value !== null && value !== '') query.set(key, value)
    })
    return request(`/api/admin/logs?${query.toString()}`, { headers: authHeaders() })
  }
}
