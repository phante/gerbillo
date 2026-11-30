# Account di Gerbillo, il forum come fornitore

Deciso il 29/11/2026, in un grilling. Sostituisce le parti di ADR 0008 e ADR 0022 che parlano di identità e ruoli. Restano validi i Permessi fissi nel codice, i Gruppi in `groups.yaml` con la corrispondenza dai `group_id` di phpBB, e il bridge come modo di entrare dal forum. ADR 0023 (avvisi) si applica senza modifiche.

Gerbillo deve invogliare a collaborare anche chi non vuole iscriversi al forum: chi ci segue su Facebook o su Telegram, o chi ha visto una diga in vacanza e vuole lasciare una Foto. Gli utenti storici del forum invece sono abituati al single sign-on e devono continuare ad averlo. Un utente del forum che un giorno entra con la sua mail si aspetta di ritrovarsi con il suo account e i suoi ruoli. Inoltre il forum può essere sostituito, per esempio da Picchiolo: Gerbillo non deve dipenderne.

È lo schema comune dei siti con accesso OAuth/OpenID. Il sito ha i suoi account. I fornitori dicono solo chi sei; alcuni (forum, IdP aziendali) danno anche i gruppi, che il sito traduce nei suoi ruoli. Non usiamo un broker come Keycloak: è un servizio in più da gestire, troppo grande per pochi utenti.

## Account e identità

- **Una persona ha un solo Account Gerbillo**, con una o più Identità collegate:
  - `forum:<user_id>`;
  - `mail:<indirizzo verificato>`;
  - domani `google:<sub>`, `telegram:<id>` o un altro fornitore.
- **L'id dell'Account è quello della sua prima Identità**: `forum:25`, oppure `mail:<ULID>` come gli esterni di oggi. I YAML delle Foto e dei Suggerimenti tengono l'id dell'Identità usata; l'Account li ritrova tutti, e non serve una migrazione dei contenuti.
- **Gli Account stanno in `users/`** sotto `GERBILLO_DATA` (#193): Identità, Gruppi locali, nome, stato. Restano fuori dal Repository dei contenuti perché sono dati personali. `groups.yaml` è configurazione e sta in `config/`.

## Entrare

- **La pagina di accesso** offre «Entra con il forum» e «Entra con la mail», domani altri fornitori. Chi è abituato al forum continua a entrare come oggi.
- **Con la mail**, dopo il link e il pulsante «Entra» (ADR 0022), Gerbillo cerca in quest'ordine:
  1. se la mail è già un'Identità di un Account, entra in quello;
  2. se è la mail di un account **attivo** del forum (`phpbb_users.user_email`, `user_type` 0 o 3), entra nell'Account di `forum:<user_id>`, creandolo se manca, e la mail si collega da sola;
  3. altrimenti crea un Account nuovo, con il Gruppo di default.
- **Perché il collegamento automatico è sicuro.** Sul forum `allow_emailreuse` è falso, quindi una mail corrisponde a un solo account. L'attivazione è «By user»: phpBB fa riconfermare la mail quando la si cambia, quindi la mail di un account attivo è verificata. Chi controlla quella casella può già entrare sul forum come quell'utente con «Ho dimenticato la password»: Gerbillo non aggiunge rischi.
- **Il caso inverso**: un Account nato via mail che entra per la prima volta dal forum si collega da solo se la mail del forum è la stessa.
- **La sessione dura 24 ore per tutti**, qualunque sia il ruolo e il modo di entrare. È configurabile. Rientrare è veloce, con il forum o con un link via mail. Non ci sono «Esci da tutti i dispositivi» né chiusure delle sessioni da parte dell'admin, tranne con il blocco.

## Ruoli

- **I Permessi effettivi sono la somma** di quelli dei Gruppi locali dell'Account e di quelli che arrivano dai fornitori collegati. Oggi solo il forum dà Gruppi, tramite `groups.yaml`; Google e simili danno solo l'Identità.
- **I Gruppi locali li assegna l'admin** dalla pagina «Utenti», per qualunque Account. Anche un utente del forum senza ruoli là può diventare Moderatore solo in Gerbillo. La pagina mostra la provenienza di ogni ruolo; quelli del forum si vedono ma non si modificano. Un admin non può togliere a sé stesso il ruolo di admin locale.
- **I Gruppi del forum si leggono dal MySQL** (`phpbb_user_group`, con `gerbillo_ro`) quando si entra e poi ogni 15 minuti, solo per chi è collegato, anche se è entrato via mail. Per chi entra dal forum vale anche il bridge, come oggi (ADR 0008). Un ruolo tolto sul forum smette di valere entro 15 minuti.
- **Se il MySQL del forum non risponde**, i ruoli del forum non valgono finché non torna: restano la sessione e i ruoli locali, e la fascia del Backend lo dice. È lo stesso comportamento del bridge, che senza risposta fa entrare come ospite.
- **Gli avvisi agli admin** (ADR 0023) vanno a tutti gli Account con il Permesso `admin`: gli admin del forum dal MySQL e quelli locali da `users/`.

## Collegare e unire

- **Dal profilo**, «Collega un altro accesso»: chi è entrato entra anche con l'altro metodo. Se l'altra Identità appartiene già a un altro Account, i due si uniscono:
  - le Identità e i Gruppi locali si sommano;
  - resta il nome dell'Account da cui si è partiti.
  
  Non serve un admin: chi lo fa ha dimostrato di controllare entrambi gli accessi.
- **Contro il collegamento forzato**, cioè un malintenzionato che fa collegare la sua Identità all'Account di un altro:
  - il collegamento vale solo nella sessione che l'ha chiesto, con un codice usa e getta (come `state` di OAuth);
  - il link per una mail da collegare dura 15 minuti e si usa una volta;
  - c'è sempre una pagina di conferma con il nome dell'Identità («Collegare *forum:25 (MarioR)* al tuo account?»).
- **Dopo ogni collegamento** parte una mail a tutti gli indirizzi dell'Account, con il link per scollegare. Il profilo mostra lo storico: Identità, data e metodo.
- **Si può scollegare un'Identità**, tranne l'ultima.

## Nome

- **Il nome pubblico** è quello che compare sulle Foto e nei «grazie a». Per un Account del forum è il suo `username`; per uno nato via mail si sceglie alla prima entrata.
- **Lo cambia solo un admin**, come sul forum, dove l'utente non può rinominarsi. Gerbillo non segue i cambi di nome fatti sul forum: se serve, l'admin rinomina anche qui.
- **Due Account non possono avere lo stesso nome**, confrontato in forma normalizzata (#174). Via mail non si può scegliere un nome già usato sul forum.
- **Le Foto già pubblicate** tengono il nome scritto nel loro YAML (`contributore.nome`): è la firma data con la Licenza.

## Blocco e cancellazione

- **Il blocco lo decide l'admin**:
  - l'Account non entra più da nessuna Identità e le sue sessioni si chiudono subito;
  - i suoi Suggerimenti aperti si rifiutano;
  - le Foto pubblicate restano;
  - si può sbloccare.
- **Un utente bannato o cancellato sul forum** perde solo i ruoli del forum, e la fascia lo segnala all'admin. Il forum cancella anche per inattività, che non è un abuso.
- **La cancellazione chiesta dall'utente** toglie Identità, mail e ruoli. Le Foto restano: chi pubblica lo fa con una Licenza aperta, e da quel momento la Foto è della Gallery. Nelle Foto resta il nome con cui è apparso, oppure «utente cancellato» se lo chiede: CC BY e BY-SA permettono all'autore di far togliere l'attribuzione (sezione 3(a)(3)). La storia in git resta.

## Opzioni considerate

- **Il forum come unica fonte degli utenti** (ADR 0008): scartata. Chi non vuole il forum resta fuori, e un account cancellato per inattività perde tutto.
- **Collegamento solo esplicito, anche per la mail del forum**: scartato. L'utente storico si troverebbe «nuovo» e senza ruoli proprio quando prova la mail.
- **Copia periodica di tutti i gruppi del forum**: scartata. Basta leggere chi è collegato; gli admin da avvisare si leggono al momento dell'invio.
- **Tenere gli ultimi ruoli del forum quando il MySQL non risponde**: scartato. Un ruolo appena tolto varrebbe ancora per ore.
- **Sessione di 5 giorni con chiusure manuali**: scartata. Rientrare è comodo, e chi perde il telefono non pensa a Gerbillo.
- **Un broker di identità (Keycloak, Authentik)**: scartato. È un servizio in più, troppo grande per la scala di Gerbillo.
