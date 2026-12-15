import { test, expect, request as playwrightRequest, type Page } from '@playwright/test'
import { Client } from 'pg'
import { loginAsAdmin, ApiHelper, TEST_USERS } from '../../helpers'
import { createTestScope } from '../../framework'

/**
 * Concluding a conversation asks first and can send the customer a closing message; the timeline then shows
 * "concluded by X" (and "reopened by X") markers, like the date separators.
 *
 * The test WhatsApp account has a fake token: the closing message is persisted and then marked failed, which is
 * enough here (what is under test is that it was sent with the text the agent confirmed).
 */

const DB_URL = process.env.TEST_DATABASE_URL || 'postgres://whatomate:whatomate@127.0.0.1:5432/whatomate'

async function sql(text: string, params: unknown[] = []): Promise<Record<string, unknown>[]> {
  const client = new Client({ connectionString: DB_URL })
  await client.connect()
  try {
    return (await client.query(text, params)).rows
  } finally {
    await client.end()
  }
}

const scope = createTestScope('chat-conclude')

test.describe('Chat attendance: concluding and opening a protocol', () => {
  test.describe.configure({ mode: 'serial' })
  test.setTimeout(60_000)

  let contactId: string
  let api: ApiHelper

  // In progress, owned by the test admin, with the 24h window open or closed.
  async function prepare(windowOpen: boolean) {
    await sql(
      `UPDATE contacts SET contact_status = 'in_progress', last_inbound_at = NOW() - INTERVAL ${windowOpen ? "'1 hour'" : "'2 days'"},
         assigned_user_id = (SELECT u.id FROM users u WHERE u.email = $2 AND u.organization_id = contacts.organization_id LIMIT 1)
       WHERE id = $1`,
      [contactId, TEST_USERS.admin.email],
    )
  }

  async function open(page: Page) {
    await loginAsAdmin(page)
    await page.goto(`/chat/${contactId}`)
    await page.locator('#notes-button').waitFor({ state: 'visible' })
  }

  const status = async () => (await sql('SELECT contact_status FROM contacts WHERE id = $1', [contactId]))[0]!.contact_status

  test.beforeAll(async () => {
    const ctx = await playwrightRequest.newContext()
    api = new ApiHelper(ctx)
    await api.loginAsAdmin()
    const contact = await api.createContact(scope.phone(), scope.name('contact'))
    contactId = contact.id
    const accounts = await api.getWhatsAppAccounts().catch(() => [] as { name: string }[])
    const accountName = accounts.length > 0
      ? accounts[0]!.name
      : (await api.createWhatsAppAccount({
          name: scope.name('acc').toLowerCase().replace(/\s/g, '-'),
          phone_id: `phone-${Date.now()}`,
          business_id: `biz-${Date.now()}`,
          access_token: 'test-token-conclude',
        })).name
    await sql(`UPDATE contacts SET whats_app_account = $2 WHERE id = $1`, [contactId, accountName])
    await sql(
      `INSERT INTO messages (id, organization_id, whats_app_account, contact_id, direction, message_type, content, status, created_at, updated_at)
       SELECT gen_random_uuid(), organization_id, $2, id, 'incoming', 'text', 'Obrigado!', 'delivered', NOW() - INTERVAL '5 minutes', NOW()
       FROM contacts WHERE id = $1`,
      [contactId, accountName],
    )
  })

  test('asks first; sends the closing message the agent confirmed, then concludes and marks the timeline', async ({ page }) => {
    await prepare(true)
    await open(page)
    await page.getByRole('button', { name: 'Resolve conversation' }).click()

    const dialog = page.getByRole('dialog')
    await expect(dialog).toBeVisible()
    await expect(dialog.getByTestId('conclude-send-message')).toHaveAttribute('aria-checked', 'true')
    const text = dialog.getByTestId('conclude-message')
    await expect(text).toHaveValue(/Thank you for reaching out/)
    await text.fill('Atendimento encerrado, obrigado!')
    await dialog.getByTestId('conclude-confirm').click()

    await expect(dialog).toBeHidden()
    await expect.poll(status).toBe('resolved')
    const sent = (await api.getMessages(contactId)).filter((m: any) => m.direction === 'outgoing')
    expect(sent.map((m: any) => m.content?.body ?? m.content)).toContain('Atendimento encerrado, obrigado!')
    await expect(page.getByTestId('status-marker')).toContainText('Resolved by')
  })

  test('reopening needs no question and marks the timeline', async ({ page }) => {
    await sql(`UPDATE contacts SET contact_status = 'resolved' WHERE id = $1`, [contactId])
    await open(page)
    await page.getByRole('button', { name: 'Reopen conversation' }).click()
    await expect(page.getByRole('dialog')).toHaveCount(0)
    await expect.poll(status).toBe('in_progress')
    await expect(page.getByTestId('status-marker').filter({ hasText: 'Reopened by' })).toBeVisible()
  })

  test('with the 24h window closed it concludes without a message and says why', async ({ page }) => {
    await prepare(false)
    const before = (await api.getMessages(contactId)).length
    await open(page)
    await page.getByRole('button', { name: 'Resolve conversation' }).click()

    const dialog = page.getByRole('dialog')
    await expect(dialog.getByTestId('conclude-send-message')).toBeDisabled()
    await expect(dialog).toContainText('24h window is closed')
    await expect(dialog.getByTestId('conclude-message')).toHaveCount(0)
    await dialog.getByTestId('conclude-confirm').click()

    await expect.poll(status).toBe('resolved')
    expect((await api.getMessages(contactId)).length).toBe(before)
  })

  test('cancelling changes nothing', async ({ page }) => {
    await prepare(true)
    await open(page)
    await page.getByRole('button', { name: 'Resolve conversation' }).click()
    await page.getByRole('dialog').getByRole('button', { name: 'Cancel' }).click()
    await expect(page.getByRole('dialog')).toHaveCount(0)
    expect(await status()).toBe('in_progress')
  })

  test('"Open protocol" sits next to Message | Note and opens the protocol form for this contact', async ({ page }) => {
    await prepare(true)
    await open(page)
    await page.getByTestId('composer-open-protocol').click()
    const dialog = page.getByRole('dialog')
    await expect(dialog).toBeVisible()
    // The contact comes from the chat: the form does not ask for the phone again.
    await expect(dialog).toContainText(scope.name('contact'))
    // It is an action, not a composer mode: the composer stays in Message mode.
    await dialog.getByRole('button', { name: 'Cancel' }).click()
    await expect(dialog).toHaveCount(0)
    await expect(page.getByTestId('composer-mode-message')).toHaveAttribute('aria-pressed', 'true')
  })

  test('a protocol opened for the contact marks the conversation, with a link to it', async ({ page }) => {
    const res = await api.post('/api/occurrences', { contact_id: contactId, title: scope.name('protocol') })
    expect(res.ok(), await res.text()).toBe(true)
    const occ = (await res.json()).data
    await open(page)
    const marker = page.getByTestId('status-marker').filter({ hasText: `Protocol ${occ.protocol_number} opened` })
    await expect(marker).toBeVisible()
    await marker.getByRole('link').click()
    await expect(page).toHaveURL(new RegExp(`/crm/occurrences/${occ.id}`))
  })
})
