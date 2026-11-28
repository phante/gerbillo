package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

var (
	nuovoProva     = &utente{ID: "forum:5", Nome: "nuovo", Permessi: []string{permessoUpload}}
	unlimitedProva = &utente{ID: "forum:25", Nome: "Mario", Permessi: []string{permessoUpload, permessoUploadUnmoderated}}
)

func redazioneCorrezioni(t *testing.T) *redazione {
	r := redazioneProva(t)
	r.correzioni = &archivioCorrezioni{dir: t.TempDir()}
	return r
}

func postCorrezione(r *redazione, u *utente, percorso string, v url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", percorso, strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	conPermesso(&utenteFinto{u: u}, permessoUpload, r.paginaCorrezioni)(w, req)
	return w
}

// #45: un utente con la coda propone; il Moderatore approva un campo ritoccato, con un commit che
// ha per autore chi propone, per committer il Moderatore e l'id nel trailer.
func TestCorrezioneInCoda(t *testing.T) {
	r := redazioneCorrezioni(t)
	w := postCorrezione(r, nuovoProva, "/admin/correzioni/nuova?pid=4", url.Values{"title": {"Diga di Grezzo"}, "fonte": {"Archivio"}})
	if !strings.Contains(w.Body.String(), "è in coda") {
		t.Fatalf("proposta: %s", w.Body)
	}
	prima := quantiCommitDi(t, r)
	tutte, _ := r.correzioni.tutte()
	if len(tutte) != 1 || tutte[0].Campi["title"].A != "Diga di Grezzo" || tutte[0].Autore.ID != "forum:5" || quantiCommitDi(t, r) != prima {
		t.Fatalf("Correzione %+v", tutte)
	}
	c := tutte[0]
	// Il titolo cambia nel frattempo: la coda lo segnala.
	m := moduloDi(t, r, "4")
	m["title"] = "Cambiato"
	r.salva("4", r.impronta("4"), m, moderatoreProva)
	coda, _ := r.coda()
	if len(coda) != 1 || len(coda[0].Correzioni) != 1 || !coda[0].Correzioni[0].Campi[0].Cambiato {
		t.Fatalf("coda %+v", coda)
	}
	w = postCorrezione(r, moderatoreProva, "/admin/correzioni/"+c.ID, url.Values{"azione": {"approva"}, "approva": {"title"},
		"valore.title": {"Diga di Grezzo (BL)"}, "valore.fonte": {"Archivio"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("approva: HTTP %d: %s", w.Code, w.Body)
	}
	if pub, _, _, _ := r.fotoDaModificare("4"); pub.Title != "Diga di Grezzo (BL)" || pub.Fonte != "" {
		t.Errorf("Foto 4: %q, fonte %q", pub.Title, pub.Fonte)
	}
	if l := gitLog(t, r.contenuti, "%an|%cn|%B"); !strings.HasPrefix(l, "nuovo|mod|foto 4: title") || !strings.Contains(l, "Correzione: "+c.ID) {
		t.Errorf("commit: %s", l)
	}
	if c, _ = r.correzioni.leggi(c.ID); c.Stato != statoApprovata || c.Moderatore != "mod" {
		t.Errorf("dopo l'approvazione: %+v", c)
	}
}

// Il rifiuto tiene la Correzione con il motivo.
func TestCorrezioneRifiutata(t *testing.T) {
	r := redazioneCorrezioni(t)
	postCorrezione(r, nuovoProva, "/admin/correzioni/nuova?pid=4", url.Values{"title": {"Spam"}})
	tutte, _ := r.correzioni.tutte()
	postCorrezione(r, moderatoreProva, "/admin/correzioni/"+tutte[0].ID, url.Values{"azione": {"rifiuta"}, "motivo": {"spam"}, "motivo_libero": {"link pubblicitario"}})
	if c, _ := r.correzioni.leggi(tutte[0].ID); c.Stato != statoRifiutata || c.Motivo != "spam link pubblicitario" {
		t.Errorf("%+v", c)
	}
	if coda, _ := r.coda(); len(coda) != 0 {
		t.Errorf("ancora in coda: %+v", coda)
	}
}

// Gallery unlimited sulle proprie Foto salva subito; sulle altre passa dalla coda. Chi non è
// Moderatore non vede la coda.
func TestCorrezioneSenzaCoda(t *testing.T) {
	r := redazioneCorrezioni(t)
	if w := postCorrezione(r, unlimitedProva, "/admin/correzioni/nuova?pid=1", url.Values{"title": {"Mia diga"}}); !strings.Contains(w.Body.String(), "Salvato") {
		t.Fatalf("propria: %s", w.Body)
	}
	if pub, _, _, _ := r.fotoDaModificare("1"); pub.Title != "Mia diga" {
		t.Errorf("Foto 1: %q", pub.Title)
	}
	if w := postCorrezione(r, unlimitedProva, "/admin/correzioni/nuova?pid=4", url.Values{"title": {"Altrui"}}); !strings.Contains(w.Body.String(), "in coda") {
		t.Errorf("altrui: %s", w.Body)
	}
	w := httptest.NewRecorder()
	conPermesso(&utenteFinto{u: nuovoProva}, permessoUpload, r.paginaCorrezioni)(w, httptest.NewRequest("GET", "/admin/correzioni/", nil))
	if w.Code != http.StatusForbidden {
		t.Errorf("coda a chi non è Moderatore: HTTP %d", w.Code)
	}
}
