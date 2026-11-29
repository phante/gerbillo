# Utenti di Gerbillo: fornitori di identità e permessi

Deciso il 28/11/2026, nel grilling di #41. Superato in parte da ADR 0024 (29/11/2026): identità, ruoli degli esterni, durata delle sessioni (24 ore) e nome, che ora cambia solo un admin. Restano validi i Permessi, i Gruppi, il link via mail e la cancellazione con il `mailto:`. `groups.yaml` passa in `config/` con #193. Estende ADR 0008, che resta valido per gli utenti del forum, e cambia come ADR 0016 decide chi salta la coda.

Gerbillo nasce anche per attirare persone che trovano il forum troppo limitante. Chi carica quindi non deve per forza avere un account del forum. L'identità e i permessi però finiscono nei YAML delle Foto e nel codice delle pagine: vanno fissati prima dell'Avvio, anche se il login degli esterni arriva dopo.

## Identità

- **Un Utente di Gerbillo ha un id `<fornitore>:<id>`**: `forum:25` per un utente del forum, `mail:<ULID>` per un esterno. Nel YAML della Foto si scrive `contributore: {id: forum:25, nome: …}`.
- **I fornitori di identità** riconoscono chi fa una richiesta e lo traducono in un Utente con i suoi Gruppi. Le pagine dipendono solo dall'interfaccia "utente corrente" (ADR 0008), mai dal fornitore.
- **Forum**: la sessione phpBB tramite il bridge, ricontrollata ogni 15 minuti (ADR 0008). Il bridge restituisce anche i `group_id` e la `email` dell'utente.
- **Link via mail**, per chi non ha un account del forum:
  - l'utente scrive la sua mail e riceve un link, valido 15 minuti (`GERBILLO_LINK_MINUTES`) e usabile una volta sola; un link nuovo annulla quelli non ancora usati della stessa mail (#170);
  - il link apre una pagina con un pulsante «Entra», e solo quel clic apre la sessione: Telegram e i filtri di posta aprono i link da soli per l'anteprima, e consumerebbero il link;
  - la sessione dura 5 giorni, configurabile, e sta nella cache dell'istanza, così sopravvive a un riavvio; se la cache si svuota, si rientra con un link nuovo;
  - al massimo 3 link all'ora per indirizzo e 10 per IP, configurabili, perché nessuno usi Gerbillo per mandare mail a raffica a un estraneo;
  - la risposta è sempre «se l'indirizzo è valido, ti è arrivata una mail», così non si scopre chi è registrato.
- **Su dev** il Backend manda su Telegram, a ogni avvio, un link di accesso valido fino al riavvio successivo, al posto della password temporanea (ADR 0011). Si apre la scelta dell'utente di prova come oggi. In produzione non c'è: l'admin entra con il forum, e un secondo accesso da admin su un servizio esposto sarebbe una porta in più.
- OAuth, Telegram Login e altri si aggiungono come altri fornitori, se serviranno.

## Permessi e Gruppi

- **I Permessi sono fissi nel codice**, pochi e con nomi tecnici (ADR 0013):
  - `upload`: caricare Foto e proporre Correzioni, con la coda;
  - `upload_unmoderated`: senza coda sulle proprie Foto, come *Gallery unlimited* in ADR 0016;
  - `moderate`: approvare, rifiutare e organizzare;
  - `admin`: le azioni sull'intera Gallery.
  Le pagine controllano solo i Permessi.
- **I Gruppi sono dati**: un id numerico, un nome libero, un elenco di Permessi. Stanno in `/var/lib/gerbillo/<istanza>/users/groups.yaml` (ADR 0020), si modificano a mano sul server.

  ```yaml
  - id: 1
    name: Nuovi
    permissions: [upload]
  - id: 2
    name: Fotografi
    permissions: [upload, upload_unmoderated]
  ```

- **Ogni fornitore traduce i suoi utenti in Gruppi.** Il forum con una corrispondenza dai `group_id` di phpBB, per id e non per nome, perché un gruppo del forum si può rinominare. Il link via mail con il Gruppo di default del file, che ha la coda.
- Oggi il file replica le regole di ADR 0016: utenti nuovi del forum con la coda, *Gallery unlimited* senza coda sulle proprie Foto, amministratori e moderatori globali con `moderate`, amministratori con `admin`. Domani un admin potrà assegnare un Gruppo a mano anche a un esterno: è un'altra sorgente, e le pagine non cambiano.

## Dati personali degli esterni

- **L'anagrafica (id, mail, nome) sta in `/var/lib/gerbillo/<istanza>/users/`, fuori dal Repository dei contenuti.** Git non dimentica, e una cancellazione (GDPR, art. 17) deve togliere la mail per davvero.
- La mail serve solo al link di accesso e agli avvisi che l'utente ha attivato. L'informativa (#98) lo dice.
- Il nome lo sceglie l'esterno al primo accesso e lo cambia dal Backend. Finisce in `contributore.nome` delle sue Foto.
- **Cancellazione**: un link `mailto:` a info@progettodighe.it già compilato, come per il ritiro del consenso al GPS (ADR 0015). L'admin toglie la riga dell'anagrafica; le Foto restano con il nome, come per un account del forum cancellato (ADR 0016).
- L'anagrafica è coperta dallo snapshot della VM.

## Considered Options

- **Solo account del forum**: scartato. Gerbillo deve poter accogliere chi non vuole il forum, e il formato dell'id cambiato dopo l'Avvio vorrebbe dire migrare i dati veri.
- **Telegram Login, OAuth Google**: rimandati. Aggiungono un fornitore esterno, i suoi termini e un trattamento di dati in più; il link via mail basta e non chiede password a nessuno.
- **Id via mail come HMAC dell'indirizzo, senza conservarlo**: scartato. Gli avvisi chiedono comunque la mail, e il segreto non si potrebbe mai cambiare.
- **Gruppi interni con nomi fissi nel codice**: scartato. I nomi li decide l'admin; il codice conosce solo i Permessi.
- **Gruppi phpBB per nome**: scartato. Un gruppo rinominato nel forum toglierebbe i permessi.
- **Ruoli per gli esterni oltre al caricamento con la coda**: scartato per ora. I ruoli di moderazione vengono dal forum, ed è un limite accettato.
- **Pulsante di auto-cancellazione**: scartato. Le richieste saranno rare, e il `mailto:` basta.

## Consequences

- Prima dell'Avvio: id utente stringa, Permessi al posto dei nomi phpBB nel codice, bridge con `group_id` ed `email`. Dopo, quando serve: link via mail, anagrafica e sessioni lunghe.
- Il Backend manda mail: l'SMTP è un servizio collegato, configurato nell'ambiente (`GERBILLO_SMTP_*`, #30). Gli avvisi via mail rimandati in ADR 0016 diventano possibili.
- Il file `groups.yaml` è configurazione di sicurezza: un errore dà o toglie permessi. Un Gruppo con un Permesso sconosciuto, o un `group_id` mappato due volte, ferma il Backend all'avvio. Per non arrivarci, `gerbillo verifica-gruppi <file>` applica gli stessi controlli dell'avvio, con la stessa funzione, ed esce con un codice diverso da zero se il file è sbagliato: una procedura di deploy lo lancia prima di sostituire il file.
