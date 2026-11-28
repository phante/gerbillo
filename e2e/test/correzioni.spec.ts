import { test, expect } from '@playwright/test';
import { readFileSync } from 'node:fs';
import { statoAccesso } from '../accesso';

// #45: un utente con la coda segnala una correzione dalla pagina pubblica; un Moderatore la
// approva dalla coda, e la Foto cambia.
test('Correzione in coda, approvata', async ({ browser, page, baseURL }) => {
  const accesso = JSON.parse(readFileSync(statoAccesso, 'utf8'));
  accesso.cookies = accesso.cookies.filter((c: { name: string }) => c.name === 'gerbillo_accesso');
  const ctx = await browser.newContext({ baseURL, storageState: accesso });
  const utente = await ctx.newPage();
  await utente.goto('f/10/');
  await utente.getByRole('link', { name: 'Segnala una correzione' }).click();
  await utente.getByRole('button', { name: 'Utente nuovo', exact: true }).click();
  await utente.getByLabel('Titolo').fill('Titolo corretto dall\'e2e');
  await utente.getByRole('button', { name: 'Invia la Correzione' }).click();
  await expect(utente.getByRole('status')).toContainText('in coda');
  await ctx.close();

  await page.goto('admin/correzioni/');
  const riquadro = page.locator('section', { hasText: 'Titolo corretto dall\'e2e' });
  await expect(riquadro).toContainText('Da nuovo');
  await riquadro.getByRole('button', { name: 'Approva i campi scelti' }).click();
  await expect(page.locator('section', { hasText: 'Titolo corretto dall\'e2e' })).toHaveCount(0);
  await page.goto('admin/foto/10');
  await expect(page.locator('#title')).toHaveValue('Titolo corretto dall\'e2e');
});
