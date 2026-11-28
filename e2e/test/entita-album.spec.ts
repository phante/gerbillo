import { test, expect } from '@playwright/test';

// #71: dall'elenco filtrato per album si crea un'Entità con le sue Foto, poi si rinomina.
test('crea un\'Entità dall\'album e la rinomina', async ({ page }) => {
  await page.goto('admin/foto/?a=491');
  await page.getByRole('link', { name: 'Crea un\'Entità da questo album' }).click();
  await expect(page).toHaveURL(/entita\/da-album\?a=491/);
  const nome = page.locator('[name="nome.491"]');
  await nome.fill('Album di prova e2e');
  await page.getByRole('button', { name: 'Crea' }).click();
  await expect(page).toHaveURL(/admin\/entita\/[a-z]+\/album-di-prova-e2e$/);

  await page.getByText('Rinomina o unisci').click();
  const slug = page.locator('#nuovo-slug');
  const vecchio = await slug.inputValue();
  await slug.fill(vecchio + '-nuovo');
  await page.getByRole('button', { name: 'Rinomina' }).click();
  await expect(page).toHaveURL(new RegExp(`admin/entita/${vecchio}-nuovo$`));
  await expect(page.locator('#aliases')).toHaveValue(vecchio);
});
