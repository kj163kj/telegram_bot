import { test, expect } from '@playwright/test'

// The AI review keyword gate matches as keyword replies do: keywords, fuzzy
// or exact, or regular expressions, with a try-match before saving.
test('the AI keyword gate takes keywords or regular expressions with a try-match', async ({ page }) => {
  const writes = []
  const previews = []
  let settings = {
    version: 3, chat_id: -1001234567890, enabled: 1, use_context: 1, context_length: 5, reply_text: '', include_bots: 0, skip_admins: 1,
    keyword_gate_mode: 'blacklist', keyword_gate_keywords: '代充,引流', keyword_gate_match_type: 'keyword', keyword_gate_match_mode: 'fuzzy'
  }
  await page.addInitScript(() => localStorage.setItem('admin_token', 'fixture'))
  await page.route('**/api/**', async (route) => {
    const url = new URL(route.request().url())
    const method = route.request().method()
    if (url.pathname === '/api/admin/groups/-1001234567890/spam-filter') {
      await route.fulfill({ json: { settings, rules: [], admins: [], ai_outage: null } })
    } else if (url.pathname === '/api/admin/groups/-1001234567890/spam-filter/settings' && method === 'PUT') {
      const body = route.request().postDataJSON()
      writes.push(body)
      settings = { ...settings, ...body.values, version: settings.version + 1 }
      await route.fulfill({ json: settings })
    } else if (url.pathname === '/api/admin/groups/-1001234567890/spam-filter/keyword-preview') {
      const body = route.request().postDataJSON()
      previews.push(body)
      await route.fulfill({ json: { matched: body.text.startsWith('代开'), pattern: '^代(充|开)' } })
    } else {
      const values = {
        '/api/admin/me': { user: { id: 1, username: 'owner', role: 'super_admin' } },
        '/api/admin/groups': { items: [{ chat_id: -1001234567890, title: 'Group One', enabled: 1 }] },
        '/api/admin/setup-status': { setup_required: false, values: {} },
        '/api/quiz/appearance': { site_name: 'nmVerify' }
      }
      await route.fulfill({ json: values[url.pathname] || { items: [] } })
    }
  })
  await page.goto('/admin')
  await page.getByRole('button', { name: /Group One 已启用/ }).click()
  await page.getByRole('button', { name: /AI识别 识别广告/ }).click()
  await expect(page.locator('.setting-row').filter({ hasText: '关键词筛选' })).toContainText('黑名单关键词 · 2 个关键词')
  await page.locator('.setting-row').filter({ hasText: '关键词筛选' }).click()
  await expect(page.getByRole('navigation', { name: '当前位置' })).toContainText('AI识别关键词筛选')
  const row = page.locator('.setting-row').filter({ hasText: '筛选关键词' })
  await expect(row).toContainText('2 个关键词 · 模糊匹配')

  await row.click()
  const sheet = page.getByRole('dialog', { name: '筛选关键词' })
  await expect(sheet.getByRole('radiogroup', { name: '匹配模式' })).toBeVisible()
  await sheet.getByRole('radio', { name: '正则' }).click()
  await expect(sheet.getByRole('radiogroup', { name: '匹配模式' })).toHaveCount(0)
  await sheet.getByRole('textbox', { name: /正则表达式/ }).fill('^代(充|开)\n\\d{6,}')
  await sheet.getByPlaceholder('试匹配文本').fill('代开 发票')
  await sheet.getByRole('button', { name: '试匹配' }).click()
  await expect(sheet.getByText('命中：^代(充|开)')).toBeVisible()
  expect(previews).toEqual([{ text: '代开 发票', keywords: '^代(充|开)\n\\d{6,}', match_type: 'regex', match_mode: 'fuzzy' }])

  await sheet.getByRole('button', { name: '保存关键词' }).click()
  await expect(sheet).toBeHidden()
  expect(writes).toHaveLength(1)
  expect(writes[0].values).toEqual({ keyword_gate_keywords: '^代(充|开)\n\\d{6,}', keyword_gate_match_type: 'regex' })
  await expect(row).toContainText('2 条正则')

  // Back to exact keywords: the mode is offered again and saved.
  await row.click()
  await sheet.getByRole('radio', { name: '关键词' }).click()
  await sheet.getByRole('radio', { name: '精准匹配' }).click()
  await sheet.getByRole('textbox', { name: /关键词/ }).fill('代充；引流\n加微信')
  await sheet.getByRole('button', { name: '保存关键词' }).click()
  await expect(sheet).toBeHidden()
  expect(writes[1].values).toEqual({ keyword_gate_keywords: '代充；引流\n加微信', keyword_gate_match_type: 'keyword', keyword_gate_match_mode: 'exact' })
  await expect(row).toContainText('3 个关键词 · 精准匹配')
})
