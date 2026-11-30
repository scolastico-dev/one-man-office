// The Memories section against a real omo: the mode and the limits are saved,
// memories stored through the API show up in the list at once (memory.added)
// and the project filter and the search narrow it.
import type { Page } from '@playwright/test'
import { openBoard } from './support/board'
import { expect, test } from './support/omo'
import { expectSettingsReady } from './support/settings'

const titles = (page: Page) => page.locator('[data-memory] [data-memory-title]')

test('sets the mode to omo, then finds stored memories with the project filter and the search', async ({ page, omo }) => {
  await openBoard(page, omo)
  await page.goto(omo.url('/settings/memories'))
  await expectSettingsReady(page, 'memories')
  await expect(page.locator('[data-memory-list]')).toHaveCount(0)

  await page.locator('[data-memory-mode="omo"]').check()
  await page.getByRole('button', { name: 'Save', exact: true }).click()
  await expect(page.locator('[data-save-state]')).toHaveText('Saved')
  await expect(page.locator('[data-memory-list]')).toBeVisible()
  await expect(page.locator('[data-memory-list]')).toContainText('No memories stored yet')

  await omo.api('POST', '/api/memories', { title: 'Build command', body: 'Run make check before a hand-in.', global: true })
  await omo.api('POST', '/api/memories', { title: 'Repository layout', body: 'The server lives in internal and the board in web.', projects: [omo.project] })
  await expect(titles(page)).toHaveText(['Repository layout', 'Build command'])
  await expect(page.locator('[data-memory-counts]')).toContainText('Global: 1 of 20')

  await page.locator('[data-memory-project] button').click()
  await page.getByRole('option', { name: /Global memories/ }).click()
  await expect(titles(page)).toHaveText(['Build command'])
  await page.locator('[data-memory-project] button').click()
  await page.getByRole('option', { name: new RegExp(omo.project.split('/').pop()!, 'i') }).first().click()
  await expect(titles(page)).toHaveText(['Repository layout'])
  await page.locator('[data-memory-project] button').click()
  await page.getByRole('option', { name: /All projects/ }).click()

  await page.locator('[data-memory-search]').fill('hand-in')
  await expect(titles(page)).toHaveText(['Build command'])
  await page.locator('[data-memory-search]').fill('')
  await page.locator('[data-memory]').first().locator('[data-memory-toggle]').click()
  await expect(page.locator('[data-memory-body]')).toContainText('The server lives in internal')
})
