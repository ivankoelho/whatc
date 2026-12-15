import { test, expect, request as playwrightRequest, type Page } from '@playwright/test'
import { Client } from 'pg'
import { loginAsAdmin, ApiHelper } from '../../helpers'
import { createTestScope } from '../../framework'

/**
 * Nothing in the conversation may be cut off, at any window width and with any side panel open.
 *
 * Regression: the messages' ScrollArea allowed horizontal scrolling, so the content grew to the longest
 * message and every outgoing bubble (right-aligned) ended up past the visible edge.
 */

const DB_URL = process.env.TEST_DATABASE_URL || 'postgres://whatomate:whatomate@127.0.0.1:5432/whatomate'
const scope = createTestScope('chat-responsive')

const LONG = 'HORARIO DE RETIRADA 08;30 A 11;30 PARTE DA TARDE 14:00 AS 17:30 MANDE O COMPROVANTE PARA FINALIZAR O PEDIDO '.repeat(3)
const UNBROKEN = 'https://example.com/' + 'abcdefghij'.repeat(30)

const PANELS = [
  { name: 'no panel', info: false, notes: false },
  { name: 'Contact Info', info: true, notes: false },
  { name: 'Notes', info: false, notes: true },
  { name: 'Notes and Contact Info', info: true, notes: true },
]

async function overflowing(page: Page) {
  return page.evaluate(() => {
    const area = document.querySelector('.chat-background')!
    const viewport = area.querySelector('[data-reka-scroll-area-viewport]')!
    const edge = viewport.getBoundingClientRect()
    const bad: string[] = []
    if (edge.right > window.innerWidth + 1 || edge.left < -1) bad.push(`conversation off screen: ${edge.left}..${edge.right}`)
    if (viewport.scrollWidth > viewport.clientWidth + 1) bad.push(`conversation scrolls sideways: ${viewport.scrollWidth} > ${viewport.clientWidth}`)
    for (const bubble of area.querySelectorAll('.chat-bubble')) {
      const b = bubble.getBoundingClientRect()
      const id = bubble.parentElement!.id
      if (b.left < edge.left - 1 || b.right > edge.right + 1) bad.push(`${id}: bubble ${b.left}..${b.right} outside ${edge.left}..${edge.right}`)
      for (const el of bubble.querySelectorAll('img, video, audio, a, button, span')) {
        const r = el.getBoundingClientRect()
        if (r.width && (r.left < b.left - 1 || r.right > b.right + 1)) bad.push(`${id}: ${el.tagName} ${r.left}..${r.right} outside its bubble ${b.left}..${b.right}`)
      }
    }
    const header = document.querySelector('#notes-button')!.closest('.h-14')!
    if (header.scrollWidth > header.clientWidth + 1) bad.push(`header overflows: ${header.scrollWidth} > ${header.clientWidth}`)
    const send = document.querySelector('form button[type="submit"]')!.getBoundingClientRect()
    if (send.right > edge.right + 20) bad.push(`send button off the column: ${send.right}`)
    return bad
  })
}

test.describe('Chat responsiveness', () => {
  test.setTimeout(90_000)
  let contactId: string

  test.beforeAll(async () => {
    const ctx = await playwrightRequest.newContext()
    const api = new ApiHelper(ctx)
    await api.loginAsAdmin()
    contactId = (await api.createContact(scope.phone(), scope.name('contact'))).id
    await ctx.dispose()

    const db = new Client({ connectionString: DB_URL })
    await db.connect()
    try {
      const rows: [string, string, string, string | null, string | null][] = [
        ['incoming', 'text', 'Pix', null, null],
        ['incoming', 'text', LONG, null, null],
        ['outgoing', 'text', LONG, null, null],
        ['incoming', 'text', UNBROKEN, null, null],
        ['outgoing', 'text', UNBROKEN, null, null],
        ['outgoing', 'image', '', 'e2e/wide.png', 'wide.png'],
        ['outgoing', 'audio', '', 'e2e/audio.ogg', 'audio.ogg'],
        ['incoming', 'document', '', 'e2e/doc.zip', 'comprovante-de-pagamento-do-pedido-numero-123456789.zip'],
        ['outgoing', 'text', 'ok', null, null],
      ]
      for (const [i, [direction, type, content, url, filename]] of rows.entries()) {
        await db.query(
          `INSERT INTO messages (id, organization_id, whats_app_account, contact_id, direction, message_type, content, media_url, media_filename, status, created_at, updated_at)
           SELECT gen_random_uuid(), organization_id, 'test-account', id, $2, $3, $4, $5, $6, 'delivered', NOW() - make_interval(mins => $7), NOW()
           FROM contacts WHERE id = $1`,
          [contactId, direction, type, content, url, filename, 60 - i],
        )
      }
    } finally {
      await db.end()
    }
  })

  async function open(page: Page, width: number) {
    await page.setViewportSize({ width, height: 800 })
    // A picture wider than any bubble, so its size limit is what is being tested.
    await page.route('**/api/media/**', (route) => route.fulfill({
      contentType: 'image/svg+xml',
      body: '<svg xmlns="http://www.w3.org/2000/svg" width="1200" height="600"><rect width="1200" height="600" fill="teal"/></svg>',
    }))
    // The seeded files do not exist, so the scan never releases them: report no state, the media then renders.
    await page.route((url) => url.pathname.endsWith('/media-status'), (route) => route.fulfill({ json: { status: 'success', data: { statuses: {} } } }))
    await loginAsAdmin(page)
    await page.goto(`/chat/${contactId}`)
    await expect(page.locator('.chat-bubble').first()).toBeVisible({ timeout: 20_000 })
    for (const media of ['img', 'audio', 'a[download]']) {
      await expect(page.locator(`.chat-bubble ${media}`), `${media} rendered`).toBeVisible()
    }
    await page.waitForTimeout(400)
  }

  async function toggle(page: Page, id: string, want: boolean) {
    const button = page.locator(id)
    if ((await button.getAttribute('aria-pressed')) !== String(want)) await button.click()
  }

  for (const width of [820, 1024, 1280, 1366, 1755, 1920]) {
    test(`${width}px: no message is cut off with any panel open`, async ({ page }) => {
      await open(page, width)
      // Opening a conversation must show the conversation, not a panel on top of it.
      await expect(page.locator('[data-testid="contact-info-slot"][data-overlay="true"]')).toHaveCount(0)
      for (const panel of PANELS) {
        // The row may switch to one pane at a time; then the conversation is what the panel replaces.
        await toggle(page, '#notes-button', panel.notes)
        if (await page.locator('.chat-background').isVisible()) await toggle(page, '#info-button', panel.info)
        await page.waitForTimeout(350)
        if (await page.locator('[data-testid="contact-info-slot"][data-overlay="true"]').count()) {
          // No room for both: the panel covers the conversation whole, never just its right-hand messages.
          const sheet = (await page.locator('[data-testid="contact-info-slot"]').boundingBox())!
          const area = (await page.locator('.chat-background').boundingBox())!
          expect(sheet.x, `${width}px, ${panel.name}: sheet covers from the left`).toBeLessThanOrEqual(area.x + 1)
          expect(sheet.x + sheet.width, `${width}px, ${panel.name}: sheet covers to the right`).toBeGreaterThanOrEqual(area.x + area.width - 1)
          await page.locator('#info-button').click()
        }
        if (await page.locator('.chat-background').isVisible()) {
          expect(await overflowing(page), `${width}px, ${panel.name}`).toEqual([])
        } else {
          const box = (await page.locator('#notes-panel, [data-testid="contact-info-slot"] > div').first().boundingBox())!
          expect(box.width, `${width}px, ${panel.name}: the panel takes the pane`).toBeGreaterThan(400)
          await page.locator('#notes-panel button, [data-testid="contact-info-slot"] button').first().click()
          await expect(page.locator('.chat-background')).toBeVisible()
        }
      }
    })
  }

  for (const width of [320, 360, 390, 430, 768]) {
    test(`${width}px: one pane at a time, nothing cut off`, async ({ page }) => {
      await open(page, width)
      const conversation = page.locator('.chat-background')
      expect(await overflowing(page), `${width}px conversation`).toEqual([])

      await page.locator('#notes-button').click()
      await expect(conversation).toBeHidden()
      const notes = (await page.locator('#notes-panel').boundingBox())!
      expect(notes.x + notes.width).toBeLessThanOrEqual(width + 1)
      expect(notes.width).toBeGreaterThan(width * 0.85)
      await page.locator('#notes-panel button').first().click()
      await expect(conversation).toBeVisible()

      await page.locator('#info-button').click()
      await expect(conversation).toBeHidden()
      const info = (await page.locator('[data-testid="contact-info-slot"] > div').boundingBox())!
      expect(info.x + info.width).toBeLessThanOrEqual(width + 1)
      expect(info.width).toBeGreaterThan(width * 0.85)
      await page.locator('[data-testid="contact-info-slot"] button').first().click()
      await expect(conversation).toBeVisible()
      expect(await overflowing(page), `${width}px back in the conversation`).toEqual([])
    })
  }
})
