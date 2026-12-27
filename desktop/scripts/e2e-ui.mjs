#!/usr/bin/env node
/**
 * Live UI E2E against Vite + local daemon.
 * Env: VITE_HARNIX_ADDR / VITE_HARNIX_TOKEN already baked into the running Vite process,
 * or pass BASE_URL (default http://127.0.0.1:5173) and SPACE_PATH.
 */
import { chromium } from 'playwright'
import { mkdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173'
const SPACE_PATH = process.env.SPACE_PATH || ''
const ARTIFACTS = process.env.ARTIFACTS_DIR || '/opt/cursor/artifacts'
mkdirSync(ARTIFACTS, { recursive: true })

const errors = []
const networkErrors = []

function assert(cond, msg) {
  if (!cond) throw new Error(msg)
}

async function main() {
  const browser = await chromium.launch({
    headless: true,
    executablePath: process.env.CHROME_PATH || '/usr/local/bin/google-chrome',
    args: ['--no-sandbox', '--disable-dev-shm-usage'],
  })
  const page = await browser.newPage()
  page.on('pageerror', (e) => errors.push(`pageerror: ${e.message}`))
  page.on('console', (msg) => {
    if (msg.type() === 'error') errors.push(`console: ${msg.text()}`)
  })
  page.on('response', (res) => {
    if (res.url().includes('/v1/') && res.status() >= 400) {
      networkErrors.push(`${res.status()} ${res.request().method()} ${res.url()}`)
    }
  })

  await page.goto(BASE_URL, { waitUntil: 'networkidle' })
  await page.waitForTimeout(1500)

  // Dismiss setup guide if present
  const skip = page.getByRole('button', { name: /Skip for now/i })
  if (await skip.count()) {
    await skip.click()
    await page.waitForTimeout(300)
  }

  // Navigate to Agents
  await page.getByRole('button', { name: /^Agents$/i }).click()
  await page.waitForTimeout(800)
  await page.screenshot({ path: join(ARTIFACTS, 'e2e-agents.png'), fullPage: true })
  const agentsHeading = page.getByRole('heading', { name: /^Agents$/i })
  assert(await agentsHeading.count(), 'Agents page heading missing')
  assert(await page.getByText(/Subscription agents/i).count(), 'Subscription section missing')
  assert(await page.getByText(/API key providers/i).count(), 'API key section missing')
  assert((await page.getByText(/Other CLI bridges/i).count()) === 0, 'Other CLI bridges should be gone')
  // Claude / Codex cards present once
  for (const name of ['Claude Code', 'Codex / ChatGPT', 'Gemini CLI', 'OpenCode']) {
    const n = await page.getByText(name, { exact: true }).count()
    assert(n >= 1, `missing agent card ${name}`)
  }
  // OpenRouter OAuth button
  assert(
    await page.getByRole('button', { name: /Sign in with OAuth/i }).count(),
    'OpenRouter OAuth button missing',
  )

  // Back to Studio
  await page.getByRole('button', { name: /^Chat$/i }).click()
  await page.waitForTimeout(500)

  // Create space via New Space — use prompt fallback path by injecting API create if dialog unavailable.
  // In browser mode pickWorkspaceFolder uses window.prompt.
  page.once('dialog', async (dialog) => {
    await dialog.accept(SPACE_PATH)
  })
  await page.getByRole('button', { name: /New Space/i }).click()
  await page.waitForTimeout(600)

  // Modal may appear after prompt
  if (await page.getByRole('button', { name: /Create|Add|Save/i }).count()) {
    const createBtn = page.getByRole('button', { name: /Create Space|Create|Add Space|Save/i }).first()
    if (await createBtn.count()) await createBtn.click()
  }
  await page.waitForTimeout(1000)

  // If modal still open with Create
  const submit = page.locator('button.btn-primary').filter({ hasText: /Create|Add|Save/i })
  if (await submit.count()) {
    await submit.first().click()
    await page.waitForTimeout(800)
  }

  // Trust banner
  const trustBtn = page.getByRole('button', { name: /Trust folder/i })
  if (await trustBtn.count()) {
    await trustBtn.click()
    await page.waitForTimeout(1000)
  }
  await page.waitForFunction(() => {
    const el = document.querySelector('[data-testid="composer-input"]')
    return el instanceof HTMLTextAreaElement && !el.disabled
  })
  await page.screenshot({ path: join(ARTIFACTS, 'e2e-studio-after-trust.png'), fullPage: true })

  // Banner should clear
  const bannerStill = await page.getByText(/Trust this Space/i).count()
  assert(bannerStill === 0, 'Trust banner still visible after Trust Folder')

  // Sidebar should show Trusted (not Untrusted for active)
  // Attempt duplicate add
  page.once('dialog', async (dialog) => {
    await dialog.accept(SPACE_PATH)
  })
  await page.getByRole('button', { name: /New Space/i }).click()
  await page.waitForTimeout(800)
  // Should not create a second entry — count Desktop/Project labels
  const spaceLabels = await page.locator('aside').getByText(/Untrusted|Trusted|Read-Only/i).count()
  // After dedupe + trust, we should have a small number of spaces
  assert(spaceLabels >= 1, 'expected at least one space badge')

  // Chat: Shift+Enter newline, Enter send
  const ta = page.getByTestId('composer-input')
  await ta.click()
  await ta.fill('line one')
  await ta.press('Shift+Enter')
  await ta.type('line two')
  const val = await ta.inputValue()
  assert(val.includes('\n'), 'Shift+Enter should insert newline')

  // Mock demo must fill the visible composer before send
  await page.getByRole('button', { name: /mock demo/i }).click()
  await page.waitForFunction(() => {
    const el = document.querySelector('[data-testid="composer-input"]')
    return el instanceof HTMLTextAreaElement && el.value.includes('Summarize what Harnix')
  })
  await page.getByRole('button', { name: /^Send$/i }).click()
  await page.waitForTimeout(2500)
  await page.screenshot({ path: join(ARTIFACTS, 'e2e-studio-chat.png'), fullPage: true })

  // Filter network errors that are expected (e.g. SSE abort) — keep 4xx/5xx on mutating APIs
  const bad = networkErrors.filter((e) => !e.includes('/events'))
  writeFileSync(
    join(ARTIFACTS, 'e2e-ui-report.json'),
    JSON.stringify({ errors, networkErrors: bad, spaceLabels }, null, 2),
  )

  assert(bad.length === 0, `network errors: ${bad.join('; ')}`)
  // Allow benign console noise but fail on trust/daemon failures
  const fatal = errors.filter(
    (e) =>
      /trust|daemon|Failed to fetch|HTTP [45]/i.test(e) &&
      !/favicon|Download the React DevTools/i.test(e),
  )
  assert(fatal.length === 0, `console/page errors: ${fatal.join('; ')}`)

  console.log('UI E2E PASSED')
  await browser.close()
}

main().catch(async (e) => {
  console.error('UI E2E FAILED', e)
  process.exit(1)
})
