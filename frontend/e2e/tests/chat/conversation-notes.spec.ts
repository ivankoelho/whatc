import { test, expect, request as playwrightRequest } from '@playwright/test'
import { Client } from 'pg'
import { loginAsAdmin } from '../../helpers'
import { ApiHelper } from '../../helpers/api'
import { ChatPage } from '../../pages'
import { createTestScope } from '../../framework'

/**
 * Internal notes live in the conversation: amber bubbles in the timeline, written from the composer's Note
 * mode, and a list in the header to read them all and jump to one. A note never goes to the customer.
 */

const DB_URL = process.env.TEST_DATABASE_URL || 'postgres://whatomate:whatomate@127.0.0.1:5432/whatomate'
const scope = createTestScope('conversation-notes')

async function withApi<T>(fn: (api: ApiHelper) => Promise<T>): Promise<T> {
  const ctx = await playwrightRequest.newContext()
  try {
    const api = new ApiHelper(ctx)
    await api.loginAsAdmin()
    return await fn(api)
  } finally {
    await ctx.dispose()
  }
}

test.describe('Conversation notes', () => {
  test.describe.configure({ mode: 'serial' }) // the tests share one contact
  test.setTimeout(60_000)
  let chatPage: ChatPage
  let contactId: string

  test.beforeAll(async () => {
    // A fresh contact: no message from the customer, so the 24h window is closed.
    contactId = await withApi(async (api) => (await api.createContact(scope.phone(), scope.name('notes'))).id)
  })

  test.beforeEach(async ({ page }) => {
    await withApi(async (api) => {
      for (const note of await api.listNotes(contactId)) await api.deleteNote(contactId, note.id)
    })
    await loginAsAdmin(page)
    chatPage = new ChatPage(page)
    await chatPage.goto(contactId)
  })

  test('a note written in Note mode shows in the conversation and is never sent', async () => {
    const content = `E2E note ${Date.now()}`
    await chatPage.writeNote(content)

    await expect(chatPage.noteBubble(content)).toBeVisible()
    await expect(chatPage.noteBubble(content)).toContainText('Internal note')
    // Back to Message, so the next text is not a note by accident.
    await expect(chatPage.messageModeButton).toHaveAttribute('aria-pressed', 'true')
    // Nothing went out as a message (the 24h window is closed, too).
    const messages = await withApi((api) => api.getMessages(contactId))
    expect(JSON.stringify(messages)).not.toContain(content)
    expect((await withApi((api) => api.listNotes(contactId))).map((n) => n.content)).toContain(content)
  })

  test('an empty note is not saved', async () => {
    await chatPage.noteModeButton.click()
    await chatPage.noteInput.fill('   ')
    await chatPage.noteInput.press('Enter')
    await chatPage.page.waitForTimeout(500)
    expect(await withApi((api) => api.listNotes(contactId))).toHaveLength(0)
  })

  test('the author edits and deletes a note from its bubble', async () => {
    const note = await withApi((api) => api.createNote(contactId, `Edit me ${Date.now()}`))
    await chatPage.goto(contactId)

    const updated = `Updated ${Date.now()}`
    await chatPage.editNote(note.content, updated)
    await chatPage.expectToast('Note updated')
    await expect(chatPage.noteBubble(updated)).toBeVisible()

    chatPage.page.once('dialog', (dialog) => dialog.accept())
    await chatPage.deleteNote(updated)
    await chatPage.expectToast('Note deleted')
    await expect(chatPage.noteBubble(updated)).toHaveCount(0)
  })

  test('the notes list shows each note in full, with a count on the button', async () => {
    const long = `Long note ${Date.now()} ` + 'detail '.repeat(80)
    await withApi((api) => api.createNote(contactId, long))
    await chatPage.goto(contactId)

    await expect(chatPage.notesBadge).toHaveText('1')
    await chatPage.openNotesList()
    await expect(chatPage.notesListItems).toHaveCount(1)
    await expect(chatPage.notesListItems.first()).toContainText(long.trim())
  })

  test('switching contact goes back to Message mode', async () => {
    const other = await withApi(async (api) => (await api.createContact(scope.phone(), scope.name('other'))).id)
    await chatPage.noteModeButton.click()
    await chatPage.goto(other)
    await expect(chatPage.messageModeButton).toHaveAttribute('aria-pressed', 'true')
  })

  test('"Show in conversation" loads older messages up to a note and highlights it', async () => {
    const note = await withApi((api) => api.createNote(contactId, `Old note ${Date.now()}`))
    // 80 messages from three days ago and the note in the middle of them: far beyond the first page.
    const db = new Client({ connectionString: DB_URL })
    await db.connect()
    try {
      await db.query(
        `INSERT INTO messages (id, organization_id, whats_app_account, contact_id, direction, message_type, content, status, created_at, updated_at)
         SELECT gen_random_uuid(), organization_id, 'test-account', id, CASE WHEN g % 2 = 0 THEN 'incoming' ELSE 'outgoing' END,
                'text', 'Old message ' || g, 'delivered', NOW() - interval '3 days' + g * interval '5 minutes', NOW()
         FROM contacts, generate_series(1, 80) g WHERE id = $1`,
        [contactId],
      )
      await db.query(`UPDATE conversation_notes SET created_at = NOW() - interval '3 days' + interval '52 minutes' WHERE id = $1`, [note.id])
    } finally {
      await db.end()
    }
    await chatPage.goto(contactId)
    await expect(chatPage.noteBubble(note.content)).toHaveCount(0) // its day is not loaded yet

    await chatPage.openNotesList()
    await chatPage.notesListItems.filter({ hasText: note.content }).getByRole('button', { name: 'Show in conversation' }).click()

    const bubble = chatPage.page.locator(`#note-${note.id}`)
    await expect(bubble).toBeInViewport({ timeout: 15_000 })
    await expect(bubble).toHaveClass(/highlight-message/)
  })
})
