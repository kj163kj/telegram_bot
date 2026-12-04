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

test('identical simultaneous submissions share one network mutation', async ({ page }) => {
  let writes = 0
  await page.route('**/api/**', async (route) => {
    if (new URL(route.request().url()).pathname === '/api/admin/questions') {
      writes++
      await route.fulfill({ json: { id: 1 } })
    } else await route.fulfill({ json: {} })
  })
  await page.goto('/admin/login')
  const result = await page.evaluate(async () => {
    const { adminApi } = await import('/src/api.js')
    const payload = { chat_id: -1, content: 'Question', options: ['a', 'b'], answer_index: 0 }
    return Promise.all([adminApi.createQuestion(payload), adminApi.createQuestion(payload)])
  })
  expect(writes).toBe(1)
  expect(result).toEqual([{ id: 1 }, { id: 1 }])
})

test('Mini App restores captcha state, retries an empty question bank and shows pending approval', async ({ page }) => {
  let bankAvailable = false, submitted, polls = 0
  await page.route('**/api/**', async (route) => {
    const path = new URL(route.request().url()).pathname
    if (path.endsWith('/config')) await route.fulfill({ json: { requires_questions: true, requires_channel_join: false } })
    else if (path.endsWith('/validate-token')) await route.fulfill({ json: { valid: true, status: 'pending', captcha_verified: true, first_name: 'Member' } })
    else if (path.endsWith('/questions')) await route.fulfill({ json: { questions: !bankAvailable ? [] : [{ id: 1, content: 'Restored question', options: [{ key: '0', label: 'A', text: 'answer' }, { key: '1', label: 'B', text: 'other' }] }] } })
    else if (path.endsWith('/submit')) { submitted = route.request().postDataJSON(); await route.fulfill({ json: { passed: true, approved: false, score: 1, total: 1 } }) }
    else if (path.endsWith('/status')) { polls++; await route.fulfill({ json: { approved: false, status: 'retry' } }) }
    else await route.fulfill({ json: {} })
  })
  await page.goto('/?token=restored')
  await expect(page.getByText('题库暂不可用，请联系管理员')).toBeVisible()
  bankAvailable = true
  await page.getByRole('button', { name: '重试', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Restored question' })).toBeVisible()
  await page.getByRole('button', { name: 'A answer' }).click()
  await page.getByRole('button', { name: '提交答案' }).click()
  await expect(page.getByRole('heading', { name: '等待入群批准' })).toBeVisible()
  expect(submitted).toEqual({ token: 'restored', answers: { '1': '0' } })
  await expect.poll(() => polls).toBeGreaterThan(0)
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({ path: test.info().outputPath('pending-approval.png'), fullPage: true })
})

test('Mini App network retry restores the current state and terminal polling stops', async ({ page }) => {
  let validates = 0, polls = 0
  await page.clock.install()
  await page.route('**/api/**', async (route) => {
    const path = new URL(route.request().url()).pathname
    if (path.endsWith('/config')) await route.fulfill({ json: { requires_channel_join: true } })
    else if (path.endsWith('/validate-token')) {
      if (++validates === 1) await route.abort('failed')
      else await route.fulfill({ json: { status: 'graded', human_verification_completed: true } })
    } else if (path.endsWith('/channel-membership')) { polls++; await route.fulfill({ status: 409, json: { detail: '申请已经过期' } }) }
    else await route.fulfill({ json: {} })
  })
  await page.goto('/?token=network')
  await expect(page.getByRole('heading', { name: '验证暂不可用' })).toBeVisible()
  await page.getByRole('button', { name: '重试', exact: true }).click()
  await expect(page.getByText('申请已经过期')).toBeVisible()
  await page.clock.runFor(12000)
  expect(polls).toBe(1)
})

test('hCaptcha renders after its API is ready and resets after a rejected token', async ({ page }) => {
  const fakeApi = `(() => {
    const onload = new URL(document.currentScript.src).searchParams.get('onload')
    let ready = false
    window.__hc = { renders: 0, resets: 0, early: 0 }
    window.hcaptcha = {
      render(el, options) { if (!ready) window.__hc.early++; window.__hc.renders++; window.__hc.options = options; el.textContent = 'fake hCaptcha'; return 'widget-1' },
      reset() { window.__hc.resets++ },
      remove() {}
    }
    setTimeout(() => { ready = true; window[onload]() }, 400)
  })()`
  await page.route('**/js.hcaptcha.com/**', (route) => route.fulfill({ contentType: 'application/javascript', body: fakeApi }))
  let verifications = 0
  await page.route('**/api/**', async (route) => {
    const path = new URL(route.request().url()).pathname
    if (path.endsWith('/config')) await route.fulfill({ json: { captcha_provider: 'hcaptcha', captcha_site_key: 'fixture', requires_turnstile: true } })
    else if (path.endsWith('/validate-token')) await route.fulfill({ json: { status: 'pending' } })
    else if (path.endsWith('/captcha-verify')) { verifications++; await route.fulfill({ status: 400, json: { detail: 'Captcha verification failed' } }) }
    else await route.fulfill({ json: {} })
  })
  await page.goto('/?token=hcaptcha-ready')
  await expect(page.getByText('fake hCaptcha')).toBeVisible()
  expect(await page.evaluate(() => window.__hc.early)).toBe(0)
  await page.evaluate(() => window.__hc.options.callback('single-use-token'))
  await expect(page.getByText('Captcha verification failed')).toBeVisible()
  expect(verifications).toBe(1)
  expect(await page.evaluate(() => window.__hc.resets)).toBe(1)
})

test('captcha script failure offers a working reload', async ({ page }) => {
  let scripts = 0
  await page.route('**/js.hcaptcha.com/**', async (route) => { scripts++; await route.abort('failed') })
  await page.route('**/api/**', async (route) => {
    const path = new URL(route.request().url()).pathname
    if (path.endsWith('/config')) await route.fulfill({ json: { captcha_provider: 'hcaptcha', captcha_site_key: 'fixture' } })
    else if (path.endsWith('/validate-token')) await route.fulfill({ json: { status: 'pending' } })
    else await route.fulfill({ json: {} })
  })
  await page.goto('/?token=captcha')
  await expect(page.getByText('人机验证脚本加载失败')).toBeVisible()
  await page.getByRole('button', { name: '重试', exact: true }).click()
  await expect.poll(() => scripts).toBe(2)
  await expect(page.getByText('人机验证脚本加载失败')).toBeVisible()
})
