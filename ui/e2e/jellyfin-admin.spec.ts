import { expect, test } from '@playwright/test'
import { tabs } from './helpers'

// Alice, a Jellyfin admin: the owner's tabs, and For you besides, since
// what she asks for is hers.

test('has every tab, and For you', async ({ page }) => {
  await page.goto('./')
  for (const name of ['Library', 'Discover', 'Calendar', 'Activity', 'Settings']) {
    await expect(tabs(page).getByRole('link', { name })).toBeVisible()
  }
  await expect(page.getByRole('heading', { name: 'For you', level: 2 })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Sign out alice' })).toBeVisible()
})

test('may open Settings', async ({ page }) => {
  await page.goto('./#/settings')
  await expect(page.getByRole('heading', { name: 'Settings', level: 1 })).toBeVisible()
  await expect(page.getByText("Only Jellyfin's admins can open it.")).toHaveCount(0)
})
