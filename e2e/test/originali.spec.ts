import { test, expect } from '@playwright/test';
import { pronta } from './pronta';

// #186: senza store remoti la fascia lo dice all'admin, la pagina degli Originali elenca le copie
// locali di prova (testdata/originals) e «Cancella copia locale» si rifiuta: sono l'unico Originale.
test('copie locali senza store remoti', async ({ page }) => {
  await page.goto('admin/');
  const fascia = page.getByRole('complementary', { name: 'Avvisi sugli Originali' });
  await expect(fascia).toContainText('Store s3 non configurato');
  await fascia.getByRole('link', { name: 'Originali' }).click();
  await pronta(page);
  await expect(page.getByRole('link', { name: '0 copie remote (4)' })).toBeVisible();
  await page.getByRole('link', { name: '2 copie remote (0)' }).click();
  await expect(page.getByText('Nessuna Foto.')).toBeVisible();
  await page.getByRole('link', { name: /^Tutte/ }).click();
  const riga = page.locator('li', { has: page.getByRole('link', { name: '1000', exact: true }) });
  await expect(riga).toContainText('Nessuna copia remota');
  await riga.getByRole('checkbox').check();
  await page.getByRole('button', { name: 'Cancella copia locale' }).click();
  await expect(page.getByRole('alert')).toContainText("1000: nessuna copia remota, è l'unico Originale");
  await expect(page.getByRole('link', { name: '1000', exact: true })).toBeVisible();
  // Lo stesso dalla scheda della Foto.
  await page.goto('admin/foto/1000');
  await page.getByText('Informazioni tecniche').click();
  await page.getByRole('button', { name: 'Cancella copia locale' }).click();
  await expect(page.getByRole('alert')).toContainText("1000: nessuna copia remota");
});
