import { test, expect } from '@playwright/test'

async function openAccountEditor(page, accounts) {
  await page.addInitScript(() => localStorage.setItem('admin_token', 'account-review-fixture'))
  await page.route('**/api/**', async (route) => {
    const path = new URL(route.request().url()).pathname
    if (await accounts(route, path)) return
    const responses = {
      '/api/admin/me': { user: { id: 1, username: 'owner', role: 'super_admin' } },
      '/api/admin/groups': { items: [{ chat_id: -101, title: 'Review Group', enabled: 1 }] },
      '/api/admin/setup-status': { setup_required: false, values: {} },
      '/api/quiz/appearance': { site_name: 'nmVerify' }
    }
    await route.fulfill({ json: responses[path] || { items: [] } })
  })
  await page.goto('/admin')
  await page.locator('.root-section-list .nav-button').filter({ hasText: '用户管理' }).click()
  await page.locator('.user-manager-list').getByRole('button', { name: '编辑', exact: true }).click()
  const form = page.locator('form.user-sheet')
  await expect(form).toBeVisible()
  return form
}

const initialAccount = {
  id: 2, version: 41, username: 'review-admin', role: 'group_admin',
  display_name: 'Original name', telegram_user_id: null, active: 1,
  first_login_completed: 1, chat_ids: [-101]
}

test('CR005 an old account draft keeps its version and cannot restore revoked access', async ({ page }) => {
  const writes = []
  let current = { ...initialAccount }
  const form = await openAccountEditor(page, async (route, path) => {
    if (path === '/api/admin/admin-users') {
      await route.fulfill({ json: { items: [current] } })
      return true
    }
    if (path !== '/api/admin/admin-users/2') return false
    const body = route.request().postDataJSON()
    writes.push(body)
    if (body.expected_version !== current.version) {
      await route.fulfill({ status: 409, json: { detail: '管理员信息或授权已更新，请重新加载后核对再保存', code: 'conflict' } })
    } else {
      current = { ...current, ...body, version: current.version + 1 }
      await route.fulfill({ json: { success: true, version: current.version } })
    }
    return true
  })
  await form.getByLabel(/显示名称/).fill('My unsaved draft')
  // Another administrator revokes access after this form was opened.
  current = { ...current, version: 42, display_name: 'Latest name', active: 0, chat_ids: [] }
  await form.getByRole('button', { name: '保存用户', exact: true }).click()
  await expect(form.getByRole('alert')).toContainText('管理员信息或授权已更新')
  await expect(form.getByLabel(/显示名称/)).toHaveValue('My unsaved draft')
  await expect(form.getByRole('button', { name: '保存用户', exact: true })).toBeDisabled()
  expect(writes).toHaveLength(1)
  expect(writes[0]).toMatchObject({ expected_version: 41, active: 1, chat_ids: [-101] })
  expect(current).toMatchObject({ version: 42, active: 0, chat_ids: [] })

  await form.getByRole('button', { name: '重新加载并放弃草稿', exact: true }).click()
  await expect(form.getByLabel(/显示名称/)).toHaveValue('Latest name')
  await expect(form.getByRole('button', { name: /启用账号 禁止继续登录/ })).toBeVisible()
  // Explicitly discarding the draft must also clear the shell's dirty marker.
  await form.getByRole('button', { name: '关闭', exact: true }).click()
  await expect(form).toHaveCount(0)
  await page.locator('.user-manager-list').getByRole('button', { name: '编辑', exact: true }).click()
  await form.getByLabel(/显示名称/).fill('Reviewed latest account')
  await form.getByRole('button', { name: '保存用户', exact: true }).click()
  await expect(form).toHaveCount(0)
  expect(writes).toHaveLength(2)
  expect(writes[1]).toMatchObject({ expected_version: 42, display_name: 'Reviewed latest account', active: 0, chat_ids: [] })
})

test('CR005 saving gives immediate feedback and prevents a second account submission', async ({ page }) => {
  let release
  const gate = new Promise(resolve => { release = resolve })
  const writes = []
  const form = await openAccountEditor(page, async (route, path) => {
    if (path === '/api/admin/admin-users') {
      await route.fulfill({ json: { items: [initialAccount] } })
      return true
    }
    if (path !== '/api/admin/admin-users/2') return false
    writes.push(route.request().postDataJSON())
    await gate
    await route.fulfill({ json: { success: true, version: 42 } })
    return true
  })
  await form.getByLabel(/显示名称/).fill('Saving name')
  await form.getByRole('button', { name: '保存用户', exact: true }).click()
  await expect.poll(() => writes.length).toBe(1)
  await expect(form).toHaveAttribute('aria-busy', 'true')
  await expect(form.getByRole('button', { name: '保存中…', exact: true })).toBeDisabled()
  await expect(form.getByLabel(/显示名称/)).toBeDisabled()
  await expect(form.getByRole('button', { name: '关闭', exact: true })).toBeDisabled()
  expect(writes[0].expected_version).toBe(41)
  release()
  await expect(form).toHaveCount(0)
  expect(writes).toHaveLength(1)
})
