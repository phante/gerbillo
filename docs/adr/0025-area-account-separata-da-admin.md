# Area degli utenti in `account/`, separata da `admin/`

Deciso il 29/11/2026, nel triage di #172.

Oggi tutto il Backend sta sotto `/gerbillo/admin/`, anche le pagine che usa chiunque: accesso, profilo, «Segnala una correzione». Chi vuole correggere una Foto, o domani caricarne una, finisce su un indirizzo `…/admin/…`, che fa pensare a un'area riservata agli amministratori. L'indirizzo inganna anche chi lo condivide o lo salva.

## Decisione

- **Due aree sotto lo stesso prefisso del Backend:**
  - **`account/`**: le pagine di chiunque abbia un Account (ADR 0022, ADR 0024), o stia per averlo. Ci vanno l'accesso (`accedi`, `entra`, `entra/link`), il profilo, l'uscita (`esci`), «Segnala una correzione» (`correzioni/nuova`) e «Le mie correzioni» (`correzioni/mie`). Ci andranno anche il caricamento delle Foto (#29) e le pagine dell'Account di #196 e #197.
  - **`admin/`**: gli strumenti dei Moderatori e degli admin. Ci restano la scheda della Foto, l'elenco, le Entità, la coda delle Correzioni, le operazioni, il blocco, lo stato, il widget e la pagina «Utenti» (#194).
- **Il nome è `account`**: coincide con il termine Account di ADR 0024, e regge accesso, profilo, uscita e contributi. Scartati:
  - `profilo`: darebbe `profilo/profilo`;
  - `contribuisci`: non va bene per accesso e uscita;
  - `area`: non dice di cosa.
- **I servizi usati da tutte e due le aree** (statici, autocompletamento dei campi) hanno un indirizzo solo. Non si duplicano.
- **I vecchi indirizzi spostati rispondono con un redirect permanente** al nuovo, query compresa. Servono per i link nelle mail già partite, per le pagine della Gallery già generate e per i segnalibri.
- **Il ritorno dopo l'accesso** accetta solo percorsi delle due aree del Backend.
- **nginx non cambia**: passa già tutto il prefisso del Backend al container.

## Opzioni considerate

- **Lasciare tutto in `admin/`**: è il lavoro minimo, ma l'indirizzo continua a ingannare chi non è Moderatore.
- **Un dominio o un prefisso a parte per gli utenti**: servirebbe un'altra configurazione di nginx, e i cookie di sessione andrebbero condivisi fra due prefissi.
