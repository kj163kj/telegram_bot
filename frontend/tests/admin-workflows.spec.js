import { test, expect } from '@playwright/test'

async function adminFixture(page, handler) {
  await page.addInitScript(() => localStorage.setItem('admin_token', 'fixture'))
  await page.route('**/api/**', async (route) => {
    const url = new URL(route.request().url())
    if (await handler?.(route, url)) return
    const values = {
      '/api/admin/me': { user: { id: 1, username: 'owner', role: 'super_admin' } },
      '/api/admin/groups': { items: [{ chat_id: -1, title: 'Group One', enabled: 1 }, { chat_id: -2, title: 'Group Two', enabled: 1 }] },
      '/api/admin/setup-status': { setup_required: false, values: {} },
      '/api/quiz/appearance': { site_name: 'nmVerify' }
    }
    await route.fulfill({ json: values[url.pathname] || { items: [] } })
  })
  await page.goto('/admin')
  await expect(page.getByRole('button', { name: /Group One 已启用/ })).toBeVisible()
  await page.getByRole('button', { name: /Group One 已启用/ }).click()
}

test('question pagination reaches item 101 and conflicts preserve the edited draft', async ({ page }) => {
  let submitted, writes = 0
  await adminFixture(page, async (route, url) => {
    if (url.pathname === '/api/admin/questions') {
      const index = url.searchParams.get('page') === '2' ? 101 : 1
      await route.fulfill({ json: { total: 101, pages: 2, items: [{ id: index, chat_id: -1, version: 3, content: `Question ${index}`, options: ['alpha', 'beta', 'gamma'], answer_index: 2, active: 1 }] } }); return true
    }
    if (url.pathname === '/api/admin/questions/101') {
      writes++; submitted = route.request().postDataJSON()
      await route.fulfill({ status: 409, json: { detail: 'fixture conflict' } }); return true
    }
    return false
  })
  await page.getByRole('button', { name: /题库 管理当前群/ }).click()
  await expect(page.getByText('Question 1', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: '下一页', exact: true }).click()
  await expect(page.getByText('Question 101', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: '编辑', exact: true }).click()
  const form = page.locator('form.question-sheet')
  await form.locator('input').first().fill('Question 101 changed')
  await form.getByRole('button', { name: '删除选项' }).first().click()
  await form.getByRole('button', { name: '保存题目', exact: true }).click()
  await expect(page.getByText('fixture conflict').first()).toBeVisible()
  expect(writes).toBe(1)
  expect(submitted.answer_index).toBe(1)
  expect(submitted.options).toEqual(['beta', 'gamma'])
  await expect(form.locator('input').first()).toHaveValue('Question 101 changed')
  page.once('dialog', (dialog) => dialog.dismiss())
  await form.getByRole('button', { name: '关闭', exact: true }).click()
  await expect(form).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({ path: test.info().outputPath('question-conflict.png'), fullPage: true })
})

test('group safety stays disabled while loading and records observation strategy', async ({ page }) => {
  let release, submitted
  const gate = new Promise((resolve) => { release = resolve })
  await adminFixture(page, async (route, url) => {
    if (url.pathname.endsWith('/capabilities')) { await route.fulfill({ json: { available: true, type: 'supergroup', is_forum: true, can_delete_messages: true, can_invite_users: true, can_restrict_members: false } }); return true }
    if (url.pathname.endsWith('/protection')) { await route.fulfill({ json: { active: 0, version: 1 } }); return true }
    if (url.pathname.endsWith('/settings')) {
      if (route.request().method() === 'PUT') { submitted = route.request().postDataJSON(); await route.fulfill({ json: { version: 2 } }) }
      else { await gate; await route.fulfill({ json: { _version: 1, _overrides: {}, raid_alert_enabled: '0', raid_threshold: '20', raid_window_seconds: '60', observation_enabled: '0', observation_action: 'observe', observation_minutes: '10', observation_link_enabled: '1', observation_rate_per_minute: '5', observation_mute_minutes: '10', duplicate_ad_enabled: '0', duplicate_ad_threshold: '3', duplicate_ad_action: 'observe' } }) }
      return true
    }
    return false
  })
  await page.getByRole('button', { name: /群安全 申请量告警/ }).click()
  await expect(page.getByText('正在读取配置...')).toBeVisible()
  await expect(page.locator('.admin-stage')).toHaveAttribute('disabled', '')
  release()
  await expect(page.getByRole('button', { name: /^新成员观察 已关闭/ })).toBeEnabled()
  await page.getByRole('button', { name: /^新成员观察 已关闭/ }).click()
  await expect(page.getByRole('button', { name: /^新成员观察 已开启/ })).toBeVisible()
  expect(submitted).toEqual({ values: { observation_enabled: '1' }, expected_version: 1, inherit: [] })
  await expect(page.getByRole('button', { name: /^新成员命中策略 观察并通知/ })).toBeVisible()
  await expect(page.getByText('未授权').first()).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({ path: test.info().outputPath('group-safety.png'), fullPage: true })
})

test('review claim cancellation releases the persisted claim', async ({ page }) => {
  let claims = 0, releases = 0
  await adminFixture(page, async (route, url) => {
    if (url.pathname.endsWith('/reviews')) { await route.fulfill({ json: { items: [{ id: 21, chat_id: -1, user_id: 2, message_id: 3, source: 'report', status: 'pending', evidence: 'reported message', reporter_count: 2 }] } }); return true }
    if (url.pathname.endsWith('/claim')) { claims++; await route.fulfill({ json: { success: true } }); return true }
    if (url.pathname.endsWith('/release')) { releases++; await route.fulfill({ json: { success: true } }); return true }
    return false
  })
  await page.getByRole('button', { name: /数据 查看审核状态/ }).click()
  await page.getByRole('button', { name: '认领处理', exact: true }).click()
  await expect(page.locator('form').getByText('工单 #21')).toBeVisible()
  await page.locator('form').getByRole('button', { name: '取消', exact: true }).click()
  await expect(page.getByRole('button', { name: '认领处理', exact: true })).toBeVisible()
  expect(claims).toBe(1); expect(releases).toBe(1)
})
