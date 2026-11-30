// Test end-to-end del Backend (ADR 0017), a larghezza telefono. Il server è e2e/avvia.sh:
// richiede i dati di prova in prova/ di scripts/anteprima-gallery.sh. Con E2E_URL e E2E_LINK (il link di
// accesso di Telegram) i test girano su un Backend già avviato, per esempio l'anteprima:
//   E2E_URL=https://dev.progettodighe.it/gerbillo/ E2E_LINK='…' npx playwright test
import { defineConfig, devices } from '@playwright/test';
import { porta, statoAccesso } from './accesso';

const portaMedia = process.env.PORTA_MEDIA || '8092'; // e2e/media-finto.mjs, al posto di progettodighe.it
const remoto = process.env.E2E_URL;
const base = remoto || `http://127.0.0.1:${porta}/gerbillo/`;

export default defineConfig({
  testDir: 'test',
  timeout: remoto ? 180_000 : 90_000,
  expect: { timeout: 10_000 },
  // I test cambiano lo stesso Repository dei contenuti: uno alla volta.
  workers: 1,
  forbidOnly: !!process.env.CI,
  globalSetup: './accesso.ts',
  reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
  use: {
    baseURL: base,
    // Si entra come amministratore senza passare dalla scelta dell'utente: la prova utenti.spec.ts.
    storageState: statoAccesso,
    trace: 'retain-on-failure',
  },
  projects: [{ name: 'telefono', use: { ...devices['Pixel 7'] } }],
  webServer: remoto ? undefined : [
    {
      command: 'node media-finto.mjs',
      url: `http://127.0.0.1:${portaMedia}/albums/`,
      reuseExistingServer: !process.env.CI,
      env: { PORTA_MEDIA: portaMedia },
    },
    {
      command: './avvia.sh',
      url: `http://127.0.0.1:${porta}/gerbillo/admin/statico/backend.css`,
      // Mai riusato: ogni giro parte da un Repository dei contenuti nuovo. Se la porta è occupata
      // (un giro interrotto) Playwright si ferma invece di usare dati sporchi.
      reuseExistingServer: false,
      timeout: 120_000,
      env: { PORTA: porta, PORTA_MEDIA: portaMedia },
    },
  ],
});
