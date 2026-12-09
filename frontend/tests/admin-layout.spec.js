import { test, expect } from '@playwright/test'

// Layout fixes: 日志 lives under 数据, 题库 under 入群相关设置, long menus and
// dialogs scroll on short screens, and the tab rows scroll sideways.
async function adminFixture(page, settings = {}) {
  await page.addInitScript(() => localStorage.setItem('admin_token', 'fixture'))
  await page.route('**/api/**', async (route) => {
    const url = new URL(route.request().url())
    const values = {
      '/api/admin/me': { user: { id: 1, username: 'owner', role: 'super_admin' } },
      '/api/admin/groups': { items: [{ chat_id: -1, title: 'Group One', enabled: 1 }] },
      '/api/admin/setup-status': { setup_required: false, values: {} },
      '/api/quiz/appearance': { site_name: 'nmVerify' },
      '/api/admin/groups/-1/settings': { _version: 1, _overrides: {}, ...settings },
      '/api/admin/logs': { items: [{ id: 1, category: 'verification', event_type: 'join_request', result: 'success', created_at: '2026-12-07 10:00:00', chat_id: -1, details: {} }], page: 1, pages: 1, total: 1 }
    }
    await route.fulfill({ json: values[url.pathname] || { items: [], total: 0, pages: 1 } })
  })
  await page.goto('/admin')
  await page.getByRole('button', { name: /Group One 已启用/ }).click()
}

test('日志 is a tab of 数据 and 题库 a page of 入群相关设置', async ({ page }, testInfo) => {
  await adminFixture(page)
  const features = page.locator('.drilled-feature-list')
  await expect(features.getByRole('button', { name: /^日志/ })).toHaveCount(0)
  await expect(features.getByRole('button', { name: /^题库/ })).toHaveCount(0)

  await page.getByRole('button', { name: /数据 查看审核状态/ }).click()
  const tabs = page.getByRole('navigation', { name: '数据分类' })
  await tabs.getByRole('button', { name: '日志', exact: true }).click()
  await expect(page.getByText('入群申请').first()).toBeVisible()
  await expect(page.locator('.log-filter-band')).toBeVisible()
  // The selected tab is scrolled into view, and nothing overflows the page.
  const tabBox = await tabs.getByRole('button', { name: '日志', exact: true }).boundingBox()
  const rowBox = await tabs.boundingBox()
  expect(tabBox.x + tabBox.width).toBeLessThanOrEqual(rowBox.x + rowBox.width + 1)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)

  if (testInfo.project.name === 'mobile') await page.getByRole('button', { name: '返回功能列表' }).click()
  await page.getByRole('button', { name: /入群相关设置 配置当前群/ }).click()
  await expect(page.locator('.setting-row').filter({ hasText: '验证模式' })).toBeVisible()
  await expect(page.getByRole('navigation', { name: '入群相关设置分类' })).toHaveCount(0)
  await page.getByRole('button', { name: /^题库/ }).click()
  await expect(page.getByRole('navigation', { name: '当前位置' })).toContainText('入群相关设置题库')
  await expect(page.getByRole('button', { name: /新增题目/ }).first()).toBeVisible()
  await expect(page.locator('.setting-row').filter({ hasText: '验证模式' })).toBeHidden()
  await page.getByRole('button', { name: '返回入群相关设置' }).click()
  await expect(page.locator('.setting-row').filter({ hasText: '验证模式' })).toBeVisible()
})

test('the feature list scrolls on a short window', async ({ page }, testInfo) => {
  test.skip(testInfo.project.name === 'mobile', 'desktop layout')
  await page.setViewportSize({ width: 1280, height: 560 })
  await adminFixture(page)
  const list = page.locator('.drilled-feature-list')
  const box = await list.boundingBox()
  await page.mouse.move(box.x + box.width / 2, box.y + 80)
  await page.mouse.wheel(0, 2000)
  const last = list.getByRole('button', { name: /注销账号清理/ })
  await expect.poll(async () => { const b = await last.boundingBox(); return b.y + b.height <= 560 }).toBe(true)
  await last.click()
  await expect(page.getByRole('heading', { name: '注销账号清理', level: 2 })).toBeVisible()
})

test('a long verification message keeps its save button reachable on a short phone', async ({ page }, testInfo) => {
  test.skip(testInfo.project.name !== 'mobile', 'phone layout')
  await page.setViewportSize({ width: 375, height: 560 })
  const buttons = JSON.stringify([1, 2, 3].map((n) => ({ text: `B${n}`, url: `https://t.me/b${n}` })))
  await adminFixture(page, { verification_success_group_message: '很长的消息'.repeat(200), verification_success_group_buttons: buttons })
  await page.getByRole('button', { name: /入群相关设置 配置当前群/ }).click()
  await page.getByRole('button', { name: /^结果通知/ }).click()
  await page.getByRole('button', { name: /^群内消息/ }).first().click()
  const dialog = page.getByRole('dialog', { name: '群内验证成功消息' })
  const save = dialog.getByRole('button', { name: '保存设置' })
  const box = await dialog.boundingBox()
  await page.mouse.move(box.x + box.width / 2, box.y + 100)
  await page.mouse.wheel(0, 3000)
  await expect.poll(async () => { const b = await save.boundingBox(); return b.y + b.height <= 560 }).toBe(true)
})

// Settings pages keep the common settings on the first level and open the
// rest as second-level pages in the same pane, with a way back.
test('settings pages open second-level pages and come back', async ({ page }) => {
  await adminFixture(page, { quiz_count: '3', required_correct_count: '2', verification_success_group_enabled: '1' })
  await page.getByRole('button', { name: /入群相关设置 配置当前群/ }).click()
  for (const title of ['基本', '验证内容', '时限', '消息与通知', '防护']) {
    await expect(page.locator('.setting-section-header h2', { hasText: title }).first()).toBeVisible()
  }
  await expect(page.getByRole('button', { name: /^答题/ })).toContainText('抽 3 题 · 答对 2 题')
  await expect(page.getByRole('button', { name: /^结果通知/ })).toContainText('已开启 1/6')
  // Rows that moved down a level are not on the first level any more.
  await expect(page.getByRole('button', { name: /^每次抽题数量/ })).toHaveCount(0)

  await page.getByRole('button', { name: /^结果通知/ }).click()
  const crumb = page.getByRole('navigation', { name: '当前位置' })
  await expect(crumb).toContainText('入群相关设置结果通知')
  for (const title of ['验证成功', '验证失败', '验证超时']) {
    await expect(page.locator('.setting-section-header h2', { hasText: title })).toBeVisible()
  }
  await expect(page.getByRole('button', { name: /^群内通知/ })).toHaveCount(3)
  await page.getByRole('button', { name: '返回入群相关设置' }).click()
  await expect(crumb).toHaveCount(0)
  await expect(page.getByRole('button', { name: /^答题/ })).toBeVisible()

  // 验证模式 and 题库 sit with the other verification content, not under 基本.
  const sectionRows = (title) => page.locator('.setting-section').filter({ has: page.locator('.setting-section-header h2', { hasText: new RegExp(`^${title}$`) }) }).locator('.setting-row strong')
  await expect(sectionRows('基本')).toHaveText(['群验证开关', '入群方式'])
  await expect(sectionRows('验证内容')).toHaveText(['验证模式', '答题', '题库', '加入频道'])
  await page.getByRole('button', { name: /^答题/ }).click()
  await expect(page.getByRole('button', { name: /^每次抽题数量/ })).toBeVisible()
  await expect(page.getByRole('button', { name: /^题库/ })).toHaveCount(0)
})

test('指令管理 lists the commands and opens one per page', async ({ page }) => {
  await adminFixture(page)
  await page.getByRole('button', { name: /指令管理 管理/ }).click()
  const rows = page.locator('.setting-section .setting-row')
  await expect(rows).toHaveCount(9)
  await expect(page.getByRole('button', { name: /^触发次数/ })).toHaveCount(0)
  await page.getByRole('button', { name: /^\/warn/ }).click()
  await expect(page.getByRole('navigation', { name: '当前位置' })).toContainText('指令管理/warn')
  await expect(page.getByRole('button', { name: /^触发次数/ })).toBeVisible()
  // The command's settings line up with the header above them.
  const header = await page.locator('.setting-subpage-header').boundingBox()
  const list = await page.locator('.setting-subpage .settings-list').first().boundingBox()
  expect(Math.abs(list.x - header.x)).toBeLessThanOrEqual(1)
  expect(Math.abs(list.x + list.width - header.x - header.width)).toBeLessThanOrEqual(1)
  await expect(page.getByRole('button', { name: /^\/mute/ })).toHaveCount(0)
  await page.getByRole('button', { name: '返回指令管理' }).click()
  await expect(rows).toHaveCount(9)
})

// A super administrator makes the bot leave a group from the group list:
// swipe the group left, then press 退出.
async function leaveFixture(page, role = 'super_admin') {
  const leaves = []
  await page.addInitScript(() => localStorage.setItem('admin_token', 'fixture'))
  await page.route('**/api/**', async (route) => {
    const url = new URL(route.request().url())
    if (url.pathname === '/api/admin/groups/-1/leave') {
      leaves.push(route.request().method())
      await route.fulfill({ json: { success: true, enabled: 0, status_locked: true } })
      return
    }
    const values = {
      '/api/admin/me': { user: { id: 1, username: 'owner', role } },
      '/api/admin/groups': { items: [{ chat_id: 0, title: '默认题库', enabled: 1 }, { chat_id: -1, title: 'Group One', enabled: 1 }, { chat_id: -2, title: 'Group Two', enabled: 1 }] },
      '/api/admin/setup-status': { setup_required: false, values: {} },
      '/api/quiz/appearance': { site_name: 'nmVerify' },
      '/api/admin/groups/-1/settings': { _version: 1, _overrides: {} }
    }
    await route.fulfill({ json: values[url.pathname] || { items: [], total: 0, pages: 1 } })
  })
  await page.goto('/admin')
  await expect(page.getByRole('button', { name: /Group One 已启用/ })).toBeVisible()
  return leaves
}

async function swipeLeft(page, target, distance = 120) {
  const box = await target.boundingBox()
  const y = box.y + box.height / 2
  const start = box.x + box.width - 20
  const event = (type, x) => target.dispatchEvent(type, { pointerId: 7, pointerType: 'touch', isPrimary: true, button: 0, buttons: type === 'pointerup' ? 0 : 1, clientX: x, clientY: y, bubbles: true })
  await event('pointerdown', start)
  for (let step = 1; step <= 6; step++) await event('pointermove', start - (distance * step) / 6)
  await event('pointerup', start - distance)
}

test('swiping a group left offers 退出, which asks first and leaves once', async ({ page }, testInfo) => {
  test.skip(testInfo.project.name !== 'mobile', 'touch swipe')
  const leaves = await leaveFixture(page)
  const row = page.getByRole('button', { name: /Group One 已启用/ })
  const action = page.getByRole('button', { name: '让 Bot 退出 Group One' })
  await expect(action).toHaveCount(0)
  // A short swipe springs back.
  await swipeLeft(page, row, 25)
  await expect(action).toHaveCount(0)
  await swipeLeft(page, row)
  await expect(action).toBeVisible()
  // The swipe did not open the group.
  await expect(page.getByRole('button', { name: /入群相关设置 配置当前群/ })).toHaveCount(0)
  page.once('dialog', (dialog) => dialog.dismiss())
  await action.click()
  expect(leaves).toEqual([])
  page.once('dialog', (dialog) => dialog.accept())
  await action.click()
  await expect(page.getByRole('button', { name: /Group One 不可启用/ })).toBeVisible()
  await expect(action).toHaveCount(0)
  expect(leaves).toEqual(['POST'])
})

test('a mouse opens 退出 with a right click or the left arrow, and a click closes it', async ({ page }, testInfo) => {
  test.skip(testInfo.project.name === 'mobile', 'mouse and keyboard')
  const leaves = await leaveFixture(page)
  const row = page.getByRole('button', { name: /Group One 已启用/ })
  const action = page.getByRole('button', { name: '让 Bot 退出 Group One' })
  await row.click({ button: 'right' })
  await expect(action).toBeVisible()
  // Clicking the open row closes it instead of opening the group.
  await row.click()
  await expect(action).toHaveCount(0)
  await expect(page.getByRole('button', { name: /入群相关设置 配置当前群/ })).toHaveCount(0)
  await row.focus()
  await page.keyboard.press('ArrowLeft')
  await expect(action).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(action).toHaveCount(0)
  // Only one group is open at a time, and the default bank has no action.
  await row.click({ button: 'right' })
  await page.getByRole('button', { name: /Group Two 已启用/ }).click({ button: 'right' })
  await expect(action).toHaveCount(0)
  await expect(page.getByRole('button', { name: '让 Bot 退出 Group Two' })).toBeVisible()
  await page.getByRole('button', { name: /默认题库/ }).click({ button: 'right' })
  await expect(page.getByRole('button', { name: /^让 Bot 退出/ })).toHaveCount(0)
  expect(leaves).toEqual([])
  // 入群相关设置 no longer has the action.
  await row.click()
  await page.getByRole('button', { name: /入群相关设置 配置当前群/ }).click()
  await expect(page.getByRole('button', { name: /^群验证开关/ })).toBeVisible()
  await expect(page.getByRole('button', { name: /^退出群组/ })).toHaveCount(0)
})

test('only super administrators can swipe a group to leave', async ({ page }, testInfo) => {
  test.skip(testInfo.project.name === 'mobile', 'mouse')
  await leaveFixture(page, 'group_admin')
  await page.getByRole('button', { name: /Group One 已启用/ }).click({ button: 'right' })
  await expect(page.getByRole('button', { name: /^让 Bot 退出/ })).toHaveCount(0)
})
