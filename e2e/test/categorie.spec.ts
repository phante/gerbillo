import { test, expect } from '@playwright/test';

// #73: dalla home alla Vista per Categoria, a una Foto e di nuovo alle sue Categorie.
test('Vista per Categoria', async ({ page }) => {
  await page.goto('./');
  await page.getByRole('link', { name: /Per categoria/ }).first().click();
  await expect(page).toHaveURL(/\/categorie\/$/);
  await page.locator('main a[href*="/categorie/"]').first().click();
  await expect(page).toHaveURL(/\/categorie\/[^/]+\/$/);
  await page.locator('a[href*="/f/"]').first().click();
  // Sul telefono l'etichetta «Categorie:» è nascosta dal CSS, come le altre: conta il link.
  const link = page.locator('.grid-row', { hasText: 'Categorie:' }).locator('a').first();
  await expect(link).toBeVisible();
  await link.click();
  await expect(page).toHaveURL(/\/categorie\//);
});
