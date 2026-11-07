import { test, expect } from '@playwright/test'

async function mockQuiz(page, poll) {
  await page.clock.install()
  await page.route('**/api/**', async (route) => {
    const path = new URL(route.request().url()).pathname
    if (path.endsWith('/config')) await route.fulfill({ json: { requires_channel_join: true } })
    else if (path.endsWith('/validate-token')) await route.fulfill({ json: { human_verification_completed: true, status: 'pending' } })
    else if (path.endsWith('/channel-membership')) await poll(route)
    else await route.fulfill({ json: {} })
  })
  await page.goto('/?token=busy-regression')
}

test('temporary busy 409 retries and reaches approval', async ({ page }) => {
  let polls = 0
  await mockQuiz(page, async (route) => {
    if (++polls === 1) {
      await route.fulfill({ status: 409, headers: { 'Retry-After': '4' }, json: { code: 'verification_busy', detail: 'Verification is already being processed' } })
    } else {
      await route.fulfill({ json: { approved: true } })
    }
  })
  await expect(page.getByRole('heading', { name: '等待入群批准' })).toBeVisible()
  await expect(page.getByText('Verification is already being processed')).toBeVisible()
  await expect(page.getByRole('heading', { name: '验证暂不可用' })).toHaveCount(0)
  await page.evaluate(() => { window.dispatchEvent(new Event('focus')); document.dispatchEvent(new Event('visibilitychange')) })
  await page.clock.runFor(3000)
  expect(polls).toBe(1)
  await page.clock.runFor(5000)
  await expect(page.getByRole('heading', { name: '入群申请已批准' })).toBeVisible()
  expect(polls).toBe(2)
  await expect(page.getByText('Verification is already being processed')).toHaveCount(0)
  await page.clock.runFor(60000)
  expect(polls).toBe(2)
})

test('repeated busy responses back off with a bounded delay', async ({ page }) => {
  let polls = 0
  let approve = false
  await mockQuiz(page, async (route) => {
    polls++
    if (approve) await route.fulfill({ json: { approved: true } })
    else await route.fulfill({ status: 409, headers: { 'Retry-After': '4' }, json: { code: 'verification_busy', detail: `Busy ${polls}` } })
  })
  await expect(page.getByText('Busy 1', { exact: true })).toBeVisible()
  for (const delay of [4000, 8000, 16000, 30000, 30000]) {
    const before = polls
    let elapsed = 0
    while (polls === before && elapsed <= delay + 4000) {
      await page.clock.runFor(1000)
      elapsed += 1000
      await page.evaluate(() => window.dispatchEvent(new Event('focus')))
    }
    expect(polls).toBe(before + 1)
    expect(elapsed).toBeGreaterThanOrEqual(delay - 1000)
    expect(elapsed).toBeLessThanOrEqual(delay + 4000)
    await expect(page.getByText(`Busy ${polls}`, { exact: true })).toBeVisible()
  }
  approve = true
  await page.clock.runFor(36000)
  await expect(page.getByRole('heading', { name: '入群申请已批准' })).toBeVisible()
})

test('a terminal 409 still stops polling even with the busy detail text', async ({ page }) => {
  let polls = 0
  await mockQuiz(page, async (route) => {
    polls++
    await route.fulfill({ status: 409, json: { code: 'conflict', detail: 'Verification is already being processed' } })
  })
  await expect(page.getByRole('heading', { name: '验证暂不可用' })).toBeVisible()
  await page.clock.runFor(120000)
  await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  expect(polls).toBe(1)
})

test('rate limits still honor Retry-After after a busy response', async ({ page }) => {
  let polls = 0
  await mockQuiz(page, async (route) => {
    polls++
    if (polls === 1) await route.fulfill({ status: 409, json: { code: 'verification_busy', detail: 'Busy' } })
    else if (polls === 2) await route.fulfill({ status: 429, headers: { 'Retry-After': '60' }, json: { code: 'rate_limited', detail: 'Rate limited' } })
    else await route.fulfill({ json: { approved: true } })
  })
  await expect(page.getByText('Busy', { exact: true })).toBeVisible()
  await page.clock.runFor(8000)
  await expect(page.getByText('Rate limited', { exact: true })).toBeVisible()
  await page.clock.runFor(48000)
  await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  expect(polls).toBe(2)
  await page.clock.runFor(16000)
  await expect(page.getByRole('heading', { name: '入群申请已批准' })).toBeVisible()
  expect(polls).toBe(3)
})
