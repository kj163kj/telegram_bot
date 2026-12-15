import { test, expect } from '@playwright/test'

const group = -1001234567890
const channel = -1001234567891

async function fixture(page, { linked = false, verification = false, username = 'news', role = 'super_admin', matches = true, saveError = null } = {}) {
  const calls = []
  let version = 0
  let controls = { enabled: false, comments_enabled: true, auto_pin: true, buttons_enabled: false, button_columns: 2, buttons: [] }
  const settings = { _version: 7, _overrides: {}, require_channel_join: verification ? '1' : '0', required_channel_chat_id: verification ? '@news' : '@old', required_channel_url: 'https://t.me/old' }
  await page.addInitScript(() => localStorage.setItem('admin_token', 'fixture'))
  await page.route('**/api/**', async (route) => {
    const req = route.request()
    const path = new URL(req.url()).pathname
    if (path.includes('/mtproto')) calls.push(path)
    if (path.endsWith('/discussion')) {
      if (req.method() === 'PUT') {
        const body = req.postDataJSON()
        calls.push(body)
        if (saveError) return route.fulfill({ status: 400, json: { detail: saveError } })
        if (body.expected_version !== version || body.channel_id !== channel) return route.fulfill({ status: 409, json: { detail: '请刷新联动状态' } })
        controls = body.settings
        return route.fulfill({ json: { settings: controls, version: ++version } })
      }
      if (req.method() !== 'GET') calls.push(req.method())
      return route.fulfill({ json: {
        channel_id: linked ? channel : 0,
        username: linked ? username : '',
        title: linked ? 'News' : '',
        require_channel_join: settings.require_channel_join === '1',
        required_channel_chat_id: settings.required_channel_chat_id,
        verification_matches: matches,
        ...(linked ? { settings: controls, version } : {})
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
  await expect(page.getByText('未关联', { exact: true })).toBeVisible()
  await expect(page.getByText(/编辑 → 讨论/)).toBeVisible()
  await expect(page.getByRole('button', { name: /^启用频道联动/ })).toBeDisabled()
  await expect(page.getByRole('button', { name: /^频道评论区/ })).toBeDisabled()
  await expect(page.getByRole('button', { name: /^绑定频道/ })).toHaveCount(0)
  setLinked(true)
  await page.getByRole('button', { name: /^刷新联动状态/ }).click()
  await expect(page.getByText('已关联', { exact: true })).toBeVisible()
  await expect(page.getByText(`@news · ${channel}`)).toBeVisible()
  await expect(page.getByText(/编辑 → 讨论/)).toHaveCount(0)
  await expect(page.getByRole('button', { name: /解除联动/ })).toHaveCount(0)
  await expect(page.getByText(/清理账号/)).toHaveCount(0)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  setLinked(false)
  await page.getByRole('button', { name: /^刷新联动状态/ }).click()
  await expect(page.getByText('未关联', { exact: true })).toBeVisible()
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
  await expect(page.locator('.admin-page').getByRole('button', { name: /^入群相关设置/ })).toHaveCount(0)
  if (test.info().project.name === 'mobile') await page.getByRole('button', { name: '返回功能列表' }).click()
  await page.getByRole('button', { name: /入群相关设置 配置当前群/ }).click()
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
  await expect(page.getByRole('button', { name: /^启用频道联动/ })).toBeDisabled()
  await expect(page.getByRole('button', { name: /^频道评论区/ })).toBeDisabled()
  await expect(page.getByRole('button', { name: /^编辑按钮与布局/ })).toBeDisabled()
  expect(calls).toEqual([])
})

test('private channel verification asks for a fresh invite and cancel leaves settings untouched', async ({ page }) => {
  const { calls } = await fixture(page, { linked: true, username: '' })
  await expect(page.locator('.admin-page').getByRole('button', { name: /^入群相关设置/ })).toHaveCount(0)
  if (test.info().project.name === 'mobile') await page.getByRole('button', { name: '返回功能列表' }).click()
  await page.getByRole('button', { name: /入群相关设置 配置当前群/ }).click()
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

test('saves independent switches, previews new post buttons and keeps the layout after reload', async ({ page }) => {
  const { calls } = await fixture(page, { linked: true })
  const master = page.getByRole('button', { name: /^启用频道联动/ })
  const pin = page.getByRole('button', { name: /^群内自动置顶/ })
  const buttons = page.getByRole('button', { name: /^自定义按钮/ })
  const edit = page.getByRole('button', { name: /^编辑按钮与布局/ })
  await expect(master).toHaveAttribute('aria-pressed', 'false')
  await expect(pin).toBeDisabled()
  await master.click()
  await pin.click()
  await expect(pin).toHaveAttribute('aria-pressed', 'false')
  await buttons.click()
  const dialog = page.getByRole('dialog', { name: '编辑频道帖子按钮' })
  await dialog.getByLabel('按钮 1 文字').fill('首页')
  await dialog.getByLabel('按钮 1 链接').fill('javascript:alert(1)')
  await dialog.getByRole('button', { name: '保存并开启' }).click()
  await expect(dialog.getByText(/按钮链接必须使用/)).toBeVisible()
  expect(calls).toHaveLength(2)
  await dialog.getByLabel('按钮 1 链接').fill('https://example.com')
  await dialog.getByRole('button', { name: '添加按钮' }).click()
  await dialog.getByLabel('按钮 2 文字').fill('加入讨论')
  await dialog.getByLabel('按钮 2 链接').fill('tg://resolve?domain=example')
  await dialog.getByRole('radio', { name: '1', exact: true }).click()
  const preview = dialog.locator('.verification-success-preview')
  await expect(preview.getByText('加入讨论')).toBeVisible()
  expect(await preview.locator('span').evaluateAll(nodes => nodes[1].offsetTop > nodes[0].offsetTop)).toBe(true)
  expect(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth + 1)).toBe(true)
  await dialog.getByRole('button', { name: '保存并开启' }).click()
  await expect(dialog).toBeHidden()
  await expect(buttons).toHaveAttribute('aria-pressed', 'true')
  expect(calls.at(-1)).toEqual({
    channel_id: channel, expected_version: 2,
    settings: { enabled: true, comments_enabled: true, auto_pin: false, buttons_enabled: true, button_columns: 1,
      buttons: [{ text: '首页', url: 'https://example.com' }, { text: '加入讨论', url: 'tg://resolve?domain=example' }] }
  })
  await page.getByRole('button', { name: /^刷新联动状态/ }).click()
  await expect(edit).toContainText('2 个 · 每行 1 个')
  await buttons.click()
  await expect(buttons).toHaveAttribute('aria-pressed', 'false')
  await expect(edit).toContainText('加入讨论')
  await buttons.click()
  await expect(buttons).toHaveAttribute('aria-pressed', 'true')
  await edit.click()
  await dialog.getByRole('button', { name: '删除按钮' }).first().click()
  await dialog.getByRole('button', { name: '删除按钮' }).click()
  await dialog.getByRole('button', { name: '保存设置' }).click()
  await expect(buttons).toHaveAttribute('aria-pressed', 'false')
  await expect(edit).toContainText('未设置')
  await master.click()
  await expect(buttons).toBeDisabled()
  expect(calls.at(-1).settings.enabled).toBe(false)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})

test('a rejected switch stays off and reports the save failure separately from link status', async ({ page }) => {
  const { calls } = await fixture(page, { linked: true, saveError: '缺少频道编辑消息权限' })
  const master = page.getByRole('button', { name: /^启用频道联动/ })
  await master.click()
  await expect(page.locator('.admin-page [role="alert"]')).toContainText('缺少频道编辑消息权限')
  await expect(master).toHaveAttribute('aria-pressed', 'false')
  await expect(page.getByText('已关联', { exact: true })).toBeVisible()
  expect(calls).toHaveLength(1)
})

test('comment switch in linkage settings requires confirmation and pauses only group pins', async ({ page }) => {
  const { calls } = await fixture(page, { linked: true })
  const section = page.getByRole('region', { name: '联动设置' })
  const master = section.getByRole('button', { name: /^启用频道联动/ })
  const comments = section.getByRole('button', { name: /^频道评论区/ })
  const pin = section.getByRole('button', { name: /^群内自动置顶/ })
  const dialog = page.getByRole('dialog', { name: '关闭新帖评论区？' })
  await expect(comments).toBeDisabled()
  await expect(comments).toContainText('跟随 Telegram')
  expect(calls).toEqual([])
  await master.click()
  await expect(comments).toHaveAttribute('aria-pressed', 'true')
  await comments.click()
  await expect(dialog).toContainText('删除的副本无法恢复')
  await dialog.getByRole('button', { name: '取消' }).click()
  await expect(dialog).toBeHidden()
  expect(calls).toHaveLength(1)
  await expect(comments).toHaveAttribute('aria-pressed', 'true')
  await comments.click()
  await dialog.getByRole('button', { name: '确认关闭评论' }).click()
  await expect(comments).toHaveAttribute('aria-pressed', 'false')
  await expect(pin).toBeDisabled()
  await expect(pin).toContainText('不适用')
  await expect(page.getByRole('button', { name: /^自定义按钮/ })).toBeEnabled()
  expect(calls.at(-1)).toMatchObject({ channel_id: channel, expected_version: 1, confirm_disable_comments: true, settings: { comments_enabled: false, auto_pin: true } })
  await page.getByRole('button', { name: /^刷新联动状态/ }).click()
  await expect(comments).toContainText('已关闭')
  await master.click()
  await expect(comments).toContainText('跟随 Telegram')
  await master.click()
  await dialog.getByRole('button', { name: '启用联动并关闭评论' }).click()
  await expect(comments).toBeEnabled()
  expect(calls.at(-1).confirm_disable_comments).toBe(true)
  await comments.click()
  await expect(comments).toHaveAttribute('aria-pressed', 'true')
  await expect(pin).toBeEnabled()
  await expect(pin).toHaveAttribute('aria-pressed', 'true')
  expect(calls.at(-1).confirm_disable_comments).toBeUndefined()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})
