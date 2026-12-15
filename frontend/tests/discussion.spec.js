import { test, expect } from '@playwright/test'

const group = -1001234567890
const channel = -1001234567891

async function fixture(page, { linked = false, verification = false, username = 'news', role = 'super_admin', matches = true } = {}) {
  const calls = []
  const settings = { _version: 7, _overrides: {}, require_channel_join: verification ? '1' : '0', required_channel_chat_id: verification ? '@news' : '@old', required_channel_url: 'https://t.me/old' }
  await page.addInitScript(() => localStorage.setItem('admin_token', 'fixture'))
  await page.route('**/api/**', async (route) => {
    const req = route.request()
    const path = new URL(req.url()).pathname
    if (path.includes('/mtproto')) calls.push(path)
    if (path.endsWith('/discussion')) {
      if (req.method() !== 'GET') calls.push(req.method())
      return route.fulfill({ json: {
        channel_id: linked ? channel : 0,
        username: linked ? username : '',
        title: linked ? 'News' : '',
        require_channel_join: settings.require_channel_join === '1',
        required_channel_chat_id: settings.required_channel_chat_id,
        verification_matches: matches
      } })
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
  return { calls, setLinked: (value) => { linked = value } }
}

test('reads a native client link on refresh without writing settings or logging into a user account', async ({ page }) => {
  const { calls, setLinked } = await fixture(page)
  await expect(page.getByText('未联动', { exact: true })).toBeVisible()
  await expect(page.getByText(/编辑 → 讨论/)).toBeVisible()
  await expect(page.getByRole('button', { name: /^绑定频道/ })).toHaveCount(0)
  setLinked(true)
  await page.getByRole('button', { name: /^刷新联动状态/ }).click()
  await expect(page.getByText('已联动', { exact: true })).toBeVisible()
  await expect(page.getByText(`@news · ${channel}`)).toBeVisible()
  await expect(page.getByText(/编辑 → 讨论/)).toHaveCount(0)
  await expect(page.getByRole('button', { name: /解除联动/ })).toHaveCount(0)
  await expect(page.getByText(/清理账号/)).toHaveCount(0)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  setLinked(false)
  await page.getByRole('button', { name: /^刷新联动状态/ }).click()
  await expect(page.getByText('未联动', { exact: true })).toBeVisible()
  expect(calls).toEqual([])
})

test('shows the existing verification channel when linking in Telegram', async ({ page }) => {
  const { calls } = await fixture(page, { verification: true })
  await expect(page.getByText(/打开验证频道 @news/)).toBeVisible()
  expect(calls).toEqual([])
})

test('warns about a changed link without silently replacing the verification target', async ({ page }) => {
  const { calls } = await fixture(page, { linked: true, verification: true, username: 'changed', matches: false })
  await expect(page.getByRole('alert')).toContainText('自动放行已暂停')
  await expect(page.getByText(/验证目标 · @news/)).toBeVisible()
  await expect(page.getByText(`@changed · ${channel}`)).toBeVisible()
  expect(calls).toEqual([])
})

test('later verification offers the linked channel and replaces the stale invitation on confirmation', async ({ page }) => {
  const { calls } = await fixture(page, { linked: true })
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

test('authorized group admins also see the native link', async ({ page }) => {
  const { calls } = await fixture(page, { linked: true, role: 'group_admin' })
  await expect(page.getByText(`@news · ${channel}`)).toBeVisible()
  await expect(page.getByRole('button', { name: /解除联动|绑定频道/ })).toHaveCount(0)
  expect(calls).toEqual([])
})

test('private channel verification asks for a fresh invite and cancel leaves settings untouched', async ({ page }) => {
  const { calls } = await fixture(page, { linked: true, username: '' })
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
