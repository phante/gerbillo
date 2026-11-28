// Accesso degli e2e (#141): apre il link di accesso, sceglie l'Amministratore e salva i cookie in
// .accesso.json, che playwright.config.ts usa per tutti i test. In locale il link è nel log di
// avvia.sh (.avvio.log); su un Backend remoto si passa con E2E_LINK.
import { chromium, type FullConfig } from '@playwright/test';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';

export const statoAccesso = join(__dirname, '.accesso.json');

export default async function (config: FullConfig) {
  let link = process.env.E2E_LINK;
  if (!link) {
    const righe = readFileSync(join(__dirname, '.avvio.log'), 'utf8').match(/accesso: \S+/g);
    if (!righe) throw new Error('nessun link di accesso in .avvio.log');
    link = righe[righe.length - 1].slice('accesso: '.length);
  }
  process.env.E2E_LINK = link; // per utenti.spec.ts
  const browser = await chromium.launch();
  const page = await browser.newPage({ baseURL: config.projects[0].use.baseURL });
  await page.goto(link);
  await page.getByRole('button', { name: 'Amministratore', exact: true }).click();
  await page.waitForURL(u => !u.search.includes('t='));
  await page.context().storageState({ path: statoAccesso });
  await browser.close();
}
