import { test, expect } from '@playwright/test'

async function adminFixture(page, handler) {
  await page.addInitScript(() => localStorage.setItem('admin_token', 'fixture'))
  await page.route('**/api/**', async (route) => {
    const url = new URL(route.request().url())
    if (await handler(route, url)) return
    const values = {
      '/api/admin/me': { user: { id: 1, username: 'owner', role: 'super_admin' } },
      '/api/admin/groups': { items: [{ chat_id: -1001234567890, title: 'Group One', enabled: 1 }] },
      '/api/admin/setup-status': { setup_required: false, values: {} },
      '/api/quiz/appearance': { site_name: 'nmVerify' },
      '/api/admin/settings': { _version: 1, has_secret: {} }
    }
    await route.fulfill({ json: values[url.pathname] || { items: [] } })
  })
  await page.goto('/admin')
  await expect(page.getByRole('button', { name: /Group One 已启用/ })).toBeVisible()
}

test('a super administrator logs the cleanup account in with a code and the two-step password', async ({ page }) => {
  const calls = []
  let account = { configured: true, status: 'logged_out', api_id: 12345678, phone: '', account_name: '', last_error: '', device: 'iPad' }
  await adminFixture(page, async (route, url) => {
    if (url.pathname === '/api/admin/settings') {
      await route.fulfill({ json: { _version: 1, telegram_api_id: '12345678', has_secret: { telegram_api_hash: true } } })
      return true
    }
    if (!url.pathname.startsWith('/api/admin/mtproto')) return false
    const body = route.request().method() === 'POST' ? route.request().postDataJSON() : null
    calls.push([url.pathname, body])
    if (url.pathname === '/api/admin/mtproto/code') {
      account = { ...account, status: 'code_sent', phone: '+861****0000' }
      await route.fulfill({ json: { status: 'code_sent' } })
    } else if (url.pathname === '/api/admin/mtproto/sign-in') {
      if (body.code === '11111') {
        await route.fulfill({ status: 400, json: { detail: '验证码不正确' } })
        return true
      }
      account = { ...account, status: 'password_needed' }
      await route.fulfill({ json: { status: 'password_needed' } })
    } else if (url.pathname === '/api/admin/mtproto/password') {
      account = { ...account, status: 'active', account_name: 'Cleaner @cleaner' }
      await route.fulfill({ json: { status: 'active' } })
    } else {
      await route.fulfill({ json: account })
    }
    return true
  })
  await page.locator('.root-section-list button').filter({ has: page.getByText('总设置', { exact: true }) }).click()
  await page.getByRole('button', { name: /^系统配置/ }).click()
  const section = page.getByRole('region', { name: '清理账号' })
  await expect(section).toContainText('设备显示为 iPad')
  await expect(page.getByRole('button', { name: /^登录账号/ })).toContainText('未登录')

  await page.getByRole('button', { name: /^登录账号/ }).click()
  // The account logs in with the Telegram API of 系统配置: only the phone.
  const sheet = page.getByRole('dialog', { name: '登录 Telegram 用户账号' })
  await expect(sheet.getByLabel('api_id')).toHaveCount(0)
  await sheet.getByLabel('手机号').fill('+8613800000000')
  await sheet.getByRole('button', { name: '获取验证码' }).click()

  const codeSheet = page.getByRole('dialog', { name: '输入验证码' })
  await codeSheet.getByLabel('验证码').fill('11111')
  await codeSheet.getByRole('button', { name: '登录' }).click()
  await expect(codeSheet.getByText('验证码不正确')).toBeVisible()
  await codeSheet.getByLabel('验证码').fill('22222')
  await codeSheet.getByRole('button', { name: '登录' }).click()

  const passwordSheet = page.getByRole('dialog', { name: '输入两步验证密码' })
  await passwordSheet.getByLabel('两步验证密码').fill('secret-password')
  await passwordSheet.getByRole('button', { name: '确认' }).click()
  await expect(passwordSheet).toBeHidden()
  await expect(page.getByRole('button', { name: /^重新登录/ })).toContainText('已登录 · Cleaner @cleaner')
  await expect(page.getByRole('button', { name: /退出登录/ })).toBeVisible()

  const posts = calls.filter(([, body]) => body)
  expect(posts.map(([path]) => path)).toEqual(['/api/admin/mtproto/code', '/api/admin/mtproto/sign-in', '/api/admin/mtproto/sign-in', '/api/admin/mtproto/password'])
  expect(posts[0][1]).toEqual({ phone: '+8613800000000' })
  expect(posts[3][1]).toEqual({ password: 'secret-password' })
})

test('a group page shows the cleanup schedule, its last run and records', async ({ page }) => {
  const writes = []
  const runs = []
  let accountStatus = 'logged_out'
  await adminFixture(page, async (route, url) => {
    if (url.pathname === '/api/admin/groups/-1001234567890/settings') {
      if (route.request().method() === 'PUT') {
        writes.push(route.request().postDataJSON().values)
        await route.fulfill({ json: { success: true, version: 2 + writes.length } })
      } else {
        await route.fulfill({ json: { _version: 2, _overrides: {}, deleted_cleanup_enabled: '0', deleted_cleanup_interval_hours: '24' } })
      }
      return true
    }
    if (url.pathname === '/api/admin/groups/-1001234567890/deleted-cleanup/run') {
      runs.push(true)
      await route.fulfill({ json: { success: true } })
      return true
    }
    if (url.pathname === '/api/admin/groups/-1001234567890/deleted-cleanup') {
      await route.fulfill({ json: {
        account: { status: accountStatus, name: 'Cleaner' },
        run: { status: 'done', started_at: '2026-12-06T08:00:00', finished_at: '2026-12-06T08:01:00', removed_checked: 12, members_checked: 340, unbanned: 3, kicked: 2, last_error: '' },
        totals: { unbanned: 7, kicked: 4 },
        records: [
          { id: 2, user_id: 7001, action: 'kick', status: 'done', error: '', created_at: '2026-12-06T08:00:30' },
          { id: 1, user_id: 7000, action: 'unban', status: 'failed', error: '用户不可移出', created_at: '2026-12-06T08:00:10' }
        ]
      } })
      return true
    }
    return false
  })
  await page.getByRole('button', { name: /Group One 已启用/ }).click()
  await page.getByRole('button', { name: /注销账号清理 定期清除已注销的账号/ }).click()
  await expect(page.getByRole('heading', { name: '注销账号清理' }).first()).toBeVisible()
  await expect(page.getByText('检查已移除用户 12 人、群成员 340 人')).toBeVisible()
  await expect(page.getByText('ID 7001 · 移出群')).toBeVisible()
  await expect(page.getByText(/ID 7000 · 移出已移除用户列表/)).toBeVisible()
  await expect(page.getByText(/用户不可移出/)).toBeVisible()
  // Without a logged-in account the run button is off.
  await expect(page.getByRole('button', { name: /立即清理/ })).toBeDisabled()
  await expect(page.getByText(/清理账号未登录：开启后也不会执行/)).toBeVisible()

  await page.getByRole('button', { name: /定期清理注销账号/ }).click()
  await expect.poll(() => writes).toEqual([{ deleted_cleanup_enabled: '1' }])

  accountStatus = 'active'
  await page.reload()
  await page.getByRole('button', { name: /Group One 已启用/ }).click()
  await page.getByRole('button', { name: /注销账号清理 定期清除已注销的账号/ }).click()
  await page.getByRole('button', { name: /立即清理/ }).click()
  await expect(page.getByText('已加入清理队列，约 1 分钟内开始。')).toBeVisible()
  expect(runs).toHaveLength(1)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})
