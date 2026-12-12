import { test, expect } from '@playwright/test'

// 总设置 → 系统配置 holds the bot credentials, the Telegram API that the
// cleanup account and the local Bot API server share, and those two. Both
// wait for the Telegram API; its two values are saved together and the
// hash is never shown again; a new api_id reloads the cleanup account,
// which the server has logged out.
test('系统配置 saves the shared Telegram API, then switches the local Bot API on', async ({ page }, testInfo) => {
  const writes = []
  let version = 1
  let accountReads = 0
  let settings = { _version: 1, bot_token: '', site_url: 'https://verify.example.test', local_bot_api_enabled: '0', telegram_api_id: '', has_secret: { bot_token: true, telegram_api_hash: false } }
  let transport = { transport: 'cloud', switched_at: null, last_error: '' }
  await page.addInitScript(() => localStorage.setItem('admin_token', 'fixture'))
  await page.route('**/api/**', async (route) => {
    const url = new URL(route.request().url())
    if (url.pathname === '/api/admin/settings' && route.request().method() === 'PUT') {
      const body = route.request().postDataJSON()
      writes.push(body.values)
      version++
      const { telegram_api_hash: hash, ...rest } = body.values
      settings = { ...settings, ...rest, _version: version, has_secret: { ...settings.has_secret, telegram_api_hash: settings.has_secret.telegram_api_hash || Boolean(hash) } }
      await route.fulfill({ json: { version } })
      return
    }
    if (url.pathname === '/api/admin/mtproto') accountReads++
    const values = {
      '/api/admin/me': { user: { id: 1, username: 'owner', role: 'super_admin' } },
      '/api/admin/groups': { items: [] },
      '/api/admin/setup-status': { setup_required: false, values: {} },
      '/api/quiz/appearance': { site_name: 'nmVerify' },
      '/api/admin/settings': settings,
      '/api/admin/telegram-transport': transport,
      '/api/admin/mtproto': { configured: Boolean(settings.telegram_api_id && settings.has_secret.telegram_api_hash), status: 'logged_out', api_id: 0, phone: '', account_name: '', last_error: '', device: 'iPad' }
    }
    await route.fulfill({ json: values[url.pathname] || { items: [] } })
  })
  await page.goto('/admin')
  await page.locator('.root-section-list button').filter({ has: page.getByText('总设置', { exact: true }) }).click()
  // One entry: the old 清理账号 and 本地 Bot API entries are gone.
  await expect(page.getByRole('button', { name: /^系统配置/ })).toBeVisible()
  await expect(page.getByRole('button', { name: /^系统密钥/ })).toHaveCount(0)
  await expect(page.getByRole('button', { name: /^清理账号/ })).toHaveCount(0)
  await expect(page.getByRole('button', { name: /^本地 Bot API/ })).toHaveCount(0)
  await page.getByRole('button', { name: /^系统配置/ }).click()

  for (const title of ['机器人', 'Telegram API', '本地 Bot API', '清理账号']) {
    await expect(page.getByRole('region', { name: title })).toBeVisible()
  }
  await expect(page.locator('.setting-row').filter({ hasText: '当前线路' })).toContainText('官方服务器 api.telegram.org')
  const toggle = page.getByRole('button', { name: /^启用本地 Bot API/ })
  const login = page.getByRole('button', { name: /^登录账号/ })
  const app = page.getByRole('button', { name: /^api_id 与 api_hash/ })
  await expect(toggle).toBeDisabled()
  await expect(login).toBeDisabled()
  await expect(login).toContainText('先填写上方的 Telegram API')
  await expect(app).toContainText('未设置')

  // Both values in one dialog; a malformed hash is caught before saving.
  await app.click()
  let sheet = page.getByRole('dialog', { name: 'Telegram API' })
  await sheet.getByLabel('api_id').fill('12345678')
  await sheet.getByLabel('api_hash').fill('not-a-hash')
  await sheet.getByRole('button', { name: '保存' }).click()
  await expect(sheet.getByText('api_hash 应为 32 位十六进制字符')).toBeVisible()
  expect(writes).toEqual([])
  await sheet.getByLabel('api_hash').fill('0123456789abcdef0123456789abcdef')
  await sheet.getByRole('button', { name: '保存' }).click()
  await expect(sheet).toHaveCount(0)
  expect(writes).toEqual([{ telegram_api_id: '12345678', telegram_api_hash: '0123456789abcdef0123456789abcdef' }])
  await expect(app).toContainText('已配置 · 12345678')
  await expect(login).toBeEnabled()

  // The hash is never shown; left empty it is kept. A new api_id reloads
  // the cleanup account.
  const readsBefore = accountReads
  await app.click()
  sheet = page.getByRole('dialog', { name: 'Telegram API' })
  await expect(sheet.getByLabel('api_id')).toHaveValue('12345678')
  await expect(sheet.getByLabel('api_hash')).toHaveValue('')
  await expect(sheet.getByLabel('api_hash')).toHaveAttribute('placeholder', '已配置，留空则不修改')
  await sheet.getByLabel('api_id').fill('87654321')
  await sheet.getByRole('button', { name: '保存' }).click()
  await expect(sheet).toHaveCount(0)
  expect(writes[1]).toEqual({ telegram_api_id: '87654321' })
  await expect.poll(() => accountReads).toBeGreaterThan(readsBefore)

  await expect(toggle).toBeEnabled()
  await toggle.click()
  await expect(toggle).toHaveAttribute('aria-pressed', 'true')
  expect(writes[2]).toEqual({ local_bot_api_enabled: '1' })
  await expect(page.getByText('正在切换到本地服务器')).toBeVisible()
  // The bot switches; the page picks it up on its next poll.
  transport = { transport: 'local', switched_at: '2026-12-12 08:00:00', last_error: '' }
  await expect(page.locator('.setting-row').filter({ hasText: '当前线路' })).toContainText('本地 Bot API 服务器', { timeout: 8000 })
  await expect(page.getByText('正在切换到本地服务器')).toHaveCount(0)
  if (testInfo.project.name === 'desktop') expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})
