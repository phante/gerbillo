package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// #46: al massimo 20 Correzioni aperte per utente; l'etichetta sulle Correzioni che aggiungono un
// URL; «rifiuta tutte le aperte»; «Le mie Correzioni» con stato e motivo.
func TestAntispamCorrezioni(t *testing.T) {
	r := redazioneCorrezioni(t)
	for i := range maxCorrezioniAperte {
		if _, err := r.proponi("4", map[string]string{"title": fmt.Sprintf("t%d", i)}, "", nuovoProva); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.proponi("4", map[string]string{"title": "una di troppo"}, "", nuovoProva); err == nil || !strings.Contains(err.Error(), "20 Correzioni aperte") {
		t.Errorf("la 21ª: %v", err)
	}
	if _, err := r.proponi("5", map[string]string{"description": "vedi https://spam.example"}, "", moderatoreProva); err != nil {
		t.Fatal(err)
	}
	tutte, _ := r.correzioni.tutte()
	if tutte[0].AggiungeURL() {
		t.Error("etichetta URL senza URL")
	}
	altro := &utente{ID: "forum:9", Nome: "spam", Permessi: []string{permessoUpload}}
	r.proponi("3", map[string]string{"description": "www.spam.example"}, "", altro)
	tutte, _ = r.correzioni.tutte()
	if !tutte[len(tutte)-1].AggiungeURL() {
		t.Error("niente etichetta su un URL nuovo")
	}
	postCorrezione(r, moderatoreProva, "/admin/correzioni/"+tutte[0].ID, url.Values{"azione": {"rifiuta-tutte"}, "motivo": {"spam"}})
	if n, _ := r.aperteDi("forum:5"); n != 0 {
		t.Errorf("aperte dopo «rifiuta tutte»: %d", n)
	}
	w := postCorrezione(r, nuovoProva, "/admin/correzioni/mie", nil)
	if b := w.Body.String(); strings.Count(b, "<b>rifiutata</b>: spam") != maxCorrezioniAperte || strings.Contains(b, "www.spam") {
		t.Errorf("Le mie Correzioni:\n%s", b)
	}
	if r.quanteInCoda() != 1 {
		t.Errorf("contatore %d", r.quanteInCoda())
	}
}

// Un account cancellato: le sue Correzioni aperte si chiudono come rifiutate.
func TestCorrezioniAccountCancellato(t *testing.T) {
	r := redazioneCorrezioni(t)
	r.proponi("4", map[string]string{"title": "x"}, "", nuovoProva)
	esterno := &utente{ID: "mail:01jdxq3m8r0000000000000000", Nome: "e", Permessi: []string{permessoUpload}}
	r.proponi("4", map[string]string{"title": "y"}, "", esterno)
	r.proponi("4", map[string]string{"title": "z"}, "", &utente{ID: "forum:7", Nome: "c'è", Permessi: []string{permessoUpload}})
	r.verificaAccount(func(id int) (bool, error) { return id != 5, nil }, func(string) bool { return false })
	tutte, _ := r.correzioni.tutte()
	for _, c := range tutte {
		chiusa := c.Autore.ID != "forum:7"
		if (c.Stato == statoRifiutata) != chiusa || (chiusa && c.Motivo != "account cancellato") {
			t.Errorf("%s: %s %q", c.Autore.ID, c.Stato, c.Motivo)
		}
	}
}

// Una coda normale non avvisa; arrivata a sogliaCoda, un Telegram solo. Dopo un riavvio la coda
// lunga è una riga del messaggio di avvio, e non arriva un altro messaggio (ADR 0023).
func TestCodaLunga(t *testing.T) {
	var messaggi []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		messaggi = append(messaggi, req.FormValue("text"))
		w.Write([]byte(`{"ok":true,"result":{"message_id":1}}`))
	}))
	defer s.Close()
	vecchia := apiTelegram
	apiTelegram = s.URL
	defer func() { apiTelegram = vecchia }()
	t.Setenv("GERBILLO_TELEGRAM_TOKEN", "TOK")
	t.Setenv("GERBILLO_TELEGRAM_CHAT_ID", "7")

	r := redazioneCorrezioni(t)
	proponi := func(i int) {
		u := &utente{ID: fmt.Sprintf("forum:%d", 100+i%2), Nome: "x", Permessi: []string{permessoUpload}}
		if _, err := r.proponi("4", map[string]string{"title": fmt.Sprintf("t%d", i)}, "", u); err != nil {
			t.Fatal(err)
		}
	}
	for i := range sogliaCoda - 1 {
		proponi(i)
	}
	if len(messaggi) != 0 {
		t.Fatalf("coda normale: %q", messaggi)
	}
	proponi(sogliaCoda)
	proponi(sogliaCoda + 1)
	if len(messaggi) != 1 || !strings.Contains(messaggi[0], fmt.Sprintf("lunga, %d in attesa", sogliaCoda)) {
		t.Fatalf("coda lunga: %q", messaggi)
	}
	r.codaLunga.Store(false) // un riavvio
	if righe := r.rigaCoda(); len(righe) != 1 || righe[0].ok {
		t.Errorf("riga di avvio %v", righe)
	}
	proponi(sogliaCoda + 2)
	if len(messaggi) != 1 {
		t.Errorf("dopo il riavvio: %q", messaggi)
	}
}
