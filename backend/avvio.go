package main

// Messaggio di avvio: uno solo su Telegram, con quello che l'admin deve sapere appena il Backend
// parte, il link di accesso dell'anteprima e gli store degli Originali. Una riga per voce, con ✅
// o ❌ davanti: una voce nuova è una riga in più, non un messaggio in più.

import (
	"fmt"
	"html"
	"log"
	"strings"
)

// rigaAvvio è una voce del messaggio di avvio. testo è HTML già sicuro.
type rigaAvvio struct {
	ok    bool
	testo string
}

// messaggioAvvio mette insieme il messaggio: link è "" con il bridge (produzione).
func messaggioAvvio(link string, righe []rigaAvvio) string {
	titolo := "Gerbillo"
	if link != "" {
		titolo += " dev"
		righe = append([]rigaAvvio{{true, fmt.Sprintf(`<a href="%s">Entra nel Backend</a>, vale fino al prossimo riavvio`, html.EscapeString(link))}}, righe...)
	}
	t := []string{fmt.Sprintf("%s %s@%s avviato", titolo, html.EscapeString(branch), commit)}
	for _, r := range righe {
		segno := "❌"
		if r.ok {
			segno = "✅"
		}
		t = append(t, segno+" "+r.testo)
	}
	return strings.Join(t, "\n")
}

// mandaAvvio manda il messaggio di avvio.
func mandaAvvio(link string, righe []rigaAvvio) {
	id, err := telegram(messaggioAvvio(link, righe))
	if err != nil {
		// shortcut: senza Telegram (in locale e negli e2e) il link va nel log, che legge e2e/accesso.ts.
		log.Printf("telegram: %v; accesso: %s", err, link)
		return
	}
	// Questa riga la legge gerbillo-dev-aggiorna.sh: al deploy cancella il messaggio del container
	// vecchio, il cui link non vale più.
	log.Printf("telegram message_id=%d", id)
}
