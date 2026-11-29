# Nel Repository dei contenuti committano solo i Moderatori

Deciso il 29/11/2026, nel triage di #173. Cambia ADR 0016 e ADR 0022.

Oggi il permesso `upload_unmoderated` (il gruppo *Gallery unlimited* del forum) lascia modificare subito le proprie Foto, senza passare dalla coda. Il caricamento invece passa sempre dalla coda, quindi il nome del permesso inganna. Con i Suggerimenti di #174, poi, chi propone non deve restare nella storia git: alla chiusura il Suggerimento si cancella.

## Decisione

- **Il permesso `upload_unmoderated` si toglie.** Tutte le modifiche di chi non è Moderatore passano dalla coda, anche quelle del Contributore sulle sue Foto. *Gallery unlimited* non ha più un significato in Gerbillo.
- **Il codice e `groups.yaml` cambiano insieme.** Un Permesso sconosciuto ferma l'avvio (ADR 0022), quindi il `groups.yaml` di ogni istanza va aggiornato nello stesso rilascio. L'anteprima lo prende da `testdata/users/`.
- **Un commit del Backend ha come autore chi lo fa con un'azione sua**: il Moderatore che approva, modifica o annulla.
  - Per un Suggerimento approvato, autore e committer sono il Moderatore. Chi ha proposto non compare nel commit, nemmeno in un trailer.
  - Il riconoscimento, se la persona lo chiede, sta nel YAML della Foto (`collaboratori`, #174).
- **L'identità dell'autore resta quella di oggi**: `Nome <utente-<fornitore>-<id>@gerbillo.invalid>`, per esempio `utente-forum-25@…` o `utente-mail-<ULID>@…`.
  - L'id è quello dell'Identità (ADR 0024). È stabile anche se lo username del forum cambia, e non si ricava dalla mail.
  - Il dominio `.invalid` non riceve posta.
  - La pagina Operazioni riconosce i commit del Backend da questo dominio. Se cambia, le operazioni vecchie spariscono da lì.
- **Nessuna mail vera nei commit.** GitHub, GitLab e Bitbucket conservano nome e mail della storia e non li riscrivono.
- **L'informativa (#98) lo dice**: nella storia del Repository restano il nome e l'id dei Moderatori che hanno modificato le Foto, non quelli di chi propone.

## Opzioni considerate

- **Tenere `upload_unmoderated`**: dà fiducia a chi già la ha sul forum, ma il nome inganna, e un Account fidato oggi può diventare uno spammer domani (ADR 0016).
- **Chi propone come autore, il Moderatore come committer**: git lo permette e dà il merito. Però scrive per sempre un id personale nella storia, e contraddice la cancellazione del Suggerimento alla chiusura.
- **Lo username ripulito del forum come mail** (`<username>@forum.progettodighe.invalid`): è più leggibile, ma gli username phpBB hanno spazi e accenti e si possono rinominare.
- **Un hash della mail per gli esterni**: chi conosce l'indirizzo lo ricalcola. Il ULID no.
