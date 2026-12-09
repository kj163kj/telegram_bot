import { test, expect } from '@playwright/test'

async function openQuestionBank(page) {
  await page.getByRole('button', { name: /入群相关设置 配置当前群/ }).click()
  await page.getByRole('button', { name: /^题库/ }).click()
}

async function adminFixture(page, handler, { openGroup = true } = {}) {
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
    // Group settings load before the settings pages enable their rows.
    if (/^\/api\/admin\/groups\/-?\d+\/settings$/.test(url.pathname)) values[url.pathname] = { _version: 1, _overrides: {} }
    await route.fulfill({ json: values[url.pathname] || { items: [] } })
  })
  await page.goto('/admin')
  await expect(page.getByRole('button', { name: /Group One 已启用/ })).toBeVisible()
  if (openGroup) await page.getByRole('button', { name: /Group One 已启用/ }).click()
}

test('group list can stop and resume a group with one click', async ({ page }, testInfo) => {
  let enabled = true
  const writes = []
  let release
  const saving = new Promise((resolve) => { release = resolve })

  await adminFixture(page, async (route, url) => {
    if (url.pathname === '/api/admin/groups') {
      await route.fulfill({ json: { items: [
        { chat_id: 0, title: '默认题库', enabled: 1 },
        { chat_id: -1, title: 'Group One', enabled: Number(enabled) },
        { chat_id: -2, title: 'Group Two', enabled: 1 },
        { chat_id: -3, title: 'Pending Group', enabled: 0, status_locked: 1 }
      ] } })
    } else if (url.pathname === '/api/admin/groups/-1/status' && route.request().method() === 'PATCH') {
      const payload = route.request().postDataJSON()
      writes.push(payload)
      if (writes.length === 1) await saving
      enabled = payload.enabled
      await route.fulfill({ json: { success: true, enabled } })
    } else if (url.pathname === '/api/admin/groups/-1/settings') {
      await route.fulfill({ json: { _version: 1, _overrides: {} } })
    } else return false
    return true
  }, { openGroup: false })

  const groupSwitch = page.getByRole('switch', { name: '群组状态：Group One' })
  await expect(page.getByRole('button', { name: /默认题库/ })).toBeVisible()
  await expect(page.getByRole('switch', { name: '群组状态：默认题库' })).toHaveCount(0)
  await expect(page.getByRole('switch', { name: '群组状态：Pending Group' })).toBeDisabled()
  await expect(groupSwitch).toHaveAttribute('aria-checked', 'true')
  try {
    await groupSwitch.click()
    await expect(groupSwitch).toBeDisabled()
    await expect(groupSwitch).toHaveAttribute('aria-checked', 'true')
    await expect.poll(() => writes).toEqual([{ enabled: false }])
  } finally {
    release()
  }
  await expect(groupSwitch).toHaveAttribute('aria-checked', 'false')
  await expect(page.getByRole('switch', { name: '群组状态：Group Two' })).toHaveAttribute('aria-checked', 'true')
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)

  await page.getByRole('button', { name: /Group One 已停用/ }).click()
  await page.getByRole('button', { name: /入群相关设置 配置当前群/ }).click()
  const settingsSwitch = page.locator('.setting-row').filter({ hasText: '群验证开关' })
  await expect(settingsSwitch).toHaveAttribute('aria-pressed', 'false')
  await expect(settingsSwitch).toBeEnabled()
  if (testInfo.project.name === 'mobile') await page.getByRole('button', { name: '返回功能列表' }).click()
  await page.getByRole('button', { name: '返回群列表' }).click()
  await page.reload()
  await expect(groupSwitch).toHaveAttribute('aria-checked', 'false')
  await groupSwitch.click()
  await expect(groupSwitch).toHaveAttribute('aria-checked', 'true')
  await expect(page.getByRole('button', { name: /Group One 已启用/ })).toBeVisible()
  expect(writes).toEqual([{ enabled: false }, { enabled: true }])
})

test('group list retains the saved status when a change fails', async ({ page }) => {
  let writes = 0
  await adminFixture(page, async (route, url) => {
    if (url.pathname !== '/api/admin/groups/-1/status') return false
    const retry = ++writes > 1
    await route.fulfill(retry
      ? { json: { success: true, enabled: false } }
      : { status: 500, json: { detail: '群组状态保存失败' } })
    return true
  }, { openGroup: false })

  const groupSwitch = page.getByRole('switch', { name: '群组状态：Group One' })
  await groupSwitch.click()
  await expect(page.getByText('群组状态保存失败', { exact: true }).first()).toBeVisible()
  await expect(groupSwitch).toHaveAttribute('aria-checked', 'true')
  await expect(groupSwitch).toBeEnabled()
  await groupSwitch.click()
  await expect(groupSwitch).toHaveAttribute('aria-checked', 'false')
  expect(writes).toBe(2)
})

test('message control tolerates missing deletion types without inventing a configuration patch', async ({ page }) => {
  const writes = [], errors = []
  page.on('pageerror', error => errors.push(error.message))
  let current = { version: 1, channel_whitelist: [], rate_weights: {}, command_delete_mode: 'off', auto_delete_enabled: 0 }
  await adminFixture(page, async (route, url) => {
    if (!url.pathname.endsWith('/message-control')) return false
    if (route.request().method() === 'PUT') {
      const payload = route.request().postDataJSON()
      writes.push(payload)
      current = { ...current, ...payload.values, version: current.version + 1 }
    }
    await route.fulfill({ json: current })
    return true
  })
  await page.getByRole('button', { name: /消息管控 自动删除/ }).click()
  await expect(page.getByRole('button', { name: /^按消息类型自动删除/ })).toContainText('0 个消息类型已选中')
  await page.getByRole('button', { name: /^按消息类型自动删除/ }).click()
  await page.getByRole('button', { name: /^自动删除 已关闭/ }).click()
  await expect.poll(() => writes.length).toBe(1)
  expect(writes[0]).toEqual({ values: { auto_delete_enabled: 1 }, expected_version: 1 })
  await page.getByRole('button', { name: /^含链接消息/ }).click()
  await expect.poll(() => writes.length).toBe(2)
  expect(writes[1]).toEqual({ values: { auto_delete_types: { links: true } }, expected_version: 2 })
  await expect(page.getByRole('button', { name: /^含链接消息/ })).toHaveAttribute('aria-pressed', 'true')
  expect(errors).toEqual([])
})

test('dashboard statistics description and both tab groups fit and remain centered', async ({ page }) => {
  const reviewStatuses = []
  let failedTaskLoads = 0
  await adminFixture(page, async (route, url) => {
    if (url.pathname.endsWith('/stats')) {
      await route.fulfill({ json: { date_from: '2026-10-04T00:00:00Z', date_to: '2026-10-11T00:00:00Z', totals: {}, moderation: {}, ai_review: {} } }); return true
    }
    if (url.pathname.endsWith('/reviews')) reviewStatuses.push(url.searchParams.get('status'))
    if (url.pathname.endsWith('/failed-tasks')) failedTaskLoads++
    return false
  })
  await page.getByRole('button', { name: /数据 查看审核状态/ }).click()
  const description = page.locator('.nm-section-description')
  await expect(description).toContainText('统计范围：')
  await expect(description).toHaveCSS('font-size', '13px')
  await expect(description).toHaveCSS('border-inline-start-width', '3px')
  const states = page.getByRole('navigation', { name: '工单状态' })
  const categories = page.getByRole('navigation', { name: '数据分类' })
  await expect(states).toHaveCount(0)
  await expect(categories.getByRole('button')).toHaveCount(6)
  await expect(categories.locator('small')).toHaveCount(0)
  async function assertTabsFit(nav) {
    const measurements = await nav.locator('button').evaluateAll(buttons => buttons.map(button => {
      const rect = button.getBoundingClientRect(), style = getComputedStyle(button)
      return { top: rect.top, width: rect.width, fits: button.scrollWidth <= button.clientWidth, center: style.justifyContent, align: style.textAlign, whiteSpace: style.whiteSpace }
    }))
    expect(new Set(measurements.map(item => Math.round(item.top))).size).toBe(1)
    for (const item of measurements) expect(item).toMatchObject({ fits: true, center: 'center', align: 'center', whiteSpace: 'nowrap' })
  }
  async function assertModerationStatsAligned() {
    const cards = await page.locator('.moderation-stat').evaluateAll(buttons => buttons.map(button => {
      const rect = button.getBoundingClientRect()
      const icon = button.querySelector('.moderation-stat-icon').getBoundingClientRect()
      const small = button.querySelector('small').getBoundingClientRect()
      const em = button.querySelector('em').getBoundingClientRect()
      const strong = button.querySelector('strong').getBoundingClientRect()
      const iconCy = (icon.top + icon.bottom) / 2
      const textCy = (small.top + em.bottom) / 2
      const valueCy = (strong.top + strong.bottom) / 2
      return {
        height: rect.height,
        iconTextDelta: Math.abs(iconCy - textCy),
        iconValueDelta: Math.abs(iconCy - valueCy),
        noOverlap: strong.left >= Math.max(small.right, em.right)
      }
    }))
    expect(cards).toHaveLength(4)
    for (const card of cards) {
      expect(card.height).toBeLessThanOrEqual(76)
      expect(card.iconTextDelta).toBeLessThanOrEqual(2)
      expect(card.iconValueDelta).toBeLessThanOrEqual(2)
      expect(card.noOverlap).toBe(true)
    }
  }
  await assertTabsFit(categories)
  await categories.getByRole('button', { name: /群管数据/ }).click()
  await expect(page.getByRole('heading', { name: '最近已封禁记录' })).toBeVisible()
  await assertModerationStatsAligned()
  await categories.getByRole('button', { name: /AI 审查/ }).click()
  await expect(page.getByRole('heading', { name: '最近违规记录' })).toBeVisible()
  await assertModerationStatsAligned()
  expect(reviewStatuses).toEqual([])
  expect(failedTaskLoads).toBe(0)
  await categories.getByRole('button', { name: '复核申诉', exact: true }).click()
  await expect(states.getByRole('button')).toHaveCount(4)
  await assertTabsFit(states)
  await states.getByRole('button', { name: '已驳回', exact: true }).click()
  await expect.poll(() => reviewStatuses.includes('rejected')).toBe(true)
  await categories.getByRole('button', { name: '失败任务', exact: true }).click()
  await expect(page.locator('.review-queue > .muted', { hasText: '暂无失败任务' })).toBeVisible()
  const afterOpenLoads = failedTaskLoads
  expect(afterOpenLoads).toBeGreaterThan(0)
  await page.getByRole('button', { name: '刷新失败任务' }).click()
  await expect.poll(() => failedTaskLoads).toBeGreaterThan(afterOpenLoads)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({ path: test.info().outputPath('dashboard-layout.png'), fullPage: true })
})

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
  await openQuestionBank(page)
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
  expect(submitted.values.answer_index).toBe(1)
  expect(submitted.values.options).toEqual(['beta', 'gamma'])
  await expect(form.locator('input').first()).toHaveValue('Question 101 changed')
  page.once('dialog', (dialog) => dialog.dismiss())
  await form.getByRole('button', { name: '关闭', exact: true }).click()
  await expect(form).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({ path: test.info().outputPath('question-conflict.png'), fullPage: true })
})

test('join settings contain single-row policies with atomic dialog saves', async ({ page }) => {
  let release, submitted
  const gate = new Promise((resolve) => { release = resolve })
  await adminFixture(page, async (route, url) => {
    if (url.pathname.endsWith('/settings')) {
      if (route.request().method() === 'PUT') { submitted = route.request().postDataJSON(); await route.fulfill({ json: { version: 2 } }) }
      else { await gate; await route.fulfill({ json: { _version: 1, _overrides: {}, raid_alert_enabled: '0', raid_threshold: '20', raid_window_seconds: '60', observation_enabled: '0', observation_action: 'observe', observation_minutes: '10', observation_link_enabled: '1', observation_rate_per_minute: '5', observation_mute_minutes: '10', duplicate_ad_enabled: '0', duplicate_ad_threshold: '3', duplicate_ad_action: 'observe' } }) }
      return true
    }
    return false
  })
  await expect(page.getByRole('button', { name: /群安全/ })).toHaveCount(0)
  await page.getByRole('button', { name: /入群相关设置 配置当前群/ }).click()
  await expect(page.locator('.admin-stage')).toHaveAttribute('disabled', '')
  release()
  await page.getByRole('button', { name: /^防护/ }).click()
  await expect(page.getByRole('navigation', { name: '当前位置' })).toContainText('入群相关设置防护')
  await expect(page.getByRole('button', { name: /^新成员观察 已关闭/ })).toHaveCount(1)
  await page.getByRole('button', { name: /^新成员观察 已关闭/ }).click()
  const dialog = page.getByRole('dialog', { name: '新成员观察', exact: true })
  await dialog.getByLabel('启用', { exact: true }).check()
  await expect(dialog.locator('.policy-toggle').filter({ has: page.getByRole('checkbox', { name: '启用', exact: true }) }).locator('.nm-switch')).toHaveClass(/active/)
  await dialog.getByLabel('新成员观察期（分钟）', { exact: true }).fill('15')
  await dialog.getByRole('radio', { name: '临时禁言', exact: true }).click()
  await dialog.getByLabel('禁言时长（分钟）', { exact: true }).fill('8')
  expect(submitted).toBeUndefined()
  await page.screenshot({ path: test.info().outputPath('join-observation-dialog.png'), fullPage: true })
  await dialog.getByRole('button', { name: '保存', exact: true }).click()
  await expect(page.getByRole('button', { name: /^新成员观察 已开启/ })).toBeVisible()
  expect(submitted).toEqual({ values: { observation_enabled: '1', observation_minutes: '15', observation_action: 'temp_mute', observation_mute_minutes: '8' }, expected_version: 1, inherit: [] })
  await expect(page.getByRole('button', { name: /新成员命中策略|临时答题保护|重复链接内容检测/ })).toHaveCount(0)
  await page.getByRole('button', { name: /^入群申请量告警 已关闭/ }).click()
  const raid = page.getByRole('dialog', { name: '入群申请量告警', exact: true })
  await raid.getByLabel('启用', { exact: true }).check()
  await raid.getByLabel('申请统计窗口（秒）').fill('120')
  await raid.getByLabel('申请告警门槛').fill('30')
  await raid.getByRole('button', { name: '保存', exact: true }).click()
  expect(submitted).toEqual({ values: { raid_alert_enabled: '1', raid_window_seconds: '120', raid_threshold: '30' }, expected_version: 2, inherit: [] })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
})

test('message control duplicate policy preserves drafts on conflict and reloads after cancellation', async ({ page }) => {
  let submitted, writes = 0
  await adminFixture(page, async (route, url) => {
    if (url.pathname.endsWith('/message-control')) {
      await route.fulfill({ json: { version: 1, auto_delete_types: {}, channel_whitelist: [], rate_weights: {}, command_delete_mode: 'off' } }); return true
    }
    if (url.pathname.endsWith('/settings')) {
      if (route.request().method() === 'PUT') {
        writes++; submitted = route.request().postDataJSON()
        await route.fulfill({ status: 409, json: { detail: '配置已更新，请刷新后重试' } })
      } else await route.fulfill({ json: { _version: 4, duplicate_ad_enabled: '0', duplicate_ad_threshold: '3', duplicate_ad_action: 'observe', duplicate_ad_mute_minutes: '7', observation_mute_minutes: '10' } })
      return true
    }
    return false
  })
  await page.getByRole('button', { name: /消息管控 自动删除/ }).click()
  await expect(page.getByRole('button', { name: /^重复链接内容检测 已关闭/ })).toHaveCount(1)
  await expect(page.getByRole('button', { name: /入群申请量告警|新成员观察/ })).toHaveCount(0)
  await page.getByRole('button', { name: /^重复链接内容检测 已关闭/ }).click()
  const dialog = page.getByRole('dialog', { name: '重复链接内容检测', exact: true })
  await dialog.getByLabel('启用', { exact: true }).check()
  await dialog.getByLabel('十分钟内重复内容门槛').fill('6')
  await dialog.getByRole('radio', { name: '临时禁言', exact: true }).click()
  await expect(dialog.getByLabel('禁言时长（分钟）')).toHaveValue('7')
  await dialog.getByLabel('禁言时长（分钟）').fill('12')
  await page.screenshot({ path: test.info().outputPath('duplicate-policy-dialog.png'), fullPage: true })
  await dialog.getByRole('button', { name: '保存', exact: true }).click()
  await expect(dialog.getByText('配置已更新，请刷新后重试')).toBeVisible()
  await expect(dialog.getByLabel('十分钟内重复内容门槛')).toHaveValue('6')
  expect(submitted).toEqual({ values: { duplicate_ad_enabled: '1', duplicate_ad_threshold: '6', duplicate_ad_action: 'temp_mute', duplicate_ad_mute_minutes: '12' }, expected_version: 4, inherit: [] })
  expect(writes).toBe(1)
  page.once('dialog', (event) => event.accept())
  await dialog.getByRole('button', { name: '取消', exact: true }).click()
  await page.getByRole('button', { name: /^重复链接内容检测 已关闭/ }).click()
  await dialog.getByLabel('启用', { exact: true }).check()
  await expect(dialog.getByLabel('十分钟内重复内容门槛')).toHaveValue('3')
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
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
  await page.getByRole('navigation', { name: '数据分类' }).getByRole('button', { name: /复核、举报与申诉|复核申诉/ }).click()
  await page.getByRole('button', { name: '认领处理', exact: true }).click()
  await expect(page.locator('form').getByText('工单 #21')).toBeVisible()
  await page.locator('form').getByRole('button', { name: '取消', exact: true }).click()
  await expect(page.getByRole('button', { name: '认领处理', exact: true })).toBeVisible()
  expect(claims).toBe(1); expect(releases).toBe(1)
})

test('rapid group switching cannot apply the old group response', async ({ page }) => {
  let release, started
  const gate = new Promise((resolve) => { release = resolve })
  const requested = new Promise((resolve) => { started = resolve })
  await adminFixture(page, async (route, url) => {
    if (url.pathname.endsWith('/questions')) {
      const old = url.searchParams.get('chat_id') === '-1'
      if (old) { started(); await gate }
      try { await route.fulfill({ json: { total: 1, pages: 1, items: [{ id: old ? 1 : 2, version: 1, chat_id: old ? -1 : -2, content: old ? 'OLD GROUP QUESTION' : 'NEW GROUP QUESTION', options: ['a', 'b'], answer_index: 0, active: 1 }] } }) } catch { /* The old view cancels this request. */ }
      return true
    }
    return false
  })
  await openQuestionBank(page)
  await requested
  if (test.info().project.name === 'mobile') await page.getByRole('button', { name: '返回功能列表' }).click()
  await page.getByRole('button', { name: '返回群列表' }).click()
  await page.getByRole('button', { name: /Group Two 已启用/ }).click()
  await openQuestionBank(page)
  await expect(page.getByText('NEW GROUP QUESTION', { exact: true })).toBeVisible()
  release()
  await expect(page.getByText('OLD GROUP QUESTION', { exact: true })).toHaveCount(0)
})

test('bulk configuration conflict keeps the concrete preview', async ({ page }) => {
  let submitted
  await adminFixture(page, async (route, url) => {
    if (url.pathname === '/api/admin/groups/0/settings') { await route.fulfill({ json: { _version: 4, quiz_count: '5' } }); return true }
    if (url.pathname.endsWith('/settings/preview')) { await route.fulfill({ json: { defaults_version: 4, items: [{ chat_id: -1, version: 2, changes: [{ key: 'quiz_count', before: '3', after: '5' }] }] } }); return true }
    if (url.pathname.endsWith('/settings/apply')) { submitted = route.request().postDataJSON(); await route.fulfill({ status: 409, json: { detail: 'bulk version conflict' } }); return true }
    return false
  })
  if (test.info().project.name === 'mobile') await page.getByRole('button', { name: '返回群列表' }).click()
  await page.locator('.root-section-list button').filter({ has: page.getByText('总设置', { exact: true }) }).click()
  await page.getByRole('button', { name: /批量配置 逐群预览/ }).click()
  await page.getByLabel('Group One', { exact: true }).check()
  await page.getByLabel('题目数量', { exact: true }).check()
  await page.getByRole('button', { name: '预览差异' }).click()
  await expect(page.getByText('题目数量: 3 题 → 5 题')).toBeVisible()
  page.once('dialog', (dialog) => dialog.accept())
  await page.getByRole('button', { name: '应用差异' }).click()
  await expect(page.getByText('bulk version conflict').first()).toBeVisible()
  await expect(page.getByText('题目数量: 3 题 → 5 题')).toBeVisible()
  expect(submitted).toEqual({ chat_ids: [-1], keys: ['quiz_count'], defaults_version: 4, versions: { '-1': 2 } })
  await page.screenshot({ path: test.info().outputPath('bulk-conflict.png'), fullPage: true })
})

test('Telegram proxy settings save and clear the secret with versioned patches', async ({ page }) => {
  const writes = []
  let version = 5
  let configured = false
  await adminFixture(page, async (route, url) => {
    if (url.pathname !== '/api/admin/settings') return false
    if (route.request().method() === 'PUT') {
      const patch = route.request().postDataJSON()
      writes.push(patch)
      configured = Boolean(patch.values.telegram_proxy_url)
      version += 1
      await route.fulfill({ json: { success: true, version } })
    } else {
      await route.fulfill({ json: { _version: version, has_secret: { telegram_proxy_url: configured } } })
    }
    return true
  }, { openGroup: false })

  await page.locator('.root-section-list button').filter({ has: page.getByText('总设置', { exact: true }) }).click()
  await page.getByRole('button', { name: 'Telegram 代理 HTTP / SOCKS5' }).click()
  const row = page.getByRole('button', { name: /^代理地址 HTTP 或 SOCKS5/ })
  const editor = page.getByRole('dialog', { name: '代理地址' })
  const address = editor.getByLabel('代理地址')
  const httpProxy = 'http://preview:secret@proxy.example:3128'
  const socksProxy = 'socks5://proxy.example:1080'

  await expect(row).toContainText('未配置 · 直连')
  await row.click()
  await editor.getByRole('button', { name: '完成' }).click()
  await expect(editor.getByText('请输入代理地址')).toBeVisible()
  expect(writes).toHaveLength(0)
  await expect(address).toHaveAttribute('type', 'password')
  await address.fill(httpProxy)
  await editor.getByRole('button', { name: '完成' }).click()
  await expect(row).toContainText('已配置')
  await expect(page.getByText(httpProxy, { exact: true })).toHaveCount(0)

  await row.click()
  await expect(address).toHaveValue('')
  await address.fill(socksProxy)
  await editor.getByRole('button', { name: '完成' }).click()
  await expect(editor).toBeHidden()

  await page.getByRole('button', { name: /清除代理 恢复 Telegram 直连/ }).click()
  const confirm = page.getByRole('dialog', { name: '清除 Telegram 代理' })
  await confirm.getByRole('button', { name: '清除代理' }).click()
  await expect(row).toContainText('未配置 · 直连')
  expect(writes).toEqual([
    { values: { telegram_proxy_url: httpProxy }, expected_version: 5, inherit: [] },
    { values: { telegram_proxy_url: socksProxy }, expected_version: 6, inherit: [] },
    { values: { telegram_proxy_url: '' }, expected_version: 7, inherit: [] }
  ])
})

test('AI model thinking effort is saved, filtered by API format, and cleared', async ({ page }) => {
  let model
  const creates = []
  const updates = []
  await adminFixture(page, async (route, url) => {
    if (url.pathname === '/api/admin/settings') {
      await route.fulfill({ json: { _version: 1 } })
      return true
    }
    if (url.pathname === '/api/admin/ai-models') {
      if (route.request().method() === 'POST') {
        const values = route.request().postDataJSON()
        creates.push(values)
        model = { id: 1, version: 1, ...values }
        await route.fulfill({ json: { id: model.id } })
      } else {
        await route.fulfill({ json: { items: model ? [model] : [] } })
      }
      return true
    }
    if (url.pathname === '/api/admin/ai-models/1' && route.request().method() === 'PUT') {
      const patch = route.request().postDataJSON()
      updates.push(patch)
      model = { ...model, ...patch.values, version: model.version + 1 }
      await route.fulfill({ json: { success: true, version: model.version } })
      return true
    }
    return false
  }, { openGroup: false })

  await page.locator('.root-section-list button').filter({ has: page.getByText('总设置', { exact: true }) }).click()
  await page.getByRole('button', { name: 'AI模型 OpenAI / Anthropic' }).click()
  await page.getByRole('button', { name: '新增模型' }).first().click()

  const editor = page.locator('form.ai-model-sheet')
  const effort = editor.getByRole('combobox', { name: '思考等级' })
  await expect(effort).toHaveValue('')
  await expect(effort).toHaveAccessibleDescription('可用等级因模型而异。')
  await editor.getByLabel(/^配置名称/).fill('Review Model')
  await editor.getByLabel(/^模型名/).fill('review-model')
  await effort.selectOption('high')
  await editor.getByRole('button', { name: '创建模型' }).click()

  const card = page.locator('.ai-model-card').filter({ hasText: 'Review Model' })
  await expect(card).toContainText('思考等级 高（high）')
  expect(creates).toHaveLength(1)
  expect(creates[0]).toMatchObject({ api_format: 'openai_responses', reasoning_effort: 'high' })

  await card.getByRole('button', { name: '编辑' }).click()
  await expect(effort).toHaveValue('high')
  await editor.getByRole('button', { name: /^OpenAI Chat Completions/ }).click()
  await expect(effort).toHaveValue('high')
  await effort.selectOption('minimal')
  await editor.getByRole('button', { name: /^Anthropic API/ }).click()
  await expect(effort).toHaveValue('')
  await expect(effort.locator('option')).toHaveText(['模型默认', '低（low）', '中（medium）', '高（high）', '极高（xhigh）', '最高（max）'])
  await expect(effort).toHaveAccessibleDescription('请选择支持自适应思考的模型及其支持的等级。')
  await effort.selectOption('max')
  await editor.getByRole('button', { name: '保存模型' }).click()
  await expect(card).toContainText('思考等级 最高（max）')

  await card.getByRole('button', { name: '编辑' }).click()
  await expect(effort).toHaveValue('max')
  await effort.selectOption('')
  await editor.getByRole('button', { name: '保存模型' }).click()
  await expect(card.getByText(/^思考等级/)).toHaveCount(0)
  await card.getByRole('button', { name: '编辑' }).click()
  await expect(effort).toHaveValue('')
  expect(updates).toEqual([
    { values: { api_format: 'anthropic', reasoning_effort: 'max' }, expected_version: 1 },
    { values: { reasoning_effort: '' }, expected_version: 2 }
  ])
})

test('command settings save the report notification mode as a versioned patch', async ({ page }) => {
  let submitted, expectedVersion
  await adminFixture(page, async (route, url) => {
    if (url.pathname.endsWith('/moderation-commands')) {
      if (route.request().method() === 'PUT') {
        submitted = route.request().postDataJSON(); expectedVersion = route.request().headers()['x-expected-version']
        await route.fulfill({ json: { version: 8, chat_id: -1, report_notify_mode: 'both' } })
      } else await route.fulfill({ json: { version: 7, chat_id: -1, report_notify_mode: 'private' } })
      return true
    }
    return false
  })
  await page.getByRole('button', { name: /指令管理 管理/ }).click()
  await page.getByRole('button', { name: /^\/report/ }).click()
  await page.getByRole('button', { name: /^举报通知方式/ }).click()
  const dialog = page.getByRole('dialog', { name: '举报通知方式', exact: true })
  await dialog.getByText('私信 + 群内', { exact: true }).click()
  await dialog.getByRole('button', { name: '完成', exact: true }).click()
  await expect(dialog).toHaveCount(0)
  await expect(page.getByText('配置尚未加载')).toHaveCount(0)
  expect(expectedVersion).toBe('7')
  expect(submitted.expected_version).toBe(7)
  expect(submitted.values.report_notify_mode).toBe('both')
})

test('passkey binding asks for the current password in a dialog and sections are never clipped', async ({ page }) => {
  const calls = []
  await adminFixture(page, async (route, url) => {
    if (url.pathname === '/api/admin/reauthenticate') { calls.push(['reauth', route.request().postDataJSON().password]); await route.fulfill({ json: {} }); return true }
    if (url.pathname === '/api/admin/passkeys/register/options') { calls.push(['options']); await route.fulfill({ status: 400, json: { detail: 'fixture stop' } }); return true }
    return false
  })
  await page.setViewportSize({ width: page.viewportSize().width, height: 640 })
  await page.locator('.root-pane, .root-section-list').getByRole('button', { name: /个人资料/ }).first().click()
  const clipped = await page.locator('.profile-security-section').evaluateAll(items => items.map(el => el.scrollHeight - el.clientHeight))
  expect(clipped.every(value => value <= 1)).toBe(true)
  await expect(page.getByPlaceholder('当前密码')).toHaveCount(0)
  await page.getByRole('button', { name: '绑定', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: '确认身份', exact: true })
  await dialog.locator('input[type="password"]').fill('current-password')
  await dialog.getByRole('button', { name: '确认并绑定', exact: true }).click()
  await expect(dialog).toHaveCount(0)
  await expect.poll(() => calls).toEqual([['reauth', 'current-password'], ['options']])
  await expect(page.getByText('fixture stop')).toBeVisible()
})

test('review queue empty state and tickets render on rounded cards', async ({ page }) => {
  let filled = false
  await adminFixture(page, async (route, url) => {
    if (url.pathname.endsWith('/stats')) { await route.fulfill({ json: { totals: {}, moderation: {}, ai_review: {} } }); return true }
    if (url.pathname.endsWith('/reviews')) {
      await route.fulfill({ json: { items: filled ? [{ id: 1, chat_id: -1, user_id: 2, source: 'report', status: 'pending', evidence: 'first' }, { id: 2, chat_id: -1, user_id: 3, source: 'ai', status: 'pending', evidence: 'second' }] : [] } }); return true
    }
    return false
  })
  await page.getByRole('button', { name: /数据 查看审核状态/ }).click()
  const empty = page.locator('.review-queue > .muted', { hasText: '暂无工单' })
  await expect(empty).toHaveCount(0)
  await page.getByRole('navigation', { name: '数据分类' }).getByRole('button', { name: /复核、举报与申诉|复核申诉/ }).click()
  await expect(empty).toHaveCSS('border-top-left-radius', '20px')
  expect(await empty.evaluate(el => getComputedStyle(el).backgroundColor)).not.toBe('rgba(0, 0, 0, 0)')
  filled = true
  await page.getByRole('button', { name: '刷新工单' }).click()
  const cards = page.locator('.review-queue > article')
  await expect(cards).toHaveCount(2)
  await expect(cards.first()).toHaveCSS('border-top-left-radius', '20px')
  await expect(cards.last()).toHaveCSS('border-bottom-left-radius', '20px')
})

test('captcha settings are saved only after the new configuration passes a captcha check', async ({ page }) => {
  await page.route('**/js.hcaptcha.com/**', (route) => route.fulfill({ contentType: 'application/javascript', body: `(() => {
    const onload = new URL(document.currentScript.src).searchParams.get('onload')
    window.__hc = { renders: 0 }
    window.hcaptcha = {
      render(el, options) { window.__hc.renders++; window.__hc.options = options; el.textContent = 'fake hCaptcha'; return 'widget-' + window.__hc.renders },
      reset() {},
      remove() {}
    }
    setTimeout(() => window[onload](), 0)
  })()` }))
  const writes = []
  let version = 3
  let rejectNext = true
  await adminFixture(page, async (route, url) => {
    if (url.pathname !== '/api/admin/settings') return false
    if (route.request().method() === 'PUT') {
      writes.push(route.request().postDataJSON())
      if (rejectNext) {
        rejectNext = false
        await route.fulfill({ status: 400, json: { detail: '新配置未通过验证，没有保存：Site Key 与 Secret 不是同一组' } })
      } else {
        version += 1
        await route.fulfill({ json: { success: true, version } })
      }
    } else {
      await route.fulfill({ json: {
        _version: version, captcha_provider: 'turnstile', cf_turnstile_site_key: 'turnstile-site-key', hcaptcha_site_key: '',
        has_secret: { cf_turnstile_secret: true, hcaptcha_secret: false }
      } })
    }
    return true
  }, { openGroup: false })

  await page.locator('.root-section-list button').filter({ has: page.getByText('总设置', { exact: true }) }).click()
  await page.getByRole('button', { name: '人机验证 Turnstile / reCAPTCHA / hCaptcha' }).click()
  await expect(page.getByText('入群申请正在使用这一组配置')).toBeVisible()

  await page.getByRole('button', { name: /^hCaptcha / }).click()
  await expect(page.getByText('尚未启用：用这一组配置完成一次验证后才会用于入群申请')).toBeVisible()
  expect(writes, 'choosing a provider only shows its settings').toHaveLength(0)

  await page.getByRole('button', { name: /验证并启用/ }).click()
  const sheet = page.getByRole('dialog', { name: 'hCaptcha 配置' })
  await sheet.getByRole('button', { name: '验证并保存' }).click()
  await expect(sheet.getByText('请填写 Site Key')).toBeVisible()
  await sheet.getByLabel('hCaptcha Site Key').fill('new-site-key')
  await sheet.getByRole('button', { name: '验证并保存' }).click()
  await expect(sheet.getByText('请填写 Secret')).toBeVisible()
  await sheet.getByLabel('hCaptcha Secret').fill('new-secret')
  await sheet.getByRole('button', { name: '验证并保存' }).click()

  await expect(sheet.getByText('fake hCaptcha')).toBeVisible()
  expect(await page.evaluate(() => window.__hc.options.sitekey), 'the check uses the entered site key').toBe('new-site-key')
  expect(writes, 'nothing is saved before the check').toHaveLength(0)

  await page.evaluate(() => window.__hc.options.callback('rejected-answer'))
  await expect(sheet.getByText('新配置未通过验证，没有保存：Site Key 与 Secret 不是同一组')).toBeVisible()
  await expect.poll(() => page.evaluate(() => window.__hc.renders), { message: 'a fresh challenge after a rejection' }).toBe(2)
  await expect(page.getByText('尚未启用：用这一组配置完成一次验证后才会用于入群申请')).toBeAttached()

  await page.evaluate(() => window.__hc.options.callback('passing-answer'))
  await expect(sheet).toBeHidden()
  await expect(page.getByText('入群申请正在使用这一组配置')).toBeVisible()
  await expect(page.getByRole('button', { name: /^hCaptcha 使用中/ })).toBeVisible()
  const patch = { captcha_provider: 'hcaptcha', hcaptcha_site_key: 'new-site-key', hcaptcha_secret: 'new-secret' }
  expect(writes).toEqual([
    { values: patch, expected_version: 3, inherit: [], captcha_verification: { token: 'rejected-answer' } },
    { values: patch, expected_version: 3, inherit: [], captcha_verification: { token: 'passing-answer' } }
  ])
})
