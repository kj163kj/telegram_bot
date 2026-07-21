const API_BASE = import.meta.env.VITE_API_BASE || ''

export const defaultAppearance = {
  site_name: 'nmVerify',
  site_logo_url: '',
  site_font_family: '"MiSans VF", MiSans, "PingFang SC", "Microsoft Yahei", HanHei SC, Arial, system-ui, sans-serif',
  site_font_url: ''
}

async function request(path, options = {}) {
  const isFormData = typeof FormData !== 'undefined' && options.body instanceof FormData
  const headers = {
    ...(isFormData ? {} : { 'Content-Type': 'application/json' }),
    ...(options.headers || {})
  }
  const response = await fetch(`${API_BASE}${path}`, {
    ...options,
    headers
  })
  const data = await response.json().catch(() => ({}))
  if (!response.ok) {
    throw new Error(data.detail || `请求失败 (${response.status})`)
  }
  return data
}

function authHeaders() {
  const token = localStorage.getItem('admin_token')
  return token ? { Authorization: `Bearer ${token}` } : {}
}

export const quizApi = {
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
  groupSettings: (chatId) => request(`/api/admin/groups/${chatId}/settings`, { headers: authHeaders() }),
  saveGroupSettings: (chatId, values) => request(`/api/admin/groups/${chatId}/settings`, {
    method: 'PUT',
    headers: authHeaders(),
    body: JSON.stringify({ values })
  }),
  setGroupStatus: (chatId, enabled) => request(`/api/admin/groups/${chatId}/status`, {
    method: 'PATCH',
    headers: authHeaders(),
    body: JSON.stringify({ enabled })
  }),
  questions: (chatId = 0) => request(`/api/admin/questions?page_size=100&chat_id=${encodeURIComponent(chatId)}`, { headers: authHeaders() }),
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
  settings: () => request('/api/admin/settings', { headers: authHeaders() }),
  saveSettings: (values) => request('/api/admin/settings', {
    method: 'PUT',
    headers: authHeaders(),
    body: JSON.stringify({ values })
  }),
  groupGuard: () => request('/api/admin/group-guard', { headers: authHeaders() }),
  saveGroupGuardMode: (mode) => request('/api/admin/group-guard/mode', {
    method: 'PUT',
    headers: authHeaders(),
    body: JSON.stringify({ mode })
  }),
  approveGroupGuardRequest: (id) => request(`/api/admin/group-guard/requests/${id}/approve`, {
    method: 'POST',
    headers: authHeaders()
  }),
  denyGroupGuardRequest: (id) => request(`/api/admin/group-guard/requests/${id}/deny`, {
    method: 'POST',
    headers: authHeaders()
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
  spamFilter: (chatId) => request(`/api/admin/groups/${chatId}/spam-filter`, { headers: authHeaders() }),
  saveSpamFilterSettings: (chatId, payload) => request(`/api/admin/groups/${chatId}/spam-filter/settings`, {
    method: 'PUT',
    headers: authHeaders(),
    body: JSON.stringify(payload)
  }),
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
  moderationCommands: (chatId) => request(`/api/admin/groups/${chatId}/moderation-commands`, { headers: authHeaders() }),
  saveModerationCommands: (chatId, payload) => request(`/api/admin/groups/${chatId}/moderation-commands`, {
    method: 'PUT',
    headers: authHeaders(),
    body: JSON.stringify(payload)
  }),
  messageControl: (chatId) => request(`/api/admin/groups/${chatId}/message-control`, { headers: authHeaders() }),
  saveMessageControl: (chatId, payload) => request(`/api/admin/groups/${chatId}/message-control`, {
    method: 'PUT',
    headers: authHeaders(),
    body: JSON.stringify(payload)
  }),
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
