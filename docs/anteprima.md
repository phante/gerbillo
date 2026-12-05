# Anteprima

L'anteprima dev di Gerbillo su `dev.progettodighe.it/gerbillo/`, con i soli dati di test (ADR 0011, ADR 0020, ADR 0028).

## Decisioni già prese (non ridiscuterle)

- **`testdata/` è pubblico per scelta.** Le dighe vengono dal Sito principale, che è pubblico. Coppermine è anonimizzato (username e Autore pseudonimizzati, EXIF ridotto alla data di scatto; Coppermine non salva il GPS), e non contiene gli album riservati né le loro Foto. Si usa liberamente in test, commit e anteprima.
- **Ogni misura di sicurezza va motivata da un rischio concreto.** Niente blocchi né protezioni a priori su dati anonimizzati o di test. La prudenza vale per il server di produzione e per le credenziali vere.
- **Ogni push su qualunque branch pubblica l'anteprima**, e vince l'ultimo push.

## Dati di test

- Il Backend legge solo `GERBILLO_DATA`, la cartella dell'istanza (ADR 0028, #193). La configurazione sta nella sua `config/`: tutte le chiavi sono in `config.esempio/`, quelle di dev in `server/gerbillo-dev.yaml`.
- I dati di prova sono un `GERBILLO_DATA` completo, che `scripts/anteprima-gallery.sh` genera in `prova/` (fuori da git): Repository dei contenuti, Gallery in `dist/`, indici in `cache/`, copie locali degli Originali, `config/groups.yaml` e `vocabulary.yaml`. Manca solo `gerbillo.yaml`, che scrive chi avvia l'istanza.

- MySQL 8.0 con `testdata/coppermine.sql.gz` caricato, database e tabelle con i nomi della produzione, utente `gerbillo_ro`.
- `testdata/impronte.tsv` ha lo sha256 degli Originali di testdata, così l'Importazione dell'anteprima non li scarica tutti (#139). Si rigenera con `scripts/impronte-testdata.py` quando cambia il dump.
- `testdata/arricchimento/` è il Livello di arricchimento dei dati di test, con la stessa struttura di quello vero (`mappature.yaml`, `foto/<pid>.yaml`, Entità senza pagina in `entita/<sezione>/<nome>.yaml`). È un dato di test, non una fonte: `scripts/anteprima-gallery.sh` lo copia nel Repository dei contenuti di `prova/` prima dell'Importazione (#38, #39, #134).
- Test (ADR 0017): `go test ./...` in `backend/`, con e senza `-tags migrazione`; quelli end-to-end con `scripts/anteprima-gallery.sh` (una volta, scrive `prova/`) e poi `npm ci && npx playwright test` in `e2e/`. Prima di un merge su `main` devono essere verdi.

## In locale

Prima di PR e push si prova sul Mac con `scripts/locale.sh` (o `mise run …`). Il Backend parte sempre su una copia di `prova/`, con un `gerbillo.yaml` scritto da `e2e/avvia.sh`: niente tunnel né password del MySQL di produzione. Da `.env` (fuori da git, caricato da mise) lo script legge solo le `GERBILLO_SMTP_*`, e le scrive nella configurazione del Backend.

- `mise run data`: MySQL con il dump in docker o podman (`scripts/mysql-locale.sh`), poi `prova/` come il job test della CI, con le immagini del server finto (`e2e/media-finto.mjs`). Si rifà quando cambiano `testdata/` o il build.
- `mise run start`: il Backend su `http://127.0.0.1:8091/gerbillo/`, per le prove a mano. Air (in `mise.toml`, configurato in `.air.toml`) lo ricompila e lo riavvia a ogni modifica di `backend/`. I dati restano gli stessi fino a Ctrl-C, con le modifiche fatte. Il link di accesso è la riga `accesso:` del log, e resta lo stesso fino a Ctrl-C, che lo ferma. La pagina d'accesso è quella della produzione: il pulsante del forum (che senza bridge non fa entrare) e la mail, con la casella vera dell'anteprima. Le `GERBILLO_SMTP_*` di `/etc/gerbillo-dev.env` vanno in `.env`, e per provare si chiede il link per `gallery@progettodighe.it`.
- `mise run forum`: il Backend su `http://127.0.0.1:8091/gerbillo/` con il bridge verso un phpBB vero su `http://127.0.0.1:8095/` (`scripts/forum-locale.sh`, #44). Al primo giro scarica phpBB, lo installa con SQLite in `tmp/forum/` e attiva l'estensione, collegata a `ext/gerbillo/bridge`. Si entra dal forum come `admin`, `moderatore` o `utente`, con la password `admin12345`, poi si va sul Backend. Usa sempre `127.0.0.1`, non `localhost`, se no i cookie del forum non arrivano. Per ripartire da zero: `rm -rf tmp/forum`.
- `mise run verify`: i controlli del job test della CI (vet, staticcheck, `go test -race`, il test del bridge, Playwright). Richiede `data` e il MySQL acceso. Playwright avvia un Backend suo su `8093`, con dati nuovi, e lo spegne alla fine: `start` può restare acceso. Anche `npx playwright test` da solo, in `e2e/`, usa `8093`.

## Anteprima

- Ogni push avvia GitHub Actions (`.github/workflows/anteprima.yml`), che pubblica `ghcr.io/phante/gerbillo:dev`. Su Telegram arriva un messaggio solo se la build fallisce; se riesce, l'avviso è il messaggio di avvio, mandato dal container quando riparte con l'immagine aggiornata: uno solo, con branch e commit, il link di accesso nuovo e lo stato degli store degli Originali (✅ o ❌ per ognuno).
- Entro circa un minuto, l'anteprima è su `https://dev.progettodighe.it/gerbillo/`. Branch e commit sono nella striscia gialla.
- L'admin è su `/gerbillo/admin/`. Si entra dal link «Entra nel Backend» che arriva su Telegram (#141): nuovo a ogni avvio, vale fino al riavvio successivo e si può aprire più volte. A ogni deploy il timer del server cancella il messaggio vecchio. Dopo il link si sceglie con chi entrare (Amministratore, Moderatore, *Gallery unlimited*, utente nuovo); con «Esci» si cambia.
- Senza account del forum si entra anche con il link via mail (#142): «entra con la mail» nella pagina d'accesso. L'SMTP è l'account `gerbillo@progettodighe.it` nella configurazione di dev. L'esterno ha il Gruppo di default (`upload`, con la coda), quindi non vede il Backend; anagrafica e sessioni stanno in `GERBILLO_DATA` e si perdono a ogni deploy.
- La modifica diretta delle Foto è su `/gerbillo/admin/foto/<pid>` (#43). Salva nel Repository dei contenuti di `/var/lib/gerbillo/dev`, con un commit per salvataggio, poi rifà il build completo della Gallery, come farà la produzione. Le modifiche si perdono a ogni deploy: il timer rimette i dati di prova dell'immagine nuova.
- Lo stato è su `/gerbillo/admin/stato`: memoria del container e dell'host, swap, disco, riavvii. Un messaggio Telegram con un link di accesso nuovo, che non arriva dopo un deploy, significa che il container è ripartito: controlla lo stato.
- Woodpecker (`deploy.prdi.it`) esegue solo `.woodpecker/simulazione.yml`, su push su `main` o a mano. Non builda, non pubblica nulla e non manda notifiche.

## Setup del server

Snippet nginx, script, unit e env file sono in Ansible (`progettodighe-server`, ruolo `progettodighe_it`, tag `gerbillo_dev`), che li installa e avvia il timer:

```bash
ansible-playbook configure.yml --tags gerbillo_dev --check --diff
ansible-playbook configure.yml --tags gerbillo_dev
```

Quando cambiano i file in `server/`, vanno ricopiati in `roles/progettodighe_it/files/gerbillo/`. Dev è l'istanza `/var/lib/gerbillo/dev` (ADR 0028), montata nel container come `GERBILLO_DATA`: Ansible scrive `config/gerbillo.yaml` (da `server/gerbillo-dev.yaml`) e `config/secrets.yaml`, di proprietà dell'utente del container, 65532. A ogni immagine nuova il timer svuota la cartella, tranne quei due file, e ci copia `/prova` dell'immagine. `/etc/gerbillo-dev.env` (`server/gerbillo-dev.env.example`) serve al timer per i suoi allarmi, e alle immagini di prima di ADR 0028.

Verifica:
- `systemctl list-timers gerbillo-dev.timer`;
- `sudo /usr/local/bin/gerbillo-dev-aggiorna.sh` (al primo giro avvia il container);
- `curl -s localhost:8090/`.

Il package `ghcr.io/phante/gerbillo` deve essere **pubblico**, altrimenti il server non riesce a scaricarlo: GitHub → Packages → gerbillo → Package settings → Change visibility.
