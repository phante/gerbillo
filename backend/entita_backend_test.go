package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// nominatimFinto risponde come Nominatim per la Valtellina; con giù, non risponde.
func nominatimFinto(t *testing.T, giu bool) *nominatim {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if giu {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.URL.Path != "/reverse" || r.Header.Get("User-Agent") != userAgentNominatim || r.URL.Query().Get("accept-language") != "it" {
			t.Errorf("richiesta: %s %v", r.URL, r.Header)
		}
		w.Write([]byte(`{"address":{"county":"Provincia di Sondrio","state":"Lombardia","country":"Italia"}}`))
	}))
	t.Cleanup(s.Close)
	return &nominatim{base: s.URL, client: s.Client()}
}

func redazioneEntita(t *testing.T, giu bool) *redazione {
	r := redazioneProva(t)
	conEntitaGallery(t, r.contenuti)
	os.MkdirAll(filepath.Join(r.contenuti, "entita", "dighe"), 0o755)
	os.WriteFile(filepath.Join(r.contenuti, "entita", "dighe", "verzasca.yaml"), []byte("title: Verzasca\n"), 0o644)
	if err := registra(r.contenuti, ".", "Entità di prova", ""); err != nil {
		t.Fatal(err)
	}
	r.nominatim = nominatimFinto(t, giu)
	return r
}

func postEntita(r *redazione, percorso string, v url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", percorso, strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	soloModeratore(&utenteFinto{u: moderatoreProva}, r.paginaEntita)(w, req)
	return w
}

func leggiEntitaFile(t *testing.T, r *redazione, slug string) *fileEntitaGallery {
	t.Helper()
	f, err := r.leggiFileEntita(slug)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// #62: una seconda Verzasca prende dighe/verzasca-2; il punto in Valtellina propone Lombardia e
// Sondrio, senza «Provincia di»; spostando il punto un valore a mano non si sovrascrive.
func TestCreaEntita(t *testing.T) {
	r := redazioneEntita(t, false)
	w := postEntita(r, "/admin/entita/nuova", url.Values{"sezione": {"dighe"}, "nome": {"Verzasca"}, "geolocation.coords": {"46.17, 9.87"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "../entita/dighe/verzasca-2" {
		t.Fatalf("HTTP %d, Location %q", w.Code, w.Header().Get("Location"))
	}
	f := leggiEntitaFile(t, r, "dighe/verzasca-2")
	if f.Title != "Verzasca" || f.Geolocation.Regione != "Lombardia" || f.Geolocation.Provincia != "Sondrio" || f.Geolocation.Stato != "Italia" {
		t.Errorf("file: %+v", f.Geolocation)
	}
	if !strings.Contains(gitLog(t, r.contenuti, "%an|%s"), "mod|entità dighe/verzasca-2: creata") {
		t.Errorf("commit: %s", gitLog(t, r.contenuti, "%an|%s"))
	}
	// A mano la provincia; poi il punto si sposta: la provincia resta, Nominatim la propone.
	v := url.Values{"title": {"Verzasca"}, "geolocation.coords": {"46.17, 9.87"}, "stato": {"Italia"}, "regione": {"Lombardia"}, "provincia": {"Valtellina"}}
	postEntita(r, "/admin/entita/dighe/verzasca-2", v)
	v.Set("geolocation.coords", "46.2, 9.9")
	w = postEntita(r, "/admin/entita/dighe/verzasca-2", v)
	if f := leggiEntitaFile(t, r, "dighe/verzasca-2"); f.Geolocation.Provincia != "Valtellina" || !strings.Contains(w.Body.String(), "Nominatim propone «Sondrio»") {
		t.Errorf("provincia %q:\n%s", f.Geolocation.Provincia, w.Body)
	}
}

// Senza Nominatim i campi restano vuoti e il salvataggio riesce.
func TestCreaEntitaSenzaNominatim(t *testing.T) {
	r := redazioneEntita(t, true)
	if w := postEntita(r, "/admin/entita/nuova", url.Values{"sezione": {"centrali"}, "nome": {"Città d'Ossola"}, "geolocation.coords": {"46.1, 8.3"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("HTTP %d: %s", w.Code, w.Body)
	}
	if f := leggiEntitaFile(t, r, "centrali/citta-d-ossola"); f.Geolocation.Regione != "" || f.Geolocation.Coords == nil {
		t.Errorf("file: %+v", f)
	}
}

// Annulla toglie un'Entità appena creata.
func TestAnnullaEntita(t *testing.T) {
	r := redazioneEntita(t, false)
	postEntita(r, "/admin/entita/nuova", url.Values{"sezione": {"opere"}, "nome": {"Galleria"}})
	ops, err := r.operazioni()
	if err != nil || len(ops) == 0 || ops[0].Tipo != "Entità" || len(ops[0].Entita) != 1 || ops[0].Entita[0] != "opere/galleria" {
		t.Fatalf("operazioni %+v, %v", ops, err)
	}
	if _, err := r.annulla(ops[0].Hash, moderatoreProva); err != nil {
		t.Fatal(err)
	}
	if esiste(r.fileDiEntita("opere/galleria")) {
		t.Error("Entità ancora presente dopo Annulla")
	}
}

// L'elenco con «Senza pagina» mostra solo le Entità della Gallery.
func TestElencoEntita(t *testing.T) {
	r := redazioneEntita(t, false)
	get := func(q string) string {
		w := httptest.NewRecorder()
		soloModeratore(&utenteFinto{u: moderatoreProva}, r.paginaEntita)(w, httptest.NewRequest("GET", "/admin/entita/"+q, nil))
		return w.Body.String()
	}
	tutte, senza := get(""), get("?senza-pagina=1")
	if !strings.Contains(tutte, ">Vajont</a>") || !strings.Contains(tutte, ">Pontesei</a>") || !strings.Contains(senza, ">Pontesei</a>") || strings.Contains(senza, ">Vajont</a>") {
		t.Errorf("tutte:\n%s\nsenza pagina:\n%s", tutte, senza)
	}
}

func TestSlugPer(t *testing.T) {
	occupati := map[string]bool{"dighe/verzasca": true, "dighe/verzasca-2": true}
	for nome, atteso := range map[string]string{"Verzasca": "dighe/verzasca-3", "Lago di Ceresole Reale": "dighe/lago-di-ceresole-reale", "Città!": "dighe/citta", "??": "dighe/entita"} {
		if s := slugPer("dighe", nome, func(s string) bool { return occupati[s] }); s != atteso || !slugValido(s) {
			t.Errorf("%q: %q, atteso %q", nome, s, atteso)
		}
	}
}

// Il filtro «Senza pagina» è del Backend: non compare mai nella Gallery pubblica.
func TestSenzaPaginaFuoriDaDist(t *testing.T) {
	r := redazioneEntita(t, false)
	dist := filepath.Join(t.TempDir(), "dist")
	if err := eseguiBuild(configBuild{contenuti: r.contenuti, indice: r.indice, dist: dist, o: opzioniBuild{base: "/g/"}}); err != nil {
		t.Fatal(err)
	}
	filepath.WalkDir(dist, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if b, _ := os.ReadFile(p); strings.Contains(string(b), "Senza pagina") || strings.Contains(string(b), "senza-pagina") {
				t.Errorf("%s contiene il filtro «Senza pagina»", p)
			}
		}
		return nil
	})
}
