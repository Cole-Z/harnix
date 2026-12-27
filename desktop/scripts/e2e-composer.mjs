#!/usr/bin/env node
/**
 * Regression: composer text must survive polling, streaming, and New Chat.
 * Requires Vite + daemon. BASE_URL defaults to http://localhost:5173.
 */
import { chromium } from 'playwright'

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173'

function assert(cond, msg) {
  if (!cond) throw new Error(msg)
}

async function skipAndTrust(page) {
  const skip = page.getByRole('button', { name: /Skip for now/i })
  if (await skip.count()) {
    await skip.click()
    await page.waitForTimeout(300)
  }
  const trustBtn = page.getByRole('button', { name: /Trust folder/i })
  if (await trustBtn.count()) {
    await trustBtn.click()
    await page.waitForTimeout(800)
  }
}

async function main() {
  const browser = await chromium.launch({
    headless: true,
    args: ['--no-sandbox', '--disable-dev-shm-usage'],
  })
  const page = await browser.newPage()
  await page.goto(BASE_URL, { waitUntil: 'networkidle' })
  await skipAndTrust(page)

  const input = page.getByTestId('composer-input')
  await input.waitFor({ timeout: 8000 })
  await page.waitForFunction(() => {
    const el = document.querySelector('[data-testid="composer-input"]')
    return el instanceof HTMLTextAreaElement && !el.disabled
  })
  const mountId = await page.getByTestId('composer').getAttribute('data-mount-id')

  await input.fill('seed for composer regression')
  await page.getByRole('button', { name: /^Send$/i }).click()
  await page.waitForTimeout(1500)

  await page.getByRole('button', { name: /New chat/i }).click()
  await page.getByText('Untitled chat', { exact: true }).waitFor()
  await input.click()

  const typed = 'continuous typing must survive polls'
  for (const ch of typed) {
    await input.type(ch, { delay: 90 })
    const value = await input.inputValue()
    assert(typed.startsWith(value) || value === typed.slice(0, value.length), `input wiped mid-type: ${JSON.stringify(value)}`)
    assert(value.length > 0, 'composer emptied while typing')
  }
  assert((await input.inputValue()) === typed, 'typed text missing before poll wait')

  // Cross at least two 4s poll cycles while a run may still be streaming.
  for (let i = 0; i < 10; i++) {
    await page.waitForTimeout(500)
    const value = await input.inputValue()
    assert(value === typed, `composer lost text during poll/stream at t=${i * 500}ms: ${JSON.stringify(value)}`)
    const currentMount = await page.getByTestId('composer').getAttribute('data-mount-id')
    assert(currentMount === mountId, 'composer remounted during background updates')
    assert(await page.getByText('Untitled chat', { exact: true }).count(), 'New Chat tab disappeared during poll')
  }

  // Same-chat follow-up after selecting the live session again.
  await page.getByText('seed for composer regression').first().click()
  await input.fill('')
  await input.type('follow-up stays put', { delay: 40 })
  await page.waitForTimeout(4500)
  assert((await input.inputValue()) === 'follow-up stays put', 'same-chat draft lost after polling')

  console.log('COMPOSER E2E PASSED')
  await browser.close()
}

main().catch((e) => {
  console.error('COMPOSER E2E FAILED', e)
  process.exit(1)
})
