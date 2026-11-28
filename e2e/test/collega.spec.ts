import { test, expect } from '@playwright/test';

// #72: un'Entità della Gallery con il nome di una pagina del sito si collega a quella pagina.
test('collega un\'Entità alla pagina del sito', async ({ page }) => {
  await page.goto('admin/entita/');
  await page.getByText('Crea un\'Entità').click();
  await page.getByLabel('Tipo').selectOption('dighe');
  await page.getByLabel('Nome').fill('Pontesei');
  await page.getByRole('button', { name: 'Crea' }).click();
  await expect(page).toHaveURL(/admin\/entita\/dighe\/pontesei-2$/);
  await expect(page.getByText('Sul sito c\'è una pagina con un nome simile.')).toBeVisible();
  await page.getByRole('button', { name: 'Collega' }).first().click();
  await expect(page).toHaveURL(/admin\/entita\/dighe\/pontesei$/);
  const r = await page.request.get('admin/entita/dighe/pontesei-2');
  expect(r.status()).toBe(404);
});
