import { test, expect, type Page, type WebSocketRoute } from '@playwright/test'
import { ApiHelper, generateUniqueEmail, login, loginAsAdmin } from '../../helpers'

// The telephony provider is simulated (Verto over a routed WebSocket), but the media is real:
// its side of the WebRTC call is a second peer connection inside the page.
test.use({
  locale: 'en-US',
  launchOptions: { args: ['--use-fake-ui-for-media-stream', '--use-fake-device-for-media-stream'] },
})

class FakeProvider {
  sent: any[] = []
  private ws!: WebSocketRoute

  constructor(private page: Page) {}

  async install() {
    await this.page.routeWebSocket(/pbx\.e2e\.test/, (ws) => {
      this.ws = ws
      ws.onMessage((raw) => {
        const m = JSON.parse(String(raw))
        this.sent.push(m)
        if (m.method) ws.send(JSON.stringify({ jsonrpc: '2.0', id: m.id, result: { message: 'ok' } }))
      })
    })
  }

  push(method: string, params: object) {
    this.ws.send(JSON.stringify({ jsonrpc: '2.0', id: 9000, method, params }))
  }

  async waitFor(method: string) {
    await expect.poll(() => this.sent.some(m => m.method === method)).toBe(true)
    return this.sent.filter(m => m.method === method).at(-1).params
  }

  /** The provider's SDP: an answer to `offer`, or an offer of its own. */
  sdp(offer?: string): Promise<string> {
    return this.page.evaluate(async (remote) => {
      const pc = new RTCPeerConnection()
      ;(window as any).__provider = pc
      const ctx = new AudioContext()
      const out = ctx.createMediaStreamDestination()
      pc.addTrack(out.stream.getAudioTracks()[0], out.stream)
      if (remote) {
        await pc.setRemoteDescription({ type: 'offer', sdp: remote })
        await pc.setLocalDescription(await pc.createAnswer())
      } else {
        await pc.setLocalDescription(await pc.createOffer())
      }
      await new Promise<void>((resolve) => {
        const check = () => { if (pc.iceGatheringState === 'complete') resolve() }
        pc.onicegatheringstatechange = check
        check()
      })
      return pc.localDescription!.sdp
    }, offer)
  }

  acceptAnswer(sdp: string) {
    return this.page.evaluate(answer => (window as any).__provider.setRemoteDescription({ type: 'answer', sdp: answer }), sdp)
  }

  async expectConnected() {
    await expect.poll(() => this.page.evaluate(() => (window as any).__provider.connectionState)).toBe('connected')
  }
}

test.describe.serial('Softphone', () => {
  const name = `E2E Phone ${Date.now()}`
  const agent = { email: generateUniqueEmail('e2e-phone'), password: 'Password123!', role: 'agent' as const }
  const password = 'fake-extension-password'
  const extension = String(Date.now()).slice(-8)
  let userId = ''

  test.beforeAll(async ({ request }) => {
    const api = new ApiHelper(request)
    await api.loginAsAdmin()
    const roles = (await (await api.get('/api/roles')).json()).data.roles
    const role = roles.find((r: { name: string }) => r.name === 'agent')
    userId = (await api.createUser({ email: agent.email, password: agent.password, full_name: name, role_id: role.id })).id
  })

  test.afterAll(async ({ request }) => {
    const api = new ApiHelper(request)
    await api.loginAsAdmin()
    const list = (await (await api.get('/api/sip/extensions')).json()).data.extensions
    for (const e of list.filter((x: { user_id: string }) => x.user_id === userId)) await api.del(`/api/sip/extensions/${e.id}`)
    if (userId) await api.deleteUser(userId)
  })

  test('the administrator sets up the server once and the extension on the user', async ({ page }) => {
    await loginAsAdmin(page)
    await page.goto('/settings/integrations?tab=phone', { waitUntil: 'domcontentloaded' })
    await expect(page.locator('#sip-wss')).toBeEnabled()
    await page.locator('#sip-wss').fill('wss://pbx.e2e.test:8082')
    await page.locator('#sip-domain').fill('pbx.e2e.test')
    // Already set up when this runs again on the same database.
    if (await page.getByTestId('sip-server-save').isEnabled()) {
      await page.getByTestId('sip-server-save').click()
      await expect(page.getByText('Server saved')).toBeVisible()
    }

    await page.goto(`/settings/users/${userId}`, { waitUntil: 'domcontentloaded' })
    await page.locator('#ext-username').fill(extension)
    await page.locator('#ext-password').fill(password)
    const saved = page.waitForResponse(r => r.url().includes('/api/sip/extensions') && r.request().method() === 'POST')
    await page.getByTestId('extension-save').click()
    const body = await (await saved).text()
    expect(body).toContain(extension)
    expect(body).not.toContain(password)
    await expect(page.locator('#ext-password')).toHaveValue('')
    await page.goto('/settings/integrations?tab=phone', { waitUntil: 'domcontentloaded' })
    await expect(page.getByRole('row', { name: new RegExp(`${name}.*${extension}.*Active`) })).toBeVisible()
  })

  test('a user can be created with an extension', async ({ page }) => {
    await loginAsAdmin(page)
    await page.goto('/settings/users', { waitUntil: 'domcontentloaded' })
    await page.getByRole('button', { name: 'Add User', exact: false }).first().click()
    await page.locator('#full_name').fill(`${name} New`)
    await page.locator('#email').fill(generateUniqueEmail('e2e-phone-new'))
    await page.locator('#password').fill('Password123!')
    await page.getByRole('dialog').getByRole('combobox').click()
    await page.getByRole('option', { name: /^agent/i }).click()
    await page.locator('#sip_username').fill(`${extension}1`)
    await page.locator('#sip_password').fill(password)
    const response = page.waitForResponse(r => r.url().includes('/api/sip/extensions') && r.request().method() === 'POST')
    await page.getByRole('dialog').getByRole('button', { name: /create/i }).click()
    const { data } = await (await response).json()
    expect(data).toMatchObject({ username: `${extension}1`, has_password: true })
    const api = new ApiHelper(page.request)
    await api.loginAsAdmin()
    await api.del(`/api/sip/extensions/${data.id}`)
    await api.deleteUser(data.user_id)
  })

  test('the agent dials, talks and hangs up; the call is in the history', async ({ page }) => {
    const provider = new FakeProvider(page)
    await provider.install()
    await login(page, agent)
    await page.goto('/phone', { waitUntil: 'domcontentloaded' })
    await expect(page.getByTestId('softphone-status')).toContainText('Extension connected')

    await page.locator('#dialer-number').fill('73999990000')
    await page.getByRole('button', { name: 'Call', exact: true }).click()
    const { sdp, dialogParams } = await provider.waitFor('verto.invite')
    expect(dialogParams.destination_number).toBe('73999990000')
    const panel = page.getByTestId('softphone-panel')
    await expect(panel).toContainText('Dialing')
    provider.push('verto.answer', { callID: dialogParams.callID, sdp: await provider.sdp(sdp) })
    await expect(panel).toContainText('On a call')
    await provider.expectConnected()
    await panel.getByRole('button', { name: /mute/i }).click()
    await expect(panel.getByRole('button', { name: /unmute/i })).toHaveAttribute('aria-pressed', 'true')

    const ended = page.waitForResponse(r => /\/api\/sip\/calls\/[^/]+$/.test(r.url()) && r.request().postData()?.includes('completed') === true)
    await panel.getByRole('button', { name: /hang ?up|end/i }).click()
    await expect(panel).toBeHidden()
    expect((await provider.waitFor('verto.bye')).cause).toBe('NORMAL_CLEARING')
    expect((await (await ended).json()).data).toMatchObject({ status: 'completed', duration_known: true })
  })

  test('the agent receives a call on any page, and a second caller gets busy', async ({ page }) => {
    const provider = new FakeProvider(page)
    await provider.install()
    await login(page, agent)
    await provider.waitFor('login')
    const panel = page.getByTestId('softphone-panel')
    provider.push('verto.invite', { callID: 'in-1', sdp: await provider.sdp(), caller_id_number: '7333330000', caller_id_name: 'Bia' })
    await expect(panel).toContainText('Incoming call')
    await expect(panel).toContainText('Bia')
    await panel.getByRole('button', { name: 'Answer' }).click()
    await provider.acceptAnswer((await provider.waitFor('verto.answer')).sdp)
    await provider.expectConnected()
    await expect(panel).toContainText('On a call')

    provider.push('verto.invite', { callID: 'in-2', sdp: 'x', caller_id_number: '7333331111' })
    const busy = await provider.waitFor('verto.bye')
    expect([busy.cause, busy.dialogParams.callID]).toEqual(['USER_BUSY', 'in-2'])
    await expect(panel).toContainText('On a call')

    provider.push('verto.bye', { callID: 'in-1', cause: 'NORMAL_CLEARING' })
    await expect(panel).toBeHidden()
  })

  test('on a phone: the bottom bar opens the dial pad and a colleague of the unit is called', async ({ page, request }) => {
    const api = new ApiHelper(request)
    await api.loginAsAdmin()
    const roles = (await (await api.get('/api/roles')).json()).data.roles
    const role = roles.find((r: { name: string }) => r.name === 'agent').id
    const created = (await (await api.post('/api/units', { name: `E2E Unit ${Date.now()}`, is_active: true })).json()).data
    const unit = (created.unit ?? created).id
    const person = async (label: string, n: string) => {
      const u = await api.createUser({ email: generateUniqueEmail('e2e-phone-mate'), password: agent.password, full_name: `${name} ${label}`, role_id: role })
      const { data } = await (await api.post('/api/sip/extensions', { user_id: u.id, username: `${extension}${n}`, password, enabled: true })).json()
      return { id: u.id, ext: data.id }
    }
    const mates = [await person('Near', '2'), await person('Far', '3')]
    for (const id of [userId, mates[0].id]) await api.put(`/api/users/${id}`, { unit_id: unit })

    try {
      await page.setViewportSize({ width: 360, height: 640 })
      const provider = new FakeProvider(page)
      await provider.install()
      await login(page, agent)
      await page.getByRole('navigation', { name: 'Main navigation' }).getByRole('link', { name: 'Phone', exact: true }).click()
      await expect(page).toHaveURL(/\/phone$/)
      await expect(page.getByRole('button', { name: 'Call', exact: true })).toBeInViewport({ ratio: 1 })

      await page.getByRole('button', { name: 'Colleagues' }).click()
      const list = page.getByTestId('phone-contacts')
      await expect(list.getByRole('listitem')).toHaveCount(1)
      await list.getByRole('button', { name: 'Everyone' }).click()
      await expect(list.getByText(`${name} Far`)).toBeVisible()
      await list.getByPlaceholder('Search by name or extension').fill(`${extension}2`)
      await expect(list.getByRole('listitem')).toHaveCount(1)
      await list.getByRole('button', { name: `Call ${name} Near` }).click()
      const { dialogParams } = await provider.waitFor('verto.invite')
      expect(dialogParams.destination_number).toBe(`${extension}2`)
      const panel = page.getByTestId('softphone-panel')
      await expect(panel).toContainText(`${name} Near`)
      await expect(panel).toBeInViewport({ ratio: 1 })
      if (process.env.SWEEP_OUT) await page.screenshot({ path: `${process.env.SWEEP_OUT}/93.png` })
      await panel.getByRole('button', { name: /hang ?up|end/i }).click()
      await expect(panel).toBeHidden()
    } finally {
      await api.put(`/api/users/${userId}`, { unit_id: null })
      for (const m of mates) {
        await api.del(`/api/sip/extensions/${m.ext}`)
        await api.deleteUser(m.id)
      }
      await api.del(`/api/units/${unit}`)
    }
  })

  test('the history shows the calls as phone calls', async ({ page }) => {
    await loginAsAdmin(page)
    await page.goto('/calling/logs', { waitUntil: 'domcontentloaded' })
    await page.getByRole('combobox', { name: 'Filter by channel' }).click()
    await page.getByRole('option', { name: 'Phone' }).click()
    await expect(page.getByText('73999990000').first()).toBeVisible()
  })
})
