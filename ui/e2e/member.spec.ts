import { expect, test } from '@playwright/test'
import { seasons, tabs } from './helpers'

// Bob, a Jellyfin account that is not an admin: the library, For you,
// Discover, Calendar and Activity, and nothing of the machinery. The server
// holds the line (internal/server/roles_test.go); this checks what the page shows.

test('the library has For you, and no Settings tab', async ({ page }) => {
  await page.goto('./')
  for (const name of ['Library', 'Discover', 'Calendar', 'Activity']) {
    await expect(tabs(page).getByRole('link', { name })).toBeVisible()
  }
  await expect(tabs(page).getByRole('link', { name: /Settings/ })).toHaveCount(0)

  await expect(page.getByRole('heading', { name: 'For you', level: 2 })).toBeVisible()
  await expect(page.getByText('What you\'ve asked for.')).toBeVisible()
  // What the owner asked for is here for everyone to watch.
  await expect(page.getByRole('heading', { name: 'From everyone else' })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Harbour Lights', level: 3 })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'The Lighthouse Keeper', level: 3 })).toBeVisible()

  await expect(page.getByRole('button', { name: 'Search now' })).toHaveCount(0)
  await expect(page.getByRole('link', { name: 'Import files already on disk' })).toHaveCount(0)
  await expect(page.getByRole('heading', { name: 'Finish setting up' })).toHaveCount(0)
  await expect(page.getByText(/VPN/)).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Sign out bob' })).toBeVisible()
})

for (const section of ['settings', 'settings/sources', 'releases?media=1', 'scan']) {
  test(`#/${section} says it is for admins`, async ({ page }) => {
    await page.goto(`./#/${section}`)
    await expect(page.getByRole('heading', { name: 'This page is for whoever runs unified' })).toBeVisible()
    await expect(page.getByText("Only Jellyfin's admins can open it.")).toBeVisible()
    await expect(page.getByRole('heading', { name: 'Settings', level: 1 })).toHaveCount(0)
    await page.getByRole('link', { name: 'Go to the library' }).click()
    await expect(page.getByRole('heading', { name: 'For you', level: 2 })).toBeVisible()
  })
}

test("a show's page lets them ask for a season, and offers no machinery", async ({ page }) => {
  await page.goto('./')
  await page.getByRole('link', { name: 'Harbour Lights' }).click()
  await expect(page.getByRole('heading', { name: 'Harbour Lights', level: 1 })).toBeVisible()
  await expect(page.getByText('Someone else asked for it.')).toBeVisible()

  const wanted = seasons(page).getByRole('listitem').filter({ hasText: 'Salt' })
  await expect(wanted).toContainText('Wanted')
  // No indexers or releases in what members read of a search.
  await expect(wanted).toContainText('Not found yet; unified keeps looking.')
  await expect(page.getByText(/indexer/i)).toHaveCount(0)

  await page.getByRole('button', { name: 'Season 3', exact: true }).click()
  await expect(seasons(page).getByRole('button', { name: 'Ask for this season' })).toBeVisible()
  await expect(seasons(page).getByRole('listitem').filter({ hasText: 'New Moorings' })).toContainText('Not wanted')

  for (const name of ['Remove…', 'Browse releases', 'Download whole season', 'Download', 'Stop wanting']) {
    await expect(page.getByRole('button', { name, exact: true })).toHaveCount(0)
  }
  await expect(page.getByRole('link', { name: 'Season releases' })).toHaveCount(0)
})

test('a movie page does not say where its file is', async ({ page }) => {
  await page.goto('./')
  await page.getByRole('link', { name: 'The Lighthouse Keeper' }).click()
  await expect(page.getByRole('heading', { name: 'The Lighthouse Keeper', level: 1 })).toBeVisible()
  await expect(page.getByText('In library')).toBeVisible()
  await expect(page.getByText('Someone else asked for it, so it is here for you to watch too.')).toBeVisible()
  await expect(page.getByText('.mkv')).toHaveCount(0)
  await expect(page.getByRole('combobox', { name: 'Quality' })).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Remove…' })).toHaveCount(0)
})

test('Calendar and Discover open, in members\' words', async ({ page }) => {
  await page.goto('./')
  await tabs(page).getByRole('link', { name: 'Calendar' }).click()
  await expect(page.getByRole('heading', { name: 'Calendar', level: 1 })).toBeVisible()
  await expect(page.getByText('Storm Warning')).toBeVisible()

  await tabs(page).getByRole('link', { name: 'Discover' }).click()
  await expect(page.getByRole('heading', { name: 'Discover', level: 1 })).toBeVisible()
  await expect(page.getByRole('heading', { name: "Discover isn't set up yet" })).toBeVisible()
})

test('Activity has no blocklist or log', async ({ page }) => {
  await page.goto('./')
  await tabs(page).getByRole('link', { name: 'Activity' }).click()
  await expect(page.getByRole('heading', { name: 'Activity', level: 1 })).toBeVisible()
  const sections = page.getByRole('navigation', { name: 'Activity' })
  await expect(sections.getByRole('link', { name: 'Now' })).toBeVisible()
  await expect(sections.getByRole('link', { name: 'History' })).toBeVisible()
  await expect(sections.getByRole('link', { name: 'Blocklist' })).toHaveCount(0)
  await expect(sections.getByRole('link', { name: 'Log' })).toHaveCount(0)
})

test('the server refuses what the page does not offer', async ({ request }) => {
  expect((await request.get('api/settings')).status()).toBe(403)
  expect((await request.get('api/library')).status()).toBe(200)
})
