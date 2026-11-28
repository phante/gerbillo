import { test, expect } from '@playwright/test';

// Un build lasciato da un altro test ricaricherebbe l'elenco a metà: si aspetta che finisca.
test.beforeEach(async ({ page }) => {
  await expect.poll(async () => (await page.request.get('admin/widget').then((r) => r.json())).build.inCorso, { timeout: 150_000 }).toBe(false);
});

// #49: dalla home all'elenco filtrato, alla scheda, alla successiva e di nuovo all'elenco.
test('filtro da-collegare, scheda e Foto successiva', async ({ page }) => {
  await page.goto('admin/');
  const voce = page.locator('.cruscotto a', { hasText: 'Senza Slug' });
  const n = Number(await voce.locator('.numero').innerText());
  expect(n).toBeGreaterThan(60);
  await voce.click();
  await expect(page).toHaveURL(/foto\/\?s=da-collegare$/);
  await expect(page.locator('main')).toContainText(`${n} Foto`);
  await expect(page.locator('.scelta.attiva')).toContainText('Senza Slug');
  await expect(page.locator('.griglia li')).toHaveCount(60);

  // La seconda pagina, poi indietro: il filtro resta nell'URL.
  await page.getByRole('link', { name: 'Successive →' }).click();
  await expect(page).toHaveURL(/s=da-collegare&p=2|p=2&s=da-collegare/);
  await page.goBack();
  await expect(page).toHaveURL(/foto\/\?s=da-collegare$/);

  const prima = page.locator('.griglia li').first();
  const pid = await prima.locator('.pid').innerText();
  const secondo = await page.locator('.griglia li').nth(1).locator('.pid').innerText();
  await prima.locator('a').click();
  await expect(page).toHaveURL(new RegExp(`foto/${pid}\\?s=da-collegare$`));
  await expect(page.getByText(`1 di ${n}`)).toBeVisible();
  await page.getByRole('link', { name: 'Foto successiva' }).click();
  await expect(page).toHaveURL(new RegExp(`foto/${secondo}\\?s=da-collegare$`));
  await page.getByRole('link', { name: '← Elenco' }).click();
  await expect(page).toHaveURL(/foto\/\?s=da-collegare$/);
});

// Un salvataggio che toglie da-collegare fa uscire la Foto dall'elenco a fine build, senza ricaricare a mano.
test('l\'elenco si aggiorna da solo a fine build', async ({ page }) => {
  await page.goto('admin/foto/?s=da-collegare');
  const totale = page.locator('main p b').first();
  const n = Number(await totale.innerText());
  const pid = await page.locator('.griglia li').first().locator('.pid').innerText();

  const scheda = await page.context().newPage();
  await scheda.goto(`admin/foto/${pid}`);
  await scheda.locator('.ts-wrapper .chip', { hasText: 'da-collegare' }).locator('.remove').click();
  await scheda.locator('#slug-ts-control').fill('vajont');
  await scheda.locator('.ts-dropdown .option', { hasText: 'Vajont · diga' }).first().click();
  await scheda.getByRole('button', { name: 'Salva' }).click();
  await expect(scheda.getByRole('status')).toContainText('Salvato');
  await scheda.close();

  await expect(page.locator('#freschezza')).toContainText('Build in corso');
  await expect(totale).toHaveText(String(n - 1), { timeout: 150_000 });
  await expect(page.locator('.griglia .pid', { hasText: new RegExp(`^${pid}$`) })).toHaveCount(0);
});

// Sul telefono la riga dei «Da sistemare» scorre: quello attivo si porta in vista.
test('il «Da sistemare» attivo resta visibile', async ({ page }) => {
  await page.goto('admin/foto/?s=datazione-da-sistemare');
  await expect(page.locator('.scelte .scelta.attiva')).toBeInViewport();
});

// #128: «Da sistemare» una Foto alla volta. Si entra dalla griglia filtrata, Salta e Salva
// portano alla successiva dello stesso filtro, e «← Elenco» torna con gli stessi filtri.
test('«Da sistemare» una alla volta', async ({ page }) => {
  await page.goto('admin/foto/?s=senza-datazione');
  const n = Number(await page.locator('main p b').first().innerText());
  const pids = await page.locator('.griglia li .pid').allInnerTexts();
  expect(pids.length).toBeGreaterThan(3);
  await page.getByRole('link', { name: 'Una alla volta' }).click();
  await expect(page).toHaveURL(new RegExp(`foto/${pids[0]}\\?coda=1`));
  await expect(page.getByText(`1 di ${n}`)).toBeVisible();

  await page.getByRole('link', { name: 'Salta' }).click();
  await expect(page).toHaveURL(new RegExp(`foto/${pids[1]}\\?`));
  await expect(page.getByText(`2 di ${n}`)).toBeVisible();

  // Salva senza cambiare nulla: non scrive, e passa comunque alla successiva.
  await page.getByRole('button', { name: 'Salva' }).click();
  await expect(page).toHaveURL(new RegExp(`foto/${pids[2]}\\?`));
  await expect(page.getByText(`3 di ${n}`)).toBeVisible();

  await page.getByRole('link', { name: '← Elenco' }).click();
  await expect(page).toHaveURL(/foto\/\?s=senza-datazione$/);
});
