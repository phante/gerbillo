# Avvisi Telegram: un messaggio per fase

Deciso il 29/11/2026, durante #186. Vale per tutti i messaggi Telegram: quelli del Backend, gli allarmi del server (`server/gerbillo-dev-aggiorna.sh`) e quelli della pipeline.

Su dev il Backend riparte a ogni deploy. All'avvio mandava tre messaggi: il link di accesso e un avviso per ogni store remoto non configurato. Con più messaggi per ogni riavvio, quello che conta si perde.

## Decisione

- **Una procedura o una fase logicamente unica manda un messaggio solo.** Esempi:
  - i controlli all'avvio: il link di accesso, lo stato degli store e quello che si aggiungerà in futuro;
  - una richiesta di moderazione;
  - il riepilogo del giorno.
  Ogni voce in più è una riga del messaggio, non un messaggio in più.
- **Un messaggio che controlla qualcosa ha una riga per voce, con ✅ o ❌ davanti.** Così si vede subito cosa non va. Il messaggio di avvio è in `backend/avvio.go`.
- **Eccezione: le elaborazioni lunghe in blocco** mandano un messaggio all'inizio e uno alla fine, con i conteggi e gli errori raggruppati. Non mandano mai un messaggio per Foto.
- **Si derogano solo i limiti tecnici.** I passi della pipeline che sono atomici per struttura e non si parlano fra loro, come due job che falliscono ognuno per conto suo, mandano ognuno il proprio messaggio. Dentro un passo solo, o in uno script come quello del server, gli avvisi si raggruppano: lo script del server manda già un messaggio per ogni cambio di stato, con tutti gli allarmi insieme.
- **Un guasto che dura si avvisa due volte**: quando comincia e quando finisce, non a ogni tentativo. Uno store remoto che non risponde all'avvio è già nel messaggio di avvio: la coda delle copie lo considera guasto da subito e non lo riavvisa (#186).

## Opzioni considerate

- **Un messaggio per evento**: è semplice da scrivere, ma su dev ogni riavvio diventa una raffica di messaggi.
- **Raggruppare tutto in un riepilogo periodico**: un guasto arriverebbe con ore di ritardo.
