import { test, expect } from '@playwright/test'

// 总设置 → 本地 Bot API: the switch needs both values, the hash is never
// shown again once saved, and the page follows the transport the bot uses.
test('the local Bot API page saves the pair, switches on and follows the transport', async ({ page }, testInfo) => {
  const writes = []
  let version = 1
  let settings = { _version: 1, local_bot_api_enabled: '0', local_bot_api_id: '', has_secret: { local_bot_api_hash: false } }
  let transport = { transport: 'cloud', switched_at: null, last_error: '' }
  await page.addInitScript(() => localStorage.setItem('admin_token', 'fixture'))
  await page.route('**/api/**', async (route) => {
    const url = new URL(route.request().url())
    if (url.pathname === '/api/admin/settings' && route.request().method() === 'PUT') {
      const body = route.request().postDataJSON()
      writes.push(body.values)
      version++
      const { local_bot_api_hash: hash, ...rest } = body.values
      settings = { ...settings, ...rest, _version: version, has_secret: { local_bot_api_hash: settings.has_secret.local_bot_api_hash || Boolean(hash) } }
      await route.fulfill({ json: { version } })
      return
    }
    const values = {
      '/api/admin/me': { user: { id: 1, username: 'owner', role: 'super_admin' } },
      '/api/admin/groups': { items: [] },
      '/api/admin/setup-status': { setup_required: false, values: {} },
      '/api/quiz/appearance': { site_name: 'nmVerify' },
      '/api/admin/settings': settings,
      '/api/admin/telegram-transport': transport
    }
    await route.fulfill({ json: values[url.pathname] || { items: [] } })
  })
  await page.goto('/admin')
  await page.getByRole('button', { name: /总设置/ }).first().click()
  await page.getByRole('button', { name: /本地 Bot API/ }).first().click()
  await expect(page.locator('.setting-row').filter({ hasText: '机器人请求与消息接收' })).toContainText('官方服务器 api.telegram.org')
  const toggle = page.getByRole('button', { name: /^启用本地 Bot API/ })
  await expect(toggle).toBeDisabled()

  await page.getByRole('button', { name: /^api_id/ }).click()
  let sheet = page.getByRole('dialog', { name: 'api_id' })
  await sheet.locator('input').fill('39383481')
  await sheet.getByRole('button', { name: '完成' }).click()
  await expect(sheet).toHaveCount(0)
  await page.getByRole('button', { name: /^api_hash/ }).click()
  sheet = page.getByRole('dialog', { name: 'api_hash' })
  await expect(sheet.locator('input')).toHaveValue('')
  await sheet.locator('input').fill('0123456789abcdef0123456789abcdef')
  await sheet.getByRole('button', { name: '完成' }).click()
  await expect(sheet).toHaveCount(0)
  await expect(page.getByRole('button', { name: /^api_hash/ })).toContainText('已配置')
  expect(writes).toEqual([{ local_bot_api_id: '39383481' }, { local_bot_api_hash: '0123456789abcdef0123456789abcdef' }])

  await expect(toggle).toBeEnabled()
  await toggle.click()
  await expect(toggle).toHaveAttribute('aria-pressed', 'true')
  expect(writes[2]).toEqual({ local_bot_api_enabled: '1' })
  await expect(page.getByText('正在切换到本地服务器')).toBeVisible()
  // The bot switches; the page picks it up on its next poll.
  transport = { transport: 'local', switched_at: '2026-12-12 08:00:00', last_error: '' }
  await expect(page.locator('.setting-row').filter({ hasText: '机器人请求与消息接收' })).toContainText('本地 Bot API 服务器', { timeout: 8000 })
  await expect(page.getByText('正在切换到本地服务器')).toHaveCount(0)
  if (testInfo.project.name === 'desktop') expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})
