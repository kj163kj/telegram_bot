import { test, expect } from '@playwright/test'

async function mount(page, module, props = {}) {
  await page.goto('/admin/login')
  await page.evaluate(async ({ module, props }) => {
    const React = (await import('/node_modules/.vite/deps/react.js')).default
    const dom = await import('/node_modules/.vite/deps/react-dom_client.js')
    const createRoot = dom.createRoot || dom.default.createRoot
    const Component = (await import(module)).default
    const container = document.createElement('main')
    document.body.replaceChildren(container)
    createRoot(container).render(React.createElement(Component, props))
  }, { module, props })
}

test('failed task pagination exposes verification and unknown actions', async ({ page }) => {
  let pageRequested = 0
  await page.route('**/api/**', async (route) => {
    const url = new URL(route.request().url())
    if (url.pathname.endsWith('/failed-tasks')) {
      pageRequested = Number(url.searchParams.get('page'))
      const items = pageRequested === 1
        ? Array.from({ length: 10 }, (_, i) => ({ kind: 'content', id: i, status: 'failed', last_error: `失败 ${i}` }))
        : [{ kind: 'verification', id: 'token', status: 'failed', last_error: '验证后处理失败' }, { kind: 'action', id: 'notice:1', step_key: '1', method: 'sendMessage', status: 'unknown' }]
      await route.fulfill({ json: { items, total: 12, pages: 2 } })
    } else await route.fulfill({ json: {} })
  })
  await mount(page, '/src/pages/Admin/FailedTasks.jsx', { chatId: -1 })
  await expect(page.getByText('1 / 2 页 · 共 12 条')).toBeVisible()
  await page.getByRole('button', { name: '下一页' }).click()
  await expect(page.getByText('验证完成处理')).toBeVisible()
  await expect(page.getByRole('button', { name: '人工确认已完成' })).toBeVisible()
  expect(pageRequested).toBe(2)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
})

test('failed review can reset its decision and older reviews are paged', async ({ page }) => {
  let reset = false
  await page.route('**/api/**', async (route) => {
    const url = new URL(route.request().url())
    if (url.pathname.endsWith('/reset-decision')) {
      expect(route.request().postDataJSON()).toEqual({ close: false }); reset = true
      await route.fulfill({ json: { success: true } })
    } else if (url.pathname.endsWith('/reviews')) {
      const processing = url.searchParams.get('status') === 'in_progress'
      await route.fulfill({ json: { total: 101, pages: 6, items: [{ id: 1, chat_id: -1, user_id: 1, message_id: 1, source: 'ai', status: processing ? 'in_progress' : 'pending', evidence: '审核证据', assigned_kind: 'backend', assigned_to: 1, decision_status: reset ? null : 'failed', decision_json: reset ? null : '{}', decision_error: reset ? '' : '证据版本已变化' }] } })
    } else await route.fulfill({ json: {} })
  })
  await mount(page, '/src/pages/Admin/ReviewQueue.jsx', { chatId: -1, currentUser: { id: 1, role: 'super_admin' } })
  await expect(page.getByText('1 / 6 页 · 共 101 条')).toBeVisible()
  await page.getByRole('button', { name: '处理中', exact: true }).click()
  page.once('dialog', (dialog) => dialog.accept())
  await page.getByRole('button', { name: '重新决策' }).click()
  await expect(page.getByRole('button', { name: '继续处理' })).toBeVisible()
  expect(reset).toBe(true)
})

test('channel verification polling honors Retry-After', async ({ page }) => {
  let polls = 0
  await page.clock.install()
  await page.route('**/api/**', async (route) => {
    const path = new URL(route.request().url()).pathname
    if (path.endsWith('/config')) await route.fulfill({ json: { requires_channel_join: true } })
    else if (path.endsWith('/validate-token')) await route.fulfill({ json: { human_verification_completed: true, status: 'pending' } })
    else if (path.endsWith('/channel-membership')) { polls++; await route.fulfill({ status: 429, headers: { 'Retry-After': '60' }, json: { detail: '请求过于频繁' } }) }
    else await route.fulfill({ json: {} })
  })
  await page.goto('/?token=retry-after')
  await expect(page.getByText('请求过于频繁')).toBeVisible()
  await page.clock.runFor(16000)
  expect(polls).toBe(1)
})
