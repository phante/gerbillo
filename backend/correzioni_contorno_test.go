package main

import (
	"fmt"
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
