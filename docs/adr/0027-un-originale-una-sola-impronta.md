# Un Originale, una sola impronta; la sorgente si stacca dopo lo Switch

Deciso il 30/11/2026, nel triage di #189. Cambia ADR 0005, ADR 0015 e ADR 0021 nei punti elencati in fondo.

ADR 0021 accettava che la voce `coppermine` avesse un'impronta diversa dalle copie gestite, perché la Riorganizzazione avrebbe filtrato gli EXIF. Così però una Foto avrebbe due file diversi, e non si potrebbe dire quale sia l'Originale né se il filtro abbia rotto l'immagine. Filtrare le Foto di Coppermine serve anche a poco: i loro metadati sono pubblici da anni su `albums/`, e dopo lo Switch gli Originali non sono più pubblici (ADR 0015).

## Decisione

- **Una Foto ha un solo Originale.** Tutte le voci di `original` hanno lo stesso SHA-256, sorgenti comprese. Lo schema di ADR 0021 resta com'è, con una voce `{store, path, sha256}` per copia. Una voce nuova però si aggiunge solo se la sua impronta è uguale a quella delle altre.
- **Una voce con un'impronta diversa è un'anomalia**: la verifica (#188) la mette in «Da sistemare». L'admin sceglie la copia buona, e Gerbillo riscrive le altre copie gestite da quella. Su una sorgente Gerbillo non scrive mai, quindi:
  - se la sorgente è diversa, l'admin può allineare le copie gestite alla sorgente, oppure lasciare l'anomalia segnalata;
  - dopo lo Switch, l'admin può anche staccare la sorgente.
- **Finché una Foto ha una voce sorgente, l'Originale cambia solo dalla sorgente.**
  - Durante la convivenza una modifica, per esempio togliere il GPS su richiesta, si fa a mano su Coppermine, perché il file pubblico è quello.
  - Gerbillo poi la vede come anomalia e riallinea le copie.
- **La Riorganizzazione copia il file della sorgente così com'è**, al percorso `AAAA/MM/<pid>.<ext>`, con la stessa impronta. Non filtra gli EXIF e non ricomprime.
- **Gli EXIF si filtrano solo quando un file entra in Gerbillo** con il caricamento (#187), o su richiesta con lo strumento admin (#79). Tutte e due le strade scrivono lo stesso file su tutti gli store gestiti e aggiornano tutte le voci.
- **La voce `coppermine` è un riferimento a un file in `albums/`**: vale finché il file esiste sul disco, che il motore di Coppermine sia acceso o spento.
- **Lo Switch e l'uscita dalla sorgente sono due passi separati.**
  - **Allo Switch**: si genera dalle voci `coppermine` la mappa nginx dei redirect di `albums/…` (ADR 0005), che da lì resta congelata. `albums/` smette di essere pubblico. Il motore di Coppermine si spegne, ma i file restano sul disco in sola lettura.
  - **Dopo lo Switch, con i tempi dell'admin**: una Foto si stacca dalla sorgente togliendo la voce `coppermine`, con un commit. Si stacca solo se ha le copie gestite che ADR 0021 chiede, verificate e con la stessa impronta. Si può fare per una Foto, per esempio prima di modificarla con #79, o per tutte.
  - **Quando nessuna Foto ha più la voce `coppermine`**, `albums/` si può cancellare a mano. Gerbillo non lo fa.
- **Si modifica solo un Originale senza voci sorgente.**

## Cosa cambia negli ADR precedenti

- **ADR 0021**:
  - cade «un'impronta diversa dalle copie gestite è normale»;
  - la Riorganizzazione copia così com'è;
  - allo Switch non si tolgono le voci `coppermine`.
- **ADR 0015**: le Foto di Coppermine portate sugli store gestiti non hanno gli EXIF filtrati; restano come sono su `albums/`.
- **ADR 0005**: la mappa dei redirect si genera allo Switch, ma non è più legata alla rimozione delle voci `coppermine`.

## Opzioni considerate

- **Filtrare gli EXIF nella Riorganizzazione** (ADR 0021): due file diversi per Foto, e un controllo in più per sapere che il filtro non ha rotto l'immagine. Non toglie niente che non sia già pubblico da anni.
- **Staccare la sorgente prima dello Switch per modificare l'Originale in Gerbillo**: il file pubblico su `albums/` resterebbe com'è, e la Foto perderebbe il suo redirect allo Switch.
- **Togliere tutte le voci `coppermine` allo Switch**: lega l'uscita da Coppermine al giorno dello Switch, mentre i file restano validi anche a motore spento.
