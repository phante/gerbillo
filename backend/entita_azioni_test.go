package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func slugDi(t *testing.T, r *redazione, pid string) []string {
	t.Helper()
	pub, _, _, err := r.fotoDaModificare(pid)
	if err != nil {
		t.Fatal(err)
	}
	return pub.Slug
}

// #71: unire due Entità sposta le Foto con un commit solo, lo Slug tolto diventa un Alias, e
// Annulla riporta indietro.
func TestUnisciEntita(t *testing.T) {
	r := redazioneEntita(t, false)
	os.WriteFile(filepath.Join(r.contenuti, "entita", "dighe", "doppia.yaml"), []byte("title: Doppia\naliases: [dighe/doppia-vecchia]\n"), 0o644)
	os.WriteFile(filepath.Join(r.contenuti, "arricchimento", "foto", "1.yaml"), []byte("slug: [dighe/doppia]\n"), 0o644)
	registra(r.contenuti, ".", "doppia", "")
	prima := quantiCommitDi(t, r)
	w := postEntita(r, "/admin/entita/dighe/pontesei", url.Values{"azione": {"unisci"}, "con": {"dighe/doppia"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("HTTP %d: %s", w.Code, w.Body)
	}
	if s := slugDi(t, r, "1"); !slices.Equal(s, []string{"dighe/pontesei"}) {
		t.Errorf("Foto 1: %v", s)
	}
	f := leggiEntitaFile(t, r, "dighe/pontesei")
	if !slices.Contains(f.Aliases, "dighe/doppia") || !slices.Contains(f.Aliases, "dighe/doppia-vecchia") || esiste(r.fileDiEntita("dighe/doppia")) {
		t.Errorf("Alias %v", f.Aliases)
	}
	if quantiCommitDi(t, r) != prima+1 {
		t.Errorf("commit: %d, attesi %d", quantiCommitDi(t, r), prima+1)
	}
	u, _ := r.entitaUnite()
	if u.rimandi["dighe/doppia"] != "dighe/pontesei" {
		t.Errorf("il vecchio URL non rimanda: %v", u.rimandi)
	}
	ops, _ := r.operazioni()
	if _, err := r.annulla(ops[0].Hash, moderatoreProva); err != nil {
		t.Fatal(err)
	}
	if s := slugDi(t, r, "1"); !slices.Equal(s, []string{"dighe/doppia"}) || !esiste(r.fileDiEntita("dighe/doppia")) {
		t.Errorf("dopo Annulla: Foto 1 %v", s)
	}
}

func quantiCommitDi(t *testing.T, r *redazione) int {
	out, err := r.git("rev-list", "--count", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	n, _ := strconv.Atoi(strings.TrimSpace(out))
	return n
}

// Rinomina: lo Slug cambia, le Foto lo seguono e quello vecchio diventa un Alias.
func TestRinominaEntita(t *testing.T) {
	r := redazioneEntita(t, false)
	w := postEntita(r, "/admin/entita/dighe/pontesei", url.Values{"azione": {"rinomina"}, "slug": {"dighe/pontesei-nuova"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "../dighe/pontesei-nuova" {
		t.Fatalf("HTTP %d, Location %q: %s", w.Code, w.Header().Get("Location"), w.Body)
	}
	if s := slugDi(t, r, "3"); !slices.Equal(s, []string{"dighe/pontesei-nuova"}) {
		t.Errorf("Foto 3: %v", s)
	}
	if f := leggiEntitaFile(t, r, "dighe/pontesei-nuova"); !slices.Contains(f.Aliases, "dighe/pontesei") {
		t.Errorf("Alias %v", f.Aliases)
	}
	if w := postEntita(r, "/admin/entita/dighe/pontesei-nuova", url.Values{"azione": {"rinomina"}, "slug": {"dighe/verzasca"}}); !strings.Contains(w.Body.String(), "già usato") {
		t.Errorf("rinomina su uno Slug occupato: %s", w.Body)
	}
}

// «Crea dall'album» su un album non collegato: un'Entità con le sue Foto, senza da-collegare.
func TestCreaDaAlbum(t *testing.T) {
	r := redazioneConIndice(t)
	g := httptestGet(t, r, "/admin/entita/da-album?a=30")
	if !strings.Contains(g, `value="Varie"`) || !strings.Contains(g, `name="foto.30" value="4"`) || !strings.Contains(g, `name="foto.30" value="5"`) {
		t.Fatalf("anteprima:\n%s", g)
	}
	if !strings.Contains(g, `action="entita/da-album"`) || !strings.Contains(g, `<input type="hidden" name="a" value="30">`) {
		t.Errorf("il modulo non porta l'album:\n%s", g)
	}
	w := postEntita(r, "/admin/entita/da-album", url.Values{"a": {"30"}, "nome.30": {"Diga Varie"}, "sezione.30": {"dighe"}, "foto.30": {"4", "5"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "dighe/diga-varie" {
		t.Fatalf("HTTP %d, Location %q: %s", w.Code, w.Header().Get("Location"), w.Body)
	}
	// La creazione avvia un build: finisce prima che il test tolga le cartelle.
	for i := 0; i < 500 && strings.Contains(r.statoBuild(), "in corso"); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	for _, pid := range []string{"4", "5"} {
		pub, _, _, _ := r.fotoDaModificare(pid)
		if !slices.Contains(pub.Slug, "dighe/diga-varie") || slices.Contains(pub.Tags, "da-collegare") {
			t.Errorf("Foto %s: slug %v, tag %v", pid, pub.Slug, pub.Tags)
		}
	}
}

func httptestGet(t *testing.T, r *redazione, u string) string {
	t.Helper()
	w := httptest.NewRecorder()
	soloModeratore(&utenteFinto{u: moderatoreProva}, r.paginaEntita)(w, httptest.NewRequest("GET", u, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("%s: HTTP %d", u, w.Code)
	}
	return w.Body.String()
}
