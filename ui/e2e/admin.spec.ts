import { expect, test } from '@playwright/test'
import { OWNER_PASSWORD } from './accounts'
import { seasons, tabs } from './helpers'

// The owner, signed in with the password: all of unified.

test('the library shows every tab and what is in it', async ({ page }) => {
  await page.goto('./')
  for (const name of ['Library', 'Discover', 'Calendar', 'Activity', 'Settings']) {
    await expect(tabs(page).getByRole('link', { name })).toBeVisible()
  }
  await expect(page.getByRole('heading', { name: 'Harbour Lights', level: 3 })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'The Lighthouse Keeper', level: 3 })).toBeVisible()
  await expect(page.getByText('4 of 8 episodes')).toBeVisible()
  // The owner has no Jellyfin account, so nothing is "for" them.
  await expect(page.getByRole('heading', { name: 'For you' })).toHaveCount(0)
  // And the machinery is there to see.
  await expect(page.getByRole('link', { name: 'Import files already on disk' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Search now' })).toBeVisible()
  await expect(page.getByRole('link', { name: /^Torrent traffic uses lo/ })).toBeVisible()
})

test('a show opens with its seasons, and what state each episode is in', async ({ page }) => {
  await page.goto('./')
  await page.getByRole('link', { name: 'Harbour Lights' }).click()
  await expect(page.getByRole('heading', { name: 'Harbour Lights', level: 1 })).toBeVisible()
  await expect(page.getByText('3 seasons, 8 episodes')).toBeVisible()

  // Opens on the latest season with anything wanted.
  await expect(page.getByRole('button', { name: 'Season 2', exact: true })).toHaveAttribute('aria-pressed', 'true')
  const salt = seasons(page).getByRole('listitem').filter({ hasText: 'Salt' })
  await expect(salt).toContainText('S02E02')
  await expect(salt).toContainText('Wanted')
  await expect(salt.getByRole('button', { name: 'Stop wanting' })).toBeVisible()
  await expect(seasons(page).getByRole('listitem').filter({ hasText: 'Return of the Fleet' })).toContainText('In library')

  await page.getByRole('button', { name: 'Season 1', exact: true }).click()
  await expect(seasons(page).getByRole('heading', { name: 'Season 1' })).toBeVisible()
  await expect(seasons(page).getByText('All 3 episodes in your library')).toBeVisible()

  await page.getByRole('button', { name: 'Season 3', exact: true }).click()
  await expect(seasons(page).getByText('0 of 2 episodes in library')).toBeVisible()
  await expect(seasons(page).getByRole('listitem').filter({ hasText: 'New Moorings' })).toContainText('Not wanted')
  await expect(seasons(page).getByRole('button', { name: 'Download whole season' })).toBeVisible()

  // Admins may take things out and look for releases by hand.
  await expect(page.getByRole('button', { name: 'Remove…' })).toBeVisible()
  await expect(seasons(page).getByRole('link', { name: 'Season releases' })).toBeVisible()
})

test('a movie page says where its file is', async ({ page }) => {
  await page.goto('./')
  await page.getByRole('link', { name: 'The Lighthouse Keeper' }).click()
  await expect(page.getByRole('heading', { name: 'The Lighthouse Keeper', level: 1 })).toBeVisible()
  await expect(page.getByText('In library')).toBeVisible()
  await expect(page.getByText('The Lighthouse Keeper (2019).mkv')).toBeVisible()
  await expect(page.getByRole('link', { name: 'Browse releases' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Remove…' })).toBeVisible()
})

test('the calendar lists the episodes still to air', async ({ page }) => {
  await page.goto('./')
  await tabs(page).getByRole('link', { name: 'Calendar' }).click()
  await expect(page.getByRole('heading', { name: 'Calendar', level: 1 })).toBeVisible()
  await expect(page.getByText('New Moorings')).toBeVisible()
  await expect(page.getByText('Storm Warning')).toBeVisible()
})

test('Activity has the machinery: blocklist and log', async ({ page }) => {
  await page.goto('./')
  await tabs(page).getByRole('link', { name: 'Activity' }).click()
  await expect(page.getByRole('heading', { name: 'Activity', level: 1 })).toBeVisible()
  const sections = page.getByRole('navigation', { name: 'Activity' })
  for (const name of ['Now', 'History', 'Blocklist', 'Log']) await expect(sections.getByRole('link', { name })).toBeVisible()
  await sections.getByRole('link', { name: 'Log' }).click()
  await expect(page.getByRole('list', { name: 'Log, newest first' })).toContainText('web UI at http://127.0.0.1')
})

test('Settings opens, with its sections', async ({ page }) => {
  await page.goto('./')
  await tabs(page).getByRole('link', { name: 'Settings' }).click()
  await expect(page.getByRole('heading', { name: 'Settings', level: 1 })).toBeVisible()
  const sections = page.getByRole('navigation', { name: 'Settings' })
  for (const name of ['Sources', 'Quality', 'Downloads', 'Jellyfin', 'Login', 'Storage', 'System']) {
    await expect(sections.getByRole('link', { name })).toBeVisible()
  }
  await expect(page.getByRole('heading', { name: 'Indexers' })).toBeVisible()
  await sections.getByRole('link', { name: 'Login' }).click()
  await expect(page).toHaveURL(/#\/settings\/login/)
})

test('Settings → Sources has the Prowlarr connection above the indexers', async ({ page }) => {
  await page.goto('./#/settings/sources')
  const prowlarr = page.getByRole('heading', { name: 'Prowlarr', level: 2 })
  await expect(prowlarr).toBeVisible()
  const indexers = page.getByRole('heading', { name: 'Indexers', level: 2 })
  await expect(indexers).toBeVisible()
  const [p, i] = await Promise.all([prowlarr.boundingBox(), indexers.boundingBox()])
  expect(p!.y).toBeLessThan(i!.y)
  await expect(page.getByLabel('Address')).toBeVisible()
  await expect(page.getByLabel('Prowlarr API key')).toBeVisible()
  // Nothing to test or sync until there is an address and a key, saved for the sync.
  const section = page.locator('section', { has: prowlarr })
  await expect(section.getByRole('button', { name: 'Test' })).toBeDisabled()
  await expect(section.getByRole('button', { name: 'Sync now' })).toBeDisabled()
  await section.getByLabel('Address').fill('http://127.0.0.1:1')
  await section.getByLabel('Prowlarr API key').fill('not-a-real-key')
  await expect(section.getByRole('button', { name: 'Test' })).toBeEnabled()
  // Nothing listens there, and the answer says so without showing the key.
  await section.getByRole('button', { name: 'Test' }).click()
  await expect(section.locator('.error-text')).toContainText('could not reach Prowlarr')
  await expect(section).not.toContainText('not-a-real-key')
})

test.describe('signing out', () => {
  // Its own sign-in, so that ending the session leaves the others' alone.
  test.use({ storageState: { cookies: [], origins: [] } })

  test('leads back to the sign-in page, and the app is closed again', async ({ page }) => {
    await page.goto('auth/password')
    await page.getByLabel('Password').fill(OWNER_PASSWORD)
    await page.getByRole('button', { name: 'Sign in' }).click()
    await page.getByRole('button', { name: /^Sign out/ }).click()
    // The server signs in with Jellyfin accounts, beside the password.
    await expect(page.getByRole('heading', { name: "Who's watching?" })).toBeVisible()
    await page.goto('./')
    await expect(page.getByRole('heading', { name: "Who's watching?" })).toBeVisible()
  })
})

// The releases page reads its answer a line at a time. No indexer is set up on
// the test server, so nothing is searched: the first test reads what it says,
// the second plays a search of the page's own making.

test('the releases page without indexers says so', async ({ page }) => {
  await page.goto('./#/releases?media=1')
  await expect(page.getByRole('heading', { name: 'No indexers are set up' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Add an indexer' })).toBeVisible()
})

test('the releases page shows each indexer, and asks a skipped one anyway', async ({ page }) => {
  const candidate = (title: string, indexer: string) => ({
    title, indexer, size: 4_000_000_000, seeders: 12, resolution: '1080p', source: 'WEB-DL', codec: 'x264', group: 'GRP',
    tags: [], link: `magnet:?xt=urn:btih:${'a'.repeat(40)}`,
  })
  const lines = (...events: object[]) => events.map((e) => JSON.stringify(e)).join('\n') + '\n'
  const asked: string[] = []
  await page.route('**/api/releases?*', async (route) => {
    const url = new URL(route.request().url())
    asked.push(url.searchParams.getAll('anyway').join(','))
    const lime = url.searchParams.has('anyway')
    const found = [candidate('Film.2020.1080p.WEB-DL.x264-GRP', 'Knaben')]
    const all = lime ? [...found, candidate('Film.2020.2160p.WEB-DL.x265-GRP', 'Lime')] : found
    await route.fulfill({
      contentType: 'application/x-ndjson',
      body: lines(
        {
          event: 'start', query: 'Film 2020', candidates: [],
          indexers: [
            { name: 'Knaben', state: 'searching', millis: 0, count: 0 },
            lime
              ? { name: 'Lime', state: 'searching', millis: 0, count: 0 }
              : { name: 'Lime', state: 'skipped', error: 'no answer within 20s', until: '2026-12-17T15:40:00', millis: 0, count: 0 },
          ],
        },
        { event: 'indexer', indexer: { name: 'Knaben', state: 'answered', millis: 160, count: 1 }, candidates: found },
        ...(lime ? [{ event: 'indexer', indexer: { name: 'Lime', state: 'answered', millis: 2400, count: 1 }, candidates: all }] : []),
        { event: 'end', candidates: all },
      ),
    })
  })

  await page.goto('./#/releases?media=1')
  const knaben = page.getByRole('listitem').filter({ hasText: 'Knaben' })
  await expect(knaben).toContainText('160 ms · 1 release')
  const lime = page.getByRole('listitem').filter({ hasText: 'Lime' })
  await expect(lime).toContainText('Skipped: no answer within 20s; asked again from 15:40')
  await expect(page.getByRole('row').filter({ hasText: 'Film.2020.1080p.WEB-DL.x264-GRP' })).toBeVisible()
  await expect(page.getByRole('row').filter({ hasText: '2160p' })).toHaveCount(0)

  await lime.getByRole('button', { name: 'Ask anyway' }).click()
  await expect(page.getByRole('row').filter({ hasText: 'Film.2020.2160p.WEB-DL.x265-GRP' })).toBeVisible()
  // All answered: the lines fold into one.
  await expect(page.getByText('Asked 2 indexers; the slowest took 2.4 s.')).toBeVisible()
  expect(asked).toEqual(['', 'Lime'])
})
