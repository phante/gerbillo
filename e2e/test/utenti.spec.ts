import { test, expect, Page } from '@playwright/test';
import { readFileSync } from 'node:fs';
import { statoAccesso } from '../accesso';

// #66: nell'anteprima, dopo il link di accesso (#141), si sceglie con chi entrare.
const soloAccesso = JSON.parse(readFileSync(statoAccesso, 'utf8'));
soloAccesso.cookies = soloAccesso.cookies.filter((c: { name: string }) => c.name === 'gerbillo_accesso');
test.use({ storageState: soloAccesso });

test.describe('Link di accesso', () => {
  test.use({ storageState: { cookies: [], origins: [] } });

  test('senza link non si entra', async ({ page }) => {
    const r = await page.goto('admin/');
    expect(r!.status()).toBe(401);
    await expect(page.getByRole('heading', { name: 'Entra in Gerbillo' })).toBeVisible();
  });

  test('il link apre la scelta e l\'URL non contiene il token', async ({ page }) => {
    await page.goto(process.env.E2E_LINK!);
    await expect(page.getByRole('heading', { name: 'Con chi entri?' })).toBeVisible();
    expect(page.url()).not.toContain('t=');
  });
});

async function entra(page: Page, chi: string) {
  await page.goto('admin/');
  await page.getByRole('button', { name: chi, exact: true }).click();
}

test.describe('Scelta dell\'utente', () => {
  test('il Moderatore entra nel Backend, ma non ha le azioni dell\'amministratore', async ({ page }) => {
    await entra(page, 'Moderatore');
    await expect(page.locator('.utente')).toHaveText('moderatore');
    await expect(page.getByRole('button', { name: 'Ricalcola' })).toBeHidden();
  });

  test('l\'amministratore ha anche le azioni sull\'intera Gallery', async ({ page }) => {
    await entra(page, 'Amministratore');
    await expect(page.locator('.utente')).toHaveText('admin');
    await expect(page.getByRole('button', { name: 'Ricalcola' })).toBeVisible();
  });

  for (const [chi, gruppo] of [['Utente senza coda', 'Gallery unlimited'], ['Utente nuovo', 'Utenti del forum']]) {
    test(`${chi} non entra nel Backend`, async ({ page }) => {
      await page.goto('admin/');
      const risposta = page.waitForResponse(r => r.request().method() === 'GET' && r.url().includes('admin/'));
      await page.getByRole('button', { name: chi, exact: true }).click();
      expect((await risposta).status()).toBe(403);
      await expect(page.getByText(gruppo)).toBeVisible();
    });
  }

  test('uscendo si sceglie di nuovo', async ({ page }) => {
    await entra(page, 'Utente nuovo');
    await page.getByRole('link', { name: 'Esci' }).click();
    await expect(page).toHaveURL(/\/gerbillo\/$/); // si torna alla home della Gallery
    await entra(page, 'Moderatore');
    await expect(page.locator('.utente')).toHaveText('moderatore');
  });

  test('la scelta torna alla pagina richiesta', async ({ page }) => {
    await page.goto('admin/foto/8');
    await page.getByRole('button', { name: 'Moderatore', exact: true }).click();
    await expect(page.getByRole('heading', { name: 'Foto 8' })).toBeVisible();
  });
});
