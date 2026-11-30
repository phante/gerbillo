# Una sola variabile, `GERBILLO_DATA`; la configurazione in `config/`

Deciso il 29/11/2026 nel grilling sugli account e il 30/11/2026 in #193. Sostituisce la parte «Configurazione nell'ambiente» di ADR 0020. Il resto di ADR 0020 (codice di Migrazione dietro un tag, istanze) resta valido.

Con ADR 0020 Gerbillo era arrivato a circa 40 variabili `GERBILLO_*`, metà delle quali erano percorsi di cartelle o di singoli file. Ogni file o impostazione nuova aggiungeva una variabile, e per trovare dove stava un valore bisognava guardare il `Dockerfile`, `.env`, `/etc/gerbillo-dev.env` e gli script.

## Decisione

- **Una sola variabile: `GERBILLO_DATA`**, la cartella dell'istanza, per esempio `/var/lib/gerbillo/<istanza>`. Il Backend e i comandi non leggono altre variabili. Tutto il resto ha un posto fisso, scritto nel codice:

  | cartella | cosa | se si perde |
  |---|---|---|
  | `config/` | `gerbillo.yaml`, `secrets.yaml`, `groups.yaml`, `vocabulary.yaml` | configurazione: backup |
  | `users/` | anagrafica degli esterni, account, sessioni: solo dati personali | backup |
  | `contents/` | Repository dei contenuti | è il database: backup |
  | `originals/` | store `gerbillo` degli Originali (ADR 0021) | fino alla conferma remota sono l'unica copia |
  | `state/` | Suggerimenti in coda (ADR 0016) | il lavoro degli utenti non ancora approvato: backup |
  | `media/` | Varianti, servite da nginx | si rigenerano, in ore |
  | `dist/` | Gallery pubblica generata | si rigenera con un build |
  | `cache/` | Indice delle Entità (`indice.json`), indice della redazione, `copie.json`, sessioni del link via mail | si ricostruisce |

- **`config/gerbillo.yaml`** contiene tutto quello che era una variabile e non è un segreto: URL, MySQL, SMTP, store remoti, bridge, intervalli e soglie. Le chiavi sono in inglese, come nel resto dei file di configurazione, e un file di esempio con tutte le chiavi sta in `config.esempio/`.
- **`config/secrets.yaml`** contiene solo i segreti: password MySQL e SMTP, token Telegram, chiavi S3 e B2, token dell'anteprima. Il Backend si rifiuta di partire se il file è leggibile da altri utenti oltre al proprietario, o se un segreto sta in `gerbillo.yaml`: così una password non finisce per sbaglio nel file che si condivide. Il file finisce nei backup come il resto: i backup sono già della VM intera e contengono dati personali, quindi vanno protetti in ogni caso.
- **Una chiave sconosciuta ferma l'avvio**, così un errore di battitura non passa inosservato. **Una chiave obbligatoria che manca ferma l'avvio** con un messaggio che la nomina, come prima. Ci sono default solo per i valori innocui, mai per percorsi e segreti.
- **Un file di configurazione nuovo va in `config/`** senza aggiungere variabili. `groups.yaml` passa da `users/` a `config/`, perché è configurazione; in `users/` restano solo i dati personali.
- **I flag delle singole esecuzioni restano** (`-j` di `varianti`, un pid da provare, `-impronte` dell'Importazione dei dati di test), e il flag vince sul file.

## Dev è un'istanza come la produzione

Non c'è più un modo «anteprima» con un seme in sola lettura. I dati di prova sono un `GERBILLO_DATA` completo, generato da `scripts/anteprima-gallery.sh` in `prova/`: Repository dei contenuti con l'Importazione e il Livello di arricchimento dei dati di test, `dist/`, `cache/`, `users/`, `originals/`, `config/groups.yaml` e `config/vocabulary.yaml`. Mancano solo `gerbillo.yaml` e `secrets.yaml`, che dipendono da dove gira l'istanza.

- **Sul server** dev sta in `/var/lib/gerbillo/dev`, la struttura di ADR 0020 pensata per far convivere le istanze. L'immagine contiene i dati di prova in `/prova`. A ogni immagine nuova il timer svuota la cartella, tranne `config/gerbillo.yaml` e `config/secrets.yaml`, ci copia `/prova` e avvia il container con `GERBILLO_DATA` montata. Su disco i 730 MB dei dati di prova non hanno il limite del `/tmp` del container, e dopo una modifica il Backend fa lo stesso build completo che farà in produzione.
- **In locale e negli e2e** gli script copiano `prova/` in una cartella temporanea e ci scrivono il loro `gerbillo.yaml`.

Così dev prova lo stesso codice della produzione, e le funzioni che c'erano solo nell'anteprima (il Repository dei contenuti creato dal seme, la Gallery scritta per differenza con `-confronta`, le Gallery sovrapposte) spariscono.

## Opzioni considerate

- **Restare sulle variabili d'ambiente (ADR 0020)**: scartato per i motivi in alto. Il motivo per cui ADR 0020 aveva scartato i file di configurazione era avere due fonti, TOML e ambiente; ora la fonte è una sola, `config/`.
- **Segreti di dev nell'ambiente, il resto nei file**: scartato. Le fonti tornerebbero due.
- **Un solo file con segreti e configurazione**: scartato. Con due file `gerbillo.yaml` si può leggere e condividere, e solo `secrets.yaml` ha bisogno dei permessi 0600.
- **Dati di prova in sola lettura nell'immagine, indicati da una chiave di `gerbillo.yaml`**: era la modifica più piccola, ma teneva in vita il modo anteprima, che la produzione non usa e quindi non prova.
