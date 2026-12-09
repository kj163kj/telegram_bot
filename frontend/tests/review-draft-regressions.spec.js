import { test, expect } from '@playwright/test'

async function openQuestionBank(page) {
  await page.getByRole('button', { name: /入群相关设置 配置当前群/ }).click()
  await page.getByRole('button', { name: /^题库/ }).click()
}

function gate() {
  let release
  const promise = new Promise((resolve) => { release = resolve })
  return { promise, release }
}

async function adminFixture(page, handler) {
  await page.addInitScript(() => localStorage.setItem('admin_token', 'fixture'))
  await page.route('**/api/**', async (route) => {
    const url = new URL(route.request().url())
    if (await handler(route, url)) return
    const defaults = {
      '/api/admin/me': { user: { id: 1, username: 'owner', role: 'super_admin' } },
      '/api/admin/groups': { items: [{ chat_id: -1, title: 'Review Group', enabled: 1 }] },
      '/api/admin/setup-status': { setup_required: false, values: {} },
      '/api/quiz/appearance': { site_name: 'nmVerify' }
    }
    // Group settings load before the settings pages enable their rows.
    if (/^\/api\/admin\/groups\/-?\d+\/settings$/.test(url.pathname)) defaults[url.pathname] = { _version: 1, _overrides: {} }
    await route.fulfill({ json: defaults[url.pathname] || { items: [] } })
  })
  await page.goto('/admin')
  await page.getByRole('button', { name: /Review Group 已启用/ }).click()
}

for (const failureStatus of [409, 500]) {
  test(`CR011 notification drafts survive pending rerenders and HTTP ${failureStatus}`, async ({ page }) => {
    const saving = gate()
    let submitted
    await adminFixture(page, async (route, url) => {
      if (!url.pathname.endsWith('/groups/-1/settings')) return false
      if (route.request().method() === 'PUT') {
        submitted = route.request().postDataJSON()
        await saving.promise
        await route.fulfill({ status: failureStatus, json: { detail: 'notification save failed' } })
      } else {
        await route.fulfill({ json: {
          _version: 3, _overrides: {},
          verification_success_group_message: 'Saved message',
          verification_success_group_buttons: JSON.stringify([{ text: 'Saved button', url: 'https://example.com/old' }])
        } })
      }
      return true
    })
    await page.getByRole('button', { name: /入群相关设置 配置当前群/ }).click()
    await page.getByRole('button', { name: /^结果通知/ }).click()
    await page.getByRole('button', { name: /^群内消息/ }).first().click()
    const form = page.locator('form.verification-success-sheet')
    const message = form.locator('textarea')
    const buttonText = form.getByPlaceholder('按钮 1', { exact: true })
    const buttonUrl = form.getByPlaceholder('https:// 或 tg://', { exact: true })
    await message.fill('Unsaved notification')
    await buttonText.fill('Unsaved button')
    await buttonUrl.fill('https://example.com/new')
    await form.getByRole('button', { name: '保存设置', exact: true }).click()
    await expect.poll(() => submitted !== undefined).toBe(true)
    try {
      await expect(page.locator('.admin-stage')).toHaveAttribute('disabled', '')
      await expect(message).toHaveValue('Unsaved notification')
      await expect(buttonText).toHaveValue('Unsaved button')
      await expect(buttonUrl).toHaveValue('https://example.com/new')
    } finally {
      saving.release()
    }
    await expect(form.getByText('notification save failed')).toBeVisible()
    await expect(message).toHaveValue('Unsaved notification')
    await expect(buttonText).toHaveValue('Unsaved button')
    await expect(buttonUrl).toHaveValue('https://example.com/new')
    expect(submitted).toEqual({
      values: {
        verification_success_group_message: 'Unsaved notification',
        verification_success_group_buttons: JSON.stringify([{ text: 'Unsaved button', url: 'https://example.com/new' }])
      },
      expected_version: 3, inherit: []
    })
  })
}

test('CR011 notification session resets on a new target or reopen, but retains errors on unrelated rerenders', async ({ page }) => {
  // Keep Vite's HTML/preamble while mounting only the real editor under test.
  await page.route('**/src/main.jsx', (route) => route.fulfill({
    contentType: 'application/javascript',
    body: 'export {}'
  }))
  await page.goto('/admin/login')
  await page.evaluate(async () => {
    const Editor = (await import('/src/pages/Admin/VerificationSuccessEditor.jsx')).default
    const React = (await import('/node_modules/.vite/deps/react.js')).default
    const dom = await import('/node_modules/.vite/deps/react-dom_client.js')
    const createRoot = dom.createRoot || dom.default.createRoot
    function Harness() {
      const [target, setTarget] = React.useState('first')
      const [open, setOpen] = React.useState(true)
      const [revision, setRevision] = React.useState(0)
      return React.createElement('main', null,
        React.createElement('button', { onClick: () => setRevision(revision + 1) }, 'Unrelated rerender'),
        React.createElement('button', { onClick: () => setTarget('second') }, 'Switch target'),
        React.createElement('button', { onClick: () => setOpen(true) }, 'Reopen'),
        React.createElement(Editor, {
          open, editorKey: target, title: 'Notification',
          message: `Saved ${target}`,
          buttons: [{ text: target, url: `https://example.com/${target}` }],
          onClose: () => setOpen(false),
          onSave: async () => { throw new Error('Keep this error') }
        })
      )
    }
    createRoot(document.getElementById('root')).render(React.createElement(Harness))
  })
  const form = page.locator('form.verification-success-sheet')
  await form.locator('textarea').fill('Unsaved first')
  await form.getByRole('button', { name: '保存设置', exact: true }).click()
  await expect(form.getByText('Keep this error')).toBeVisible()
  await page.getByRole('button', { name: 'Unrelated rerender' }).click()
  await expect(form.locator('textarea')).toHaveValue('Unsaved first')
  await expect(form.getByText('Keep this error')).toBeVisible()
  await page.getByRole('button', { name: 'Switch target' }).click()
  await expect(form.locator('textarea')).toHaveValue('Saved second')
  await expect(form.getByPlaceholder('按钮 1', { exact: true })).toHaveValue('second')
  await expect(form.getByText('Keep this error')).toHaveCount(0)
  await form.locator('textarea').fill('Discarded second')
  await form.getByRole('button', { name: '取消', exact: true }).click()
  await page.getByRole('button', { name: 'Reopen' }).click()
  await expect(form.locator('textarea')).toHaveValue('Saved second')
})

function scheduledFixture() {
  let task = {
    id: 41, chat_id: -1, version: 7, active: 0, name: 'Night restriction',
    start_time: '23:00', end_time: '08:00', weekdays: [1, 2, 3, 4, 5, 6, 7],
    timezone_offset_minutes: 480,
    permissions: {
      can_send_messages: true, can_send_audios: true, can_send_documents: true, can_send_photos: true,
      can_send_videos: true, can_send_video_notes: true, can_send_voice_notes: true, can_send_polls: true,
      can_send_other_messages: true, can_add_web_page_previews: true, can_change_info: false,
      can_invite_users: true, can_pin_messages: false, can_manage_topics: false
    },
    trigger_message: '', release_message: '', note: ''
  }
  const writes = []
  async function handler(route, url) {
    if (url.pathname === '/api/admin/groups/-1/scheduled-restrictions') {
      await route.fulfill({ json: { items: task ? [task] : [] } })
      return true
    }
    if (!url.pathname.startsWith('/api/admin/scheduled-restrictions/41')) return false
    const method = route.request().method()
    const version = Number(route.request().headers()['x-expected-version'])
    const body = method === 'DELETE' ? null : route.request().postDataJSON()
    writes.push({ method, version, body })
    if (version !== task.version) {
      await route.fulfill({ status: 409, json: { detail: 'stale scheduled restriction' } })
    } else if (method === 'PATCH') {
      task = { ...task, active: Number(body.active), version: task.version + 1 }
      await route.fulfill({ json: { success: true, item: task } })
    } else if (method === 'PUT') {
      task = { ...task, ...body.values, version: task.version + 1 }
      await route.fulfill({ json: { success: true } })
    } else if (method === 'DELETE') {
      task = null
      await route.fulfill({ json: { success: true } })
    } else {
      throw new Error(`Unexpected scheduled request: ${method}`)
    }
    return true
  }
  return { handler, writes }
}

test('CR012 scheduled toggles update the version and snapshot used by edits and deletes', async ({ page }) => {
  const fixture = scheduledFixture()
  await adminFixture(page, fixture.handler)
  await page.getByRole('button', { name: /定时限制 按时间段/ }).click()
  let card = page.locator('.restriction-card').filter({ hasText: 'Night restriction' })
  await card.locator('button.compact-toggle').click()
  await expect(card.locator('.badge')).toHaveText('启用')
  await card.locator('button.compact-toggle').click()
  await expect(card.locator('.badge')).toHaveText('停用')
  await card.getByRole('button', { name: '编辑', exact: true }).click()
  const form = page.locator('form.restriction-sheet')
  await form.getByPlaceholder('例如：夜间静默').fill('Renamed restriction')
  await form.getByRole('button', { name: '保存任务' }).click()
  await expect(form).toHaveCount(0)
  card = page.locator('.restriction-card').filter({ hasText: 'Renamed restriction' })
  await card.locator('button.compact-toggle').click()
  await expect(card.locator('.badge')).toHaveText('启用')
  await card.getByRole('button', { name: '编辑', exact: true }).click()
  page.once('dialog', (dialog) => dialog.accept())
  await form.getByRole('button', { name: '删除', exact: true }).click()
  await expect(page.locator('.restriction-card')).toHaveCount(0)
  expect(fixture.writes.map(({ method, version }) => [method, version])).toEqual([
    ['PATCH', 7], ['PATCH', 8], ['PUT', 9], ['PATCH', 10], ['DELETE', 11]
  ])
  expect(fixture.writes[2].body).toMatchObject({ values: { name: 'Renamed restriction' }, expected_version: 9 })
  expect(fixture.writes[2].body.values).not.toHaveProperty('active')
})

test('CR012 a draft from before a toggle still conflicts instead of borrowing the new version', async ({ page }) => {
  const fixture = scheduledFixture()
  await adminFixture(page, fixture.handler)
  const result = await page.evaluate(async () => {
    const { adminApi } = await import('/src/api.js')
    const { items } = await adminApi.scheduledRestrictions(-1)
    const original = items[0]
    const toggled = await adminApi.toggleScheduledRestriction(original.id, true)
    try {
      await adminApi.updateScheduledRestriction(original.id, { name: 'Stale rename', expected_version: original.version })
      return { unexpectedlySaved: true }
    } catch (error) {
      await adminApi.updateScheduledRestriction(original.id, { ...toggled.item, name: 'Current rename', expected_version: toggled.item.version })
      return { message: error.message, originalVersion: original.version, newVersion: toggled.item.version }
    }
  })
  expect(result).toEqual({ message: '配置已更新，请刷新后重试', originalVersion: 7, newVersion: 8 })
  expect(fixture.writes.map(({ method }) => method)).toEqual(['PATCH', 'PUT'])
  expect(fixture.writes[1].body).toEqual({ values: { name: 'Current rename' }, expected_version: 8 })
})

test('CR021 Escape, close button and backdrop share one discard confirmation', async ({ page }) => {
  await adminFixture(page, async (route, url) => {
    if (url.pathname !== '/api/admin/questions') return false
    await route.fulfill({ json: { total: 1, pages: 1, items: [{ id: 1, version: 1, content: 'Saved question', options: ['a', 'b'], answer_index: 0, active: 1 }] } })
    return true
  })
  await openQuestionBank(page)
  await page.getByRole('button', { name: '编辑', exact: true }).click()
  const form = page.locator('form.question-sheet')
  await form.locator('input').first().fill('Unsaved question')
  let confirmations = 0, discard = false
  page.on('dialog', async (dialog) => {
    confirmations++
    if (discard) await dialog.accept()
    else await dialog.dismiss()
  })
  await page.keyboard.press('Escape')
  await expect(form.locator('input').first()).toHaveValue('Unsaved question')
  expect(confirmations).toBe(1)
  await form.getByRole('button', { name: '关闭', exact: true }).click()
  await expect(form).toBeVisible()
  expect(confirmations).toBe(2)
  await page.locator('.sheet-backdrop').click({ position: { x: 1, y: 1 } })
  await expect(form).toBeVisible()
  expect(confirmations).toBe(3)
  discard = true
  await page.keyboard.press('Escape')
  await expect(form).toHaveCount(0)
  expect(confirmations).toBe(4)
  await page.getByRole('button', { name: '编辑', exact: true }).click()
  await expect(form.locator('input').first()).toHaveValue('Saved question')
})

for (const kind of ['question', 'setting']) {
  test(`CR021 ${kind} cannot close during save, retains a failed draft, and closes after success`, async ({ page }) => {
    const saving = gate()
    let writes = 0
    await adminFixture(page, async (route, url) => {
      if (kind === 'question' && url.pathname === '/api/admin/questions') {
        await route.fulfill({ json: { total: 1, pages: 1, items: [{ id: 1, version: 1, content: 'Saved question', options: ['a', 'b'], answer_index: 0, active: 1 }] } })
        return true
      }
      const path = kind === 'question' ? '/api/admin/questions/1' : '/api/admin/groups/-1/settings'
      if (url.pathname !== path) return false
      if (route.request().method() !== 'PUT') {
        await route.fulfill({ json: { _version: 1, _overrides: {}, quiz_count: '3' } })
      } else if (++writes === 1) {
        await saving.promise
        await route.fulfill({ status: 409, json: { detail: 'fixture save conflict' } })
      } else {
        await route.fulfill({ json: { success: true, version: 2 } })
      }
      return true
    })
    if (kind === 'question') await openQuestionBank(page)
    else await page.getByRole('button', { name: /入群相关设置 配置当前群/ }).click()
    if (kind !== 'question') await page.getByRole('button', { name: /^答题/ }).click()
    await page.getByRole('button', { name: kind === 'question' ? '编辑' : /^每次抽题数量/, exact: kind === 'question' }).click()
    const form = page.locator(kind === 'question' ? 'form.question-sheet' : 'form.nm-setting-sheet')
    const field = form.locator('input').first()
    const value = kind === 'question' ? 'Retained draft' : '5'
    await field.fill(value)
    let confirmations = 0
    page.on('dialog', async (dialog) => { confirmations++; await dialog.dismiss() })
    const save = form.getByRole('button', { name: kind === 'question' ? '保存题目' : '完成', exact: true })
    await save.click()
    await expect.poll(() => writes).toBe(1)
    try {
      await page.keyboard.press('Escape')
      await expect(form).toBeVisible()
      await expect(field).toHaveValue(value)
      expect(confirmations).toBe(0)
    } finally {
      saving.release()
    }
    await expect(save).toBeEnabled()
    await page.keyboard.press('Escape')
    await expect(form).toBeVisible()
    await expect(field).toHaveValue(value)
    expect(confirmations).toBe(1)
    await save.click()
    await expect(form).toHaveCount(0)
    expect(writes).toBe(2)
    expect(confirmations).toBe(1)
  })
}

test('CR021 a portaled setting with two legacy Escape listeners asks only once', async ({ page }) => {
  await adminFixture(page, async (route, url) => {
    if (!url.pathname.endsWith('/spam-filter')) return false
    await route.fulfill({ json: { settings: { version: 1, context_length: 5 }, rules: [] } })
    return true
  })
  await page.getByRole('button', { name: /AI识别 识别广告/ }).click()
  await page.getByRole('button', { name: /^识别范围/ }).click()
  await page.getByRole('button', { name: /^上下文长度/ }).click()
  const form = page.getByRole('dialog', { name: '上下文长度', exact: true })
  await form.locator('input').fill('8')
  let confirmations = 0, discard = false
  page.on('dialog', async (dialog) => {
    confirmations++
    if (discard) await dialog.accept()
    else await dialog.dismiss()
  })
  await page.keyboard.press('Escape')
  await expect(form.locator('input')).toHaveValue('8')
  expect(confirmations).toBe(1)
  discard = true
  await page.keyboard.press('Escape')
  await expect(form).toHaveCount(0)
  expect(confirmations).toBe(2)
})

test('CR021 Escape preserves a review draft until discard and releases its claim once', async ({ page }) => {
  let claims = 0, releases = 0
  await adminFixture(page, async (route, url) => {
    if (url.pathname.endsWith('/reviews')) {
      await route.fulfill({ json: { items: [{ id: 21, chat_id: -1, user_id: 2, message_id: 3, source: 'report', status: 'pending', evidence: 'Reported message' }] } })
    } else if (url.pathname.endsWith('/claim')) {
      claims++
      await route.fulfill({ json: { success: true } })
    } else if (url.pathname.endsWith('/release')) {
      releases++
      await route.fulfill({ json: { success: true } })
    } else return false
    return true
  })
  await page.getByRole('button', { name: /数据 查看审核状态/ }).click()
  await page.getByRole('navigation', { name: '数据分类' }).getByRole('button', { name: /复核、举报与申诉|复核申诉/ }).click()
  await page.getByRole('button', { name: '认领处理', exact: true }).click()
  const form = page.locator('.review-queue form')
  await form.getByLabel('处理结论').fill('Unsubmitted decision')
  let confirmations = 0, discard = false
  page.on('dialog', async (dialog) => {
    confirmations++
    if (discard) await dialog.accept()
    else await dialog.dismiss()
  })
  await page.keyboard.press('Escape')
  await expect(form.getByLabel('处理结论')).toHaveValue('Unsubmitted decision')
  expect(confirmations).toBe(1)
  expect(releases).toBe(0)
  discard = true
  await page.keyboard.press('Escape')
  await expect(form).toHaveCount(0)
  await expect(page.getByRole('button', { name: '认领处理', exact: true })).toBeVisible()
  expect(confirmations).toBe(2)
  expect(claims).toBe(1)
  expect(releases).toBe(1)
})
