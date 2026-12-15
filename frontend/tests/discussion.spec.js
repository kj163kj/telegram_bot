import { test, expect } from '@playwright/test'

const group = -1001234567890
const channel = -1001234567891

async function fixture(page, { linked = false, verification = false, username = 'news', role = 'super_admin' } = {}) {
  const calls = []
  const settings = { _version: 7, _overrides: {}, require_channel_join: verification ? '1' : '0', required_channel_chat_id: verification ? '@news' : '@old', required_channel_url: 'https://t.me/old' }
  await page.addInitScript(() => localStorage.setItem('admin_token', 'fixture'))
  await page.route('**/api/**', async (route) => {
    const req = route.request()
    const path = new URL(req.url()).pathname
    if (path.endsWith('/discussion')) {
      if (req.method() === 'POST') {
        const body = req.postDataJSON()
        calls.push(body)
        if (body.channel === '@taken') return route.fulfill({ status: 409, json: { detail: '频道已有讨论组' } })
        linked = !body.unlink
        return route.fulfill({ json: { success: true } })
      }
      return route.fulfill({ json: linked ? { channel_id: channel, username, title: 'News' } : { channel_id: 0 } })
    }
    if (path === `/api/admin/groups/${group}/settings` && req.method() === 'PUT') {
      const body = req.postDataJSON()
      calls.push(body)
      Object.assign(settings, body.values)
      return route.fulfill({ json: { success: true, version: ++settings._version } })
    }
    const values = {
      '/api/admin/me': { user: { id: 1, username: 'owner', role } },
      '/api/admin/groups': { items: [{ chat_id: group, title: 'Group One', enabled: 1 }] },
      '/api/admin/setup-status': { setup_required: false, values: {} },
      '/api/quiz/appearance': { site_name: 'nmVerify' },
      [`/api/admin/groups/${group}/settings`]: settings
    }
    return route.fulfill({ json: values[path] || { items: [] } })
  })
  await page.goto('/admin')
  await page.getByRole('button', { name: /Group One 已启用/ }).click()
  await page.getByRole('button', { name: /^频道联动/ }).click()
  return calls
}

test('link, handle a conflict and confirm unlink without changing disabled verification', async ({ page }) => {
  const calls = await fixture(page)
  await page.getByRole('button', { name: /^绑定频道/ }).click()
  const dialog = page.getByRole('dialog', { name: '绑定频道' })
  const field = dialog.getByLabel('频道 ID 或 @用户名')
  await expect(field).toHaveValue('')
  await field.fill('@taken')
  await dialog.getByRole('button', { name: '确认绑定' }).click()
  await expect(dialog).toContainText('频道已有讨论组')
  await field.fill('@news')
  await dialog.getByRole('button', { name: '确认绑定' }).click()
  const unlink = page.getByRole('button', { name: /@news.*解除联动/ })
  await expect(unlink).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await unlink.click()
  await page.getByRole('button', { name: '确认解除' }).click()
  await expect(page.getByRole('button', { name: /^绑定频道/ })).toBeVisible()
  expect(calls).toEqual(['@taken', '@news', String(channel)].map((target, i) => ({ channel: target, unlink: i === 2, expected_version: 7 })))
})

test('existing verification fixes the channel offered for discussion', async ({ page }) => {
  const calls = await fixture(page, { verification: true })
  await page.getByRole('button', { name: /^绑定频道/ }).click()
  const dialog = page.getByRole('dialog', { name: '绑定频道' })
  await expect(dialog).toContainText('@news')
  await expect(dialog.locator('input')).toHaveCount(0)
  await dialog.getByRole('button', { name: '确认绑定' }).click()
  await expect(page.getByRole('button', { name: /@news.*解除联动/ })).toBeVisible()
  expect(calls).toEqual([{ channel: '@news', unlink: false, expected_version: 7 }])
})

test('later verification offers the linked channel and replaces the stale invitation on confirmation', async ({ page }) => {
  const calls = await fixture(page, { linked: true })
  await page.getByRole('button', { name: /^入群相关设置 开启/ }).click()
  await page.getByRole('button', { name: /^加入频道/ }).click()
  await expect(page.getByText(/本群已联动 @news/)).toBeVisible()
  await page.getByRole('button', { name: /加入频道后验证 已关闭/ }).click()
  const dialog = page.getByRole('dialog', { name: '使用联动频道验证' })
  await expect(dialog.getByLabel('加入链接')).toHaveValue('https://t.me/news')
  expect(calls).toEqual([])
  await dialog.getByRole('button', { name: '确认开启' }).click()
  await expect(page.getByRole('button', { name: /加入频道后验证 已开启/ })).toBeVisible()
  expect(calls).toEqual([{ expected_version: 7, inherit: [], values: { require_channel_join: '1', required_channel_chat_id: String(channel), required_channel_url: 'https://t.me/news' } }])
})

test('group admins can inspect but cannot change shared account links', async ({ page }) => {
  await fixture(page, { linked: true, role: 'group_admin' })
  await expect(page.getByRole('button', { name: /@news.*仅超级管理员/ })).toBeDisabled()
})

test('private channel verification asks for a fresh invite and cancel leaves settings untouched', async ({ page }) => {
  const calls = await fixture(page, { linked: true, username: '' })
  await page.getByRole('button', { name: /^入群相关设置 开启/ }).click()
  await page.getByRole('button', { name: /^加入频道/ }).click()
  await expect(page.getByText(/本群已联动 News/)).toBeVisible()
  await page.getByRole('button', { name: /加入频道后验证 已关闭/ }).click()
  const dialog = page.getByRole('dialog', { name: '使用联动频道验证' })
  await expect(dialog.getByLabel('加入链接')).toHaveValue('')
  await dialog.getByRole('button', { name: '取消' }).click()
  await expect(dialog).toBeHidden()
  expect(calls).toEqual([])
  await expect(page.getByRole('button', { name: /加入频道后验证 已关闭/ })).toBeVisible()
})
