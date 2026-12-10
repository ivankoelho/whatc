import { test, expect, request as playwrightRequest, type Locator, type Page } from '@playwright/test'
import { randomInt } from 'node:crypto'
import { Client } from 'pg'
import { loginAsAdmin, ApiHelper } from '../../helpers'
import { createTestScope } from '../../framework'

// Two of these tests (drag-block, loss-reason) need a real SalesOpportunity
// in a specific stage assigned to the logged-in test admin. There is no
// creation endpoint for this scenario — opportunities are only created by
// the chatbot flow (Task 5) — so we seed directly via SQL, mirroring
// queue-pickup.spec.ts's execSQL pattern for the same "no REST endpoint
// exists for this fixture" situation.
const scope = createTestScope('sales-funnel')

const DB_URL = process.env.TEST_DATABASE_URL || 'postgres://whatomate:whatomate@127.0.0.1:5432/whatomate'

async function execSQL(sql: string): Promise<Record<string, unknown>[]> {
  const client = new Client({ connectionString: DB_URL })
  await client.connect()
  try {
    const result = await client.query(sql)
    return result.rows as Record<string, unknown>[]
  } finally {
    await client.end()
  }
}

// Older shape OPP-YYYYMMDD-NNNNNN (new ones end in 4 random digits); still a
// valid stored number (size:20). Doesn't need to go through the real generator —
// any unique string in that shape is fine for a test fixture.
function randomOpportunityNumber(): string {
  const now = new Date()
  const day = `${now.getFullYear()}${String(now.getMonth() + 1).padStart(2, '0')}${String(now.getDate()).padStart(2, '0')}`
  const seq = randomInt(0, 999_999).toString().padStart(6, '0')
  return `OPP-${day}-${seq}`
}

async function seedOpportunity(params: {
  orgId: string
  contactId: string
  assignedUserId: string
  stage: 'abrir_orcamento' | 'direcionada'
  direcionamento?: 'visita' | 'whatsapp'
}): Promise<{ id: string; opportunityNumber: string }> {
  const opportunityNumber = randomOpportunityNumber()
  const direcionamentoValue = params.direcionamento ? `'${params.direcionamento}'` : 'NULL'
  const rows = await execSQL(`
    INSERT INTO sales_opportunities (
      id, organization_id, opportunity_number, contact_id, assigned_user_id,
      stage, status, direcionamento, stage_changed_at, opened_at, created_at, updated_at
    )
    VALUES (
      gen_random_uuid(), '${params.orgId}', '${opportunityNumber}', '${params.contactId}', '${params.assignedUserId}',
      '${params.stage}', 'aberta', ${direcionamentoValue}, NOW(), NOW(), NOW(), NOW()
    )
    RETURNING id::text AS id
  `)
  return { id: rows[0]!.id as string, opportunityNumber }
}

// Fresh request context: the beforeAll-bound `api` can't be reused inside
// test bodies (Playwright disposes the `request` fixture as soon as
// beforeAll returns). Mirrors queue-pickup.spec.ts's seedContactAndQueue.
async function createContactFresh(phone: string, name: string): Promise<{ id: string }> {
  const ctx = await playwrightRequest.newContext()
  const localApi = new ApiHelper(ctx)
  try {
    await localApi.loginAsAdmin()
    return await localApi.createContact(phone, name)
  } finally {
    await ctx.dispose()
  }
}

// Navigates to CRM › Negócios and waits for the board's column GETs, mirroring queue-pickup.spec.ts's
// gotoTransfersAndWaitLoad — networkidle alone races against the board's lazy-loaded data fetch.
async function gotoDealsAndWaitLoad(page: Page): Promise<void> {
  const listLoaded = page.waitForResponse(
    r => r.url().includes('/sales-opportunities?') && r.request().method() === 'GET' && r.ok(),
    { timeout: 15_000 },
  )
  await page.goto('/crm/deals')
  await listLoaded
}

// The CRM stage that stands for an old funnel stage in the admin's organization (the default pipeline).
async function stageIdFor(orgId: string, legacyKey: string): Promise<string> {
  const rows = await execSQL(
    `SELECT id::text AS id FROM crm_stages WHERE organization_id = '${orgId}' AND legacy_key = '${legacyKey}' AND deleted_at IS NULL LIMIT 1`,
  )
  return rows[0]!.id as string
}

// A native drag the way Sortable needs it: press, a few small moves to start, then a gradual path to the target.
// A real browser keeps firing dragover while the pointer rests on the target; Playwright fires it only on a mouse
// move. So the drag waits for Sortable's ghost to exist, and over the target it nudges the pointer until the ghost
// sits there: on a busy machine the first dragover can arrive before Sortable is ready and nothing else would follow.
async function dragCard(page: Page, card: Locator, target: Locator): Promise<void> {
  const a = (await card.boundingBox())!
  await page.mouse.move(a.x + a.width / 2, a.y + 20)
  await page.mouse.down()
  await page.mouse.move(a.x + a.width / 2 + 10, a.y + 40, { steps: 5 })
  await expect(page.locator('.sortable-ghost')).toHaveCount(1)
  const b = (await target.boundingBox())!
  await page.mouse.move(b.x + b.width / 2, b.y + 40, { steps: 25 })
  let nudge = 0
  await expect(async () => {
    await page.mouse.move(b.x + b.width / 2 + (nudge++ % 2) * 2, b.y + 40)
    await expect(target.locator('.sortable-ghost')).toHaveCount(1, { timeout: 250 })
  }).toPass({ timeout: 5000 })
  await page.mouse.up()
}

// The Central de Vendas was retired into CRM › Painel and Negócios (consolidation T9); these are its funnel checks
// on the screen that replaced it.
test.describe('CRM › Negócios (sales funnel)', () => {
  let api: ApiHelper
  let adminUserId: string
  let orgId: string

  test.beforeAll(async ({ request }) => {
    api = new ApiHelper(request)
    await api.loginAsAdmin()

    const rows = await execSQL(
      `SELECT u.id::text AS id, uo.organization_id::text AS org FROM users u
       JOIN user_organizations uo ON uo.user_id = u.id AND uo.is_default = true
       WHERE u.email = 'admin@test.com' LIMIT 1`,
    )
    adminUserId = rows[0]!.id as string
    orgId = rows[0]!.org as string
  })

  test('the board renders a column for each stage of the default pipeline', async ({ page }) => {
    await loginAsAdmin(page)
    await gotoDealsAndWaitLoad(page)

    for (const key of ['potencial', 'abrir_orcamento', 'direcionada']) {
      await expect(page.locator(`[data-stage-id="${await stageIdFor(orgId, key)}"]`)).toBeVisible()
    }
  })

  test('dragging into Direcionada without direcionamento is blocked', async ({ page }) => {
    const contactName = scope.name('drag-block')
    const contact = await createContactFresh(scope.phone(), contactName)
    await seedOpportunity({
      orgId,
      contactId: contact.id,
      assignedUserId: adminUserId,
      stage: 'abrir_orcamento',
    })
    const source = page.locator(`[data-stage-id="${await stageIdFor(orgId, 'abrir_orcamento')}"]`)
    const direcionada = page.locator(`[data-stage-id="${await stageIdFor(orgId, 'direcionada')}"]`)

    await loginAsAdmin(page)
    await gotoDealsAndWaitLoad(page)

    // The server's direcionamento guard must reject the move: a toast, the card back in its stage, never in
    // Direcionada.
    const card = source.locator('[data-board-card]').filter({ hasText: contactName })
    await expect(card).toBeVisible({ timeout: 10_000 })
    await dragCard(page, card, direcionada.locator('[data-testid="stage-dropzone"]'))

    await expect(page.locator('[data-sonner-toast]')).toBeVisible({ timeout: 5000 })
    await expect(source.locator('[data-board-card]').filter({ hasText: contactName })).toBeVisible()
    await expect(direcionada.locator('[data-board-card]').filter({ hasText: contactName })).toHaveCount(0)
  })

  test('marking lost requires a loss reason', async ({ page }) => {
    const contactName = scope.name('loss-reason')
    const contact = await createContactFresh(scope.phone(), contactName)
    await seedOpportunity({
      orgId,
      contactId: contact.id,
      assignedUserId: adminUserId,
      stage: 'direcionada',
      direcionamento: 'whatsapp',
    })
    const direcionada = page.locator(`[data-stage-id="${await stageIdFor(orgId, 'direcionada')}"]`)

    await loginAsAdmin(page)
    await gotoDealsAndWaitLoad(page)

    // The compact card has no buttons: it opens a popup, whose "lose" action exists for a deal in a stage that
    // closes deals (Direcionada).
    const card = direcionada.locator('[data-board-card]').filter({ hasText: contactName })
    await expect(card).toBeVisible({ timeout: 10_000 })

    await card.click()
    const loseButton = page.locator('[data-testid="dialog-lose"]')
    await expect(loseButton).toBeVisible()
    await loseButton.click()
    await expect(loseButton).toHaveCount(0) // the popup hands over to the loss dialog and closes

    const dialog = page.getByRole('dialog')
    await expect(dialog).toBeVisible()
    // The e2e users run the UI in English ("Mark as lost"); match either locale.
    const submit = dialog.getByRole('button', { name: /marcar como perdida|mark as lost/i })
    await expect(submit).toBeDisabled()
  })

  // Old Central de Vendas links keep working: the dashboard goes to the Painel, a deal link opens the deal in Negócios.
  test('old Central de Vendas links land on the Painel and on the deal in Negócios', async ({ page }) => {
    const contactName = scope.name('old-link')
    const contact = await createContactFresh(scope.phone(), contactName)
    const opp = await seedOpportunity({
      orgId,
      contactId: contact.id,
      assignedUserId: adminUserId,
      stage: 'abrir_orcamento',
    })

    await loginAsAdmin(page)
    await page.goto('/sales/dashboard')
    await expect(page).toHaveURL(/\/crm\/painel/)

    await page.goto(`/sales/operation?tab=list&opportunity=${opp.id}`)
    await expect(page).toHaveURL(/\/crm\/deals\?.*view=list/)
    await expect(page.getByRole('dialog')).toContainText(opp.opportunityNumber, { timeout: 10_000 })
  })
})
