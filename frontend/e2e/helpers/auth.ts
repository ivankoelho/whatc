import { Page } from '@playwright/test'

export interface TestUser {
  email: string
  password: string
  role: 'admin' | 'manager' | 'agent'
}

// Test users - these should match seeded data in test database
export const TEST_USERS = {
  admin: {
    email: 'admin@test.com',
    password: 'password',
    role: 'admin' as const,
  },
  manager: {
    email: 'manager@test.com',
    password: 'password',
    role: 'manager' as const,
  },
  agent: {
    email: 'agent@test.com',
    password: 'password',
    role: 'agent' as const,
  },
}

export async function login(page: Page, user: TestUser) {
  // Clear any existing session to ensure the router doesn't intercept the /login
  // navigation and redirect us away if the browser already has an active session.
  try {
    await page.evaluate(() => window.localStorage.clear())
  } catch {
    // Ignore if on about:blank
  }
  // Leave the old page before its cookies go: a request it still had in flight would get a
  // 401 and send the browser to /login on its own, aborting the goto below.
  await page.goto('about:blank')
  await page.context().clearCookies()

  // Use domcontentloaded: vite dev server keeps the browser 'load' event pending
  // due to HMR websocket + async chunk loading, which makes the default wait hang.
  await page.goto('/login', { waitUntil: 'domcontentloaded' })
  await page.locator('input[name="email"], input[type="email"]').fill(user.email)
  await page.locator('input[name="password"], input[type="password"]').fill(user.password)
  await page.locator('button[type="submit"]').click()
  // Wait for redirect away from login page (could be dashboard, chat, analytics, etc.)
  await page.waitForURL((url) => !url.pathname.includes('/login'), { timeout: 10000 })
}

export async function loginAsAdmin(page: Page) {
  await login(page, TEST_USERS.admin)
}

export async function loginAsManager(page: Page) {
  await login(page, TEST_USERS.manager)
}

export async function loginAsAgent(page: Page) {
  await login(page, TEST_USERS.agent)
}

export async function logout(page: Page) {
  // Sidebar starts collapsed by default (AppLayout.vue), which hides the
  // user's name/email text (v-if="!collapsed") -- a testid survives that,
  // text-content matching doesn't.
  await page.getByTestId('user-menu-trigger').click()
  // Click logout in popover
  await page.getByRole('button', { name: /Log out/i }).click()
  // Wait for redirect to login
  await page.waitForURL(/\/login/)
}

export async function isLoggedIn(page: Page): Promise<boolean> {
  // Check if we're on a protected page (not login/register)
  const url = page.url()
  return !url.includes('/login') && !url.includes('/register')
}
