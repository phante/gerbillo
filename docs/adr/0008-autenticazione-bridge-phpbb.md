# Autenticazione tramite estensione bridge di phpBB

Superato in parte da ADR 0024 (29/11/2026): Gerbillo ha i suoi Account e il forum è un fornitore che dà Identità e Gruppi; il bridge resta il modo di entrare dal forum.

Rivisto il 28/11/2026: il forum è uno dei fornitori di identità di Gerbillo, accanto al link via mail, e i Moderatori si definiscono con i Permessi dei Gruppi (ADR 0022). Il bridge restituisce anche i `group_id` e la `email`.

Il Backend non ha utenti propri: riusa la sessione del forum. Un'estensione phpBB (`ext/…`) espone un controller raggiungibile solo da `127.0.0.1`. Il controller risponde con JSON versionato: dalla versione 2 `{v, authenticated, user_id, username, group_ids, email}` (ADR 0022); il Backend rifiuta una versione che non conosce. Il Backend lo chiama quando non ha una sessione propria valida, poi crea una propria sessione di breve durata. I Moderatori sono definiti dai Permessi dei Gruppi di Gerbillo, a cui `groups.yaml` fa corrispondere i `group_id` di phpBB (ADR 0022). Il Backend dipende da una propria interfaccia "utente corrente", non da phpBB direttamente.

## Considered Options

- **Script PHP sciolto**: scartato, perché non sopravvive agli upgrade del forum. Un'estensione sì.
- **`auth_request` di nginx**: valutato e scartato a favore della chiamata diretta dal Backend.

## Consequences

- Il percorso dei cookie di phpBB deve essere `/`.
- Il bridge non crea sessioni nuove: se la sessione non esiste risponde "ospite". `session_begin()` in una sottorichiesta con "ricordami" creerebbe sessioni a ripetizione, perché i `Set-Cookie` vanno persi.
- `app.php` di phpBB chiama comunque `session_begin()` prima di ogni controller. Perciò il Backend non inoltra il cookie `_k`, e il controller legge la sessione del cookie `_sid` direttamente dalla tabella: la chiamata viene da `127.0.0.1`, e `session_begin()` non riconoscerebbe l'IP del browser. Ogni chiamata lascia una sessione da ospite su `127.0.0.1`, che phpBB pulisce da solo (#66).
- «Esci» nel Backend chiude anche la sessione del forum, poi torna alla Gallery: il logout di phpBB (`ucp.php?mode=logout`) porterebbe sempre alla home del forum. Il Backend fa POST all'azione `esci` dell'estensione (`/gerbillo/esci`, accanto a `/gerbillo/utente`, solo da `127.0.0.1`) con `sid` e la chiave del «ricordami» `k` nel corpo, non come cookie. Il controller cancella la sessione e la sua chiave, come `session_kill()`.
- La sessione propria del Backend sta in memoria, ha come chiave il `_sid` del forum e dura 15 minuti. È il ritardo massimo con cui il Backend vede un cambio di gruppo o un ban.
- Configurazione del Backend: `GERBILLO_BRIDGE` (URL del controller), `GERBILLO_FORUM_LOGIN` (pagina di accesso del forum) e `GERBILLO_FORUM_COOKIE`, il `cookie_name` di phpBB (in produzione `phpbb3_brrc7`). Il Backend legge solo `<cookie_name>_sid`, come il controller: un altro cookie `…_sid` dello stesso dominio non diventa la chiave della sessione (#120).
