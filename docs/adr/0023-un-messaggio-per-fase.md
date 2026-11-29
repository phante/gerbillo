# Avvisi: Telegram solo per l'attenzione immediata, un messaggio per fase

Deciso il 29/11/2026, durante #186. Vale per tutti gli avvisi all'admin: quelli del Backend, gli allarmi del server (`server/gerbillo-dev-aggiorna.sh`) e quelli della pipeline.

Un messaggio del bot Telegram arriva subito come notifica, e l'admin sa che chiede la sua attenzione immediata. Per questo i messaggi devono essere pochi: se arrivano troppi messaggi, o messaggi che possono aspettare, la notifica non vuol più dire niente. Su dev il Backend riparte a ogni deploy, e all'avvio mandava tre messaggi: il link di accesso e un avviso per ogni store remoto non configurato.

## Decisione

- **Ogni avviso ha un canale, scelto per l'urgenza:**
  - **Telegram**, solo per quello che chiede l'attenzione immediata: un processo che si avvia, un errore che crea problemi, una richiesta di moderazione da smaltire;
  - **la fascia del Backend**, per quello che non è urgente: l'admin la legge quando entra, anche giorni dopo (per esempio gli store degli Originali in `base.html`);
  - **la mail**, per un riepilogo che si legge quando c'è tempo, di solito una o due volte al giorno.
- **Un messaggio Telegram ha tutto in un colpo solo, ed è conciso.** Contiene le informazioni importanti, messe in evidenza, senza testo di contorno. Non deve servire un secondo messaggio per capire il primo.
- **Una procedura o una fase logicamente unica manda un messaggio solo.** Esempi:
  - i controlli all'avvio: il link di accesso, lo stato degli store e quello che si aggiungerà in futuro;
  - una coda di moderazione diventata lunga: una coda normale non avvisa, la si smaltisce;
  - il riepilogo del giorno.
  Ogni voce in più è una riga del messaggio, non un messaggio in più.
- **Un messaggio che controlla qualcosa ha una riga per voce, con ✅ o ❌ davanti.** Così si vede subito cosa non va. Il messaggio di avvio è in `backend/avvio.go`.
- **Eccezione: le elaborazioni lunghe in blocco** mandano un messaggio all'inizio e uno alla fine, con i conteggi e gli errori raggruppati. Non mandano mai un messaggio per Foto.
- **Si derogano solo i limiti tecnici.** I passi della pipeline che sono atomici per struttura e non si parlano fra loro, come due job che falliscono ognuno per conto suo, mandano ognuno il proprio messaggio. Dentro un passo solo, o in uno script come quello del server, gli avvisi si raggruppano: lo script del server manda già un messaggio per ogni cambio di stato, con tutti gli allarmi insieme.
- **Un guasto che dura si avvisa due volte**: quando comincia e quando finisce, non a ogni tentativo. Uno store remoto che non risponde all'avvio è già nel messaggio di avvio: la coda delle copie lo considera guasto da subito e non lo riavvisa (#186).

## Opzioni considerate

- **Un messaggio per evento**: è semplice da scrivere, ma su dev ogni riavvio diventa una raffica di messaggi.
- **Tutto su Telegram**: è un solo canale da guardare, ma la notifica non distingue più l'urgente da quello che può aspettare.
- **Raggruppare tutto in un riepilogo periodico**: un guasto arriverebbe con ore di ritardo.
