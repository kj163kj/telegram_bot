import { test, expect } from '@playwright/test'

test('message control patches preserve loaded versions even after another read', async ({ page }) => {
  let submitted, expectedVersion, reads = 0
  await page.route('**/api/**', async (route) => {
    if (route.request().url().endsWith('/api/admin/groups/-1/message-control')) {
      if (route.request().method() === 'PUT') { submitted = route.request().postDataJSON(); expectedVersion = route.request().headers()['x-expected-version']; await route.fulfill({ status: 409, json: { detail: 'conflict' } }) }
      else await route.fulfill({ json: { version: ++reads, chat_id: -1, long_text_reply: 'original', auto_delete_types: { links: true } } })
    } else await route.fulfill({ json: {} })
  })
  await page.goto('/admin/login')
  const result = await page.evaluate(async () => { const { adminApi } = await import('/src/api.js'); const original = await adminApi.messageControl(-1); await adminApi.messageControl(-1); const draft = { ...original, long_text_reply: 'changed' }; try { await adminApi.saveMessageControl(-1, draft) } catch (error) { return { status: error.status, draft: draft.long_text_reply } } })
  expect(submitted).toEqual({ values: { long_text_reply: 'changed' }, expected_version: 1 })
  expect(expectedVersion).toBe('1')
  expect(result).toEqual({ status: 409, draft: 'changed' })
})

test('versioned settings send only changed values and retain drafts on conflict', async ({ page }) => {
  let submitted
  await page.route('**/api/**', async (route) => {
    if (route.request().url().endsWith('/api/admin/groups/-1/settings')) {
      if (route.request().method() === 'PUT') {
        submitted = route.request().postDataJSON()
        await route.fulfill({ status: 409, json: { detail: '配置已修改，请刷新后重试', code: 'conflict' } })
      } else await route.fulfill({ json: { _version: 3, _overrides: {}, quiz_count: '5', required_correct_count: '3' } })
    } else await route.fulfill({ json: {} })
  })
  await page.goto('/admin/login')
  const result = await page.evaluate(async () => {
    const { adminApi } = await import('/src/api.js')
    const values = await adminApi.groupSettings(-1)
    const draft = { ...values, quiz_count: '7' }
    try { await adminApi.saveGroupSettings(-1, draft); return null }
    catch (err) { return { status: err.status, code: err.code, draft: draft.quiz_count } }
  })
  expect(submitted).toEqual({ values: { quiz_count: '7' }, expected_version: 3, inherit: [] })
  expect(result).toEqual({ status: 409, code: 'conflict', draft: '7' })
})

test('expired verification has a terminal recovery view', async ({ page }) => {
  await page.route('**/api/**', async (route) => {
    const path = new URL(route.request().url()).pathname
    if (path.endsWith('/config')) await route.fulfill({ json: { verification_mode: 'full_quiz' } })
    else if (path.endsWith('/validate-token')) await route.fulfill({ json: { status: 'superseded', expired: true } })
    else await route.fulfill({ json: {} })
  })
  await page.goto('/?token=old')
  await expect(page.getByRole('heading', { name: '验证暂不可用' })).toBeVisible()
  await expect(page.getByRole('button', { name: '返回 Telegram' })).toBeVisible()
  await expect(page.getByText('该申请已结束，请返回 Telegram 重新申请')).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  await page.screenshot({ path: test.info().outputPath('verification-terminal.png'), fullPage: true })
})

test('keyword preview uses server matching and never writes a rule', async ({ page }) => {
  let writes = 0
  await page.route('**/api/**', async (route) => {
    const path = new URL(route.request().url()).pathname
    if (path.endsWith('/keyword-preview')) {
      expect(route.request().postDataJSON()).toMatchObject({ text: 'ＡＤ', pattern: 'ad' })
      await route.fulfill({ json: { matched: true, normalized_text: 'AD' } })
    } else {
      if (!['GET', 'HEAD'].includes(route.request().method())) writes++
      await route.fulfill({ json: {} })
    }
  })
  await page.goto('/admin/login')
  const result = await page.evaluate(async () => {
    const { adminApi } = await import('/src/api.js')
    return adminApi.keywordPreview({ chat_id: -1, text: 'ＡＤ', pattern: 'ad', match_type: 'keyword', match_mode: 'exact' })
  })
  expect(result.matched).toBe(true)
  expect(writes).toBe(0)
})
