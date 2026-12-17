import type { Page } from '@playwright/test'

/** The tabs: along the top on a computer, at the bottom of the screen on a phone. */
export const tabs = (page: Page) => page.getByRole('navigation', { name: 'Sections' })

/** The episodes of the season open on a show's page. */
export const seasons = (page: Page) => page.getByRole('region', { name: 'Seasons and episodes' })
