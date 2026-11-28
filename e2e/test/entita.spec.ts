import { test, expect } from '@playwright/test';

// #62: creare un'Entità dal Backend. Lo Slug lo genera Gerbillo (c'è già dighe/verzasca nei
// dati di test), le aree le propone Nominatim finto (e2e/media-finto.mjs), e Annulla la toglie.
test('crea un\'Entità e la annulla', async ({ page }) => {
  await page.goto('admin/entita/?senza-pagina=1');
  await expect(page.getByRole('link', { name: 'Verzasca' })).toBeVisible();
  await page.getByText('Crea un\'Entità').click();
  await page.getByLabel('Tipo').selectOption('dighe');
  await page.getByLabel('Nome').fill('Verzasca');
  await page.locator('#geolocation\\.coords').fill('46.17, 9.87');
  await page.getByRole('button', { name: 'Crea' }).click();
  await expect(page).toHaveURL(/admin\/entita\/dighe\/verzasca-2$/);
  await expect(page.getByLabel('Regione')).toHaveValue('Lombardia');
  await expect(page.getByLabel('Provincia')).toHaveValue('Sondrio');
  await expect(page.getByText('Nominatim').first()).toBeVisible();

  await page.goto('admin/operazioni');
  page.once('dialog', (d) => d.accept());
  await page.locator('article', { hasText: 'dighe/verzasca-2' }).first().getByRole('button', { name: 'Annulla' }).click();
  await expect(page.locator('article', { hasText: 'dighe/verzasca-2' }).first()).toContainText('Annullata');
  const r = await page.request.get('admin/entita/dighe/verzasca-2');
  expect(r.status()).toBe(404);
});
