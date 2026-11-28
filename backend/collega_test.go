package main

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// redazioneCollega: sul sito c'è dighe/ca-selva; nella Gallery dighe/selva-vecchia, a 1 km, con
// la Foto 1.
func redazioneCollega(t *testing.T) *redazione {
	r := redazioneEntita(t, false)
	os.WriteFile(r.indice, []byte(`[{"slug":"dighe/vajont","title":"Vajont"},`+
		`{"slug":"dighe/ca-selva","title":"Ca' Selva","geolocation":{"regione":"Friuli-Venezia Giulia","coords":{"latitudine":46.29,"longitudine":12.82}}}]`), 0o644)
	os.WriteFile(filepath.Join(r.contenuti, "entita", "dighe", "selva-vecchia.yaml"),
		[]byte("title: Ca' Selva\ngeolocation: {coords: {latitudine: 46.295, longitudine: 12.83}}\n"), 0o644)
	os.WriteFile(filepath.Join(r.contenuti, "arricchimento", "foto", "1.yaml"), []byte("slug: [dighe/selva-vecchia]\n"), 0o644)
	registra(r.contenuti, ".", "selva", "")
	return r
}

// #72: una pagina del sito con nome simile entro 5 km è proposta nella scheda; Collega dà lo
// Slug a tutte le Foto con un commit solo, il vecchio URL rimanda al nuovo, e Annulla riporta indietro.
func TestCollegaAlSito(t *testing.T) {
	r := redazioneCollega(t)
	if b := httptestGet(t, r, "/admin/entita/dighe/selva-vecchia"); !strings.Contains(b, "<code>dighe/ca-selva</code>") || !strings.Contains(b, `value="collega"`) {
		t.Fatalf("scheda senza la proposta:\n%s", b)
	}
	prima := quantiCommitDi(t, r)
	w := postEntita(r, "/admin/entita/dighe/selva-vecchia", url.Values{"azione": {"collega"}, "con": {"dighe/ca-selva"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("HTTP %d: %s", w.Code, w.Body)
	}
	if s := slugDi(t, r, "1"); !slices.Equal(s, []string{"dighe/ca-selva"}) || quantiCommitDi(t, r) != prima+1 {
		t.Errorf("Foto 1 %v, commit %d", s, quantiCommitDi(t, r)-prima)
	}
	u, _ := r.entitaUnite()
	if u.rimandi["dighe/selva-vecchia"] != "dighe/ca-selva" {
		t.Errorf("il vecchio URL non rimanda: %v", u.rimandi)
	}
	ops, _ := r.operazioni()
	if _, err := r.annulla(ops[0].Hash, moderatoreProva); err != nil {
		t.Fatal(err)
	}
	if s := slugDi(t, r, "1"); !slices.Equal(s, []string{"dighe/selva-vecchia"}) {
		t.Errorf("dopo Annulla: %v", s)
	}
}

// Senza Punto la proposta vale solo se il nome è certo; oltre 5 km no.
func TestProposteSitoLontane(t *testing.T) {
	sito := entita{Slug: "dighe/ca-selva", Title: "Ca' Selva"}
	sito.Geolocation.Coords = &struct {
		Latitudine  float64 `json:"latitudine"`
		Longitudine float64 `json:"longitudine"`
		Zoom        int     `json:"zoom,omitempty"`
	}{46.29, 12.82, 0}
	lontana := entita{Slug: "dighe/x", Title: "Ca' Selva", Draft: true}
	lontana.Geolocation.Coords = &struct {
		Latitudine  float64 `json:"latitudine"`
		Longitudine float64 `json:"longitudine"`
		Zoom        int     `json:"zoom,omitempty"`
	}{45.0, 9.0, 0}
	if p := proposteSito(lontana, []entita{sito, lontana}); len(p) != 0 {
		t.Errorf("oltre 5 km: %+v", p)
	}
	senzaPunto := entita{Slug: "dighe/y", Title: "Ca' Selva", Draft: true}
	if p := proposteSito(senzaPunto, []entita{sito}); len(p) != 1 {
		t.Errorf("nome certo senza Punto: %+v", p)
	}
}

// Stesso Slug: il file della Gallery che il sito rende superfluo si toglie dall'elenco.
func TestTogliSuperfluo(t *testing.T) {
	r := redazioneEntita(t, false)
	if b := httptestGet(t, r, "/admin/entita/"); !strings.Contains(b, `value="dighe/vajont">Togli il file`) {
		t.Fatalf("elenco senza il file superfluo:\n%s", b)
	}
	w := postEntita(r, "/admin/entita/", url.Values{"togli": {"dighe/vajont"}})
	if w.Code != http.StatusSeeOther || esiste(r.fileDiEntita("dighe/vajont")) {
		t.Errorf("HTTP %d: il file c'è ancora", w.Code)
	}
	if w := postEntita(r, "/admin/entita/", url.Values{"togli": {"dighe/pontesei"}}); !strings.Contains(w.Body.String(), "non è superfluo") {
		t.Errorf("tolto un file non superfluo: %s", w.Body)
	}
}
