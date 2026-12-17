import { expect, test as setup } from '@playwright/test'
import { OWNER_PASSWORD } from './accounts'
import { accounts } from './fake-jellyfin'

// Signs in as each role, as a person would, and keeps the cookies for the
// specs of that role. These are also the sign-in tests.

const alice = accounts.find((a) => a.admin)!
const bob = accounts.find((a) => !a.admin)!

setup('the owner signs in with the password', async ({ page }) => {
  await page.goto('auth/password')
  await page.getByLabel('Password').fill('wrong password')
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByText('Wrong password.')).toBeVisible()

  await page.getByLabel('Password').fill(OWNER_PASSWORD)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByRole('navigation', { name: 'Sections' }).getByRole('link', { name: 'Settings' })).toBeVisible()
  await page.context().storageState({ path: 'e2e/.auth/admin.json' })
})

setup('a Jellyfin member signs in from the sign-in page', async ({ page }) => {
  await page.goto('signin/')
  await page.getByRole('button', { name: bob.name }).click()
  await page.getByLabel('Password').fill('not bob')
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByText(/did not accept the sign-in/)).toBeVisible()

  await page.getByLabel('Password').fill(bob.password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByRole('heading', { name: 'For you' })).toBeVisible()
  await page.context().storageState({ path: 'e2e/.auth/member.json' })
})

setup("a Jellyfin admin gets the owner's tabs", async ({ page }) => {
  await page.goto('signin/')
  await page.getByRole('button', { name: alice.name }).click()
  await page.getByLabel('Password').fill(alice.password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByRole('navigation', { name: 'Sections' }).getByRole('link', { name: 'Settings' })).toBeVisible()
  await page.context().storageState({ path: 'e2e/.auth/jellyfin-admin.json' })
})
