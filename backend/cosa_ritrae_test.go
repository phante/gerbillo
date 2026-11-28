package main

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// conEntitaVicine: tre Entità attorno alla Foto 1 (46.27, 12.33), una lontana.
func conEntitaVicine(t *testing.T, r *redazione) {
	for nome, punto := range map[string]string{"vicina": "46.272, 12.331", "accanto": "46.2685, 12.3315", "oltre": "46.30, 12.40", "lontana": "45.0, 9.0"} {
		p := filepath.Join(r.contenuti, "entita", "dighe", nome+".yaml")
		os.MkdirAll(filepath.Dir(p), 0o755)
		lat, lon, _ := strings.Cut(punto, ", ")
		os.WriteFile(p, []byte("title: Diga "+nome+"\ngeolocation: {provincia: Belluno, coords: {latitudine: "+lat+", longitudine: "+lon+"}}\n"), 0o644)
	}
	os.WriteFile(filepath.Join(r.contenuti, "arricchimento", "foto", "1.yaml"), []byte("geolocation: {coords: {latitudine: 46.27, longitudine: 12.33}}\n"), 0o644)
}

// #63: una Foto con un Punto propone le Entità vicine, senza lo Slug, e non quelle lontane.
func TestCosaRitraeVicine(t *testing.T) {
	r := redazioneProva(t)
	conEntitaVicine(t, r)
	w := httptest.NewRecorder()
	soloModeratore(&utenteFinto{u: moderatoreProva}, r.foto)(w, httptest.NewRequest("GET", "/admin/foto/1", nil))
	b := w.Body.String()
	for _, atteso := range []string{`<label for="slug">Cosa ritrae?</label>`, "Vicine alla Foto", "Diga vicina · diga · Belluno · 0,2 km", "Diga accanto · diga · Belluno"} {
		if !strings.Contains(b, atteso) {
			t.Errorf("scheda senza %q", atteso)
		}
	}
	if strings.Contains(b, "Diga lontana") || strings.Contains(b, "Diga oltre ·") {
		t.Error("propone un'Entità oltre 5 km o troppo più lontana delle altre")
	}
}

// «Non è nell'elenco» propone prima le simili per nome e per distanza, poi crea e risponde in JSON.
func TestCosaRitraeNonInElenco(t *testing.T) {
	r := redazioneProva(t)
	conEntitaVicine(t, r)
	w := httptest.NewRecorder()
	soloModeratore(&utenteFinto{u: moderatoreProva}, r.paginaEntita)(w, httptest.NewRequest("GET", "/admin/entita/simili?nome=lonta&punto=", nil))
	if !strings.Contains(w.Body.String(), "Diga lontana") {
		t.Errorf("simili per nome: %s", w.Body)
	}
	req := httptest.NewRequest("POST", "/admin/entita/nuova", strings.NewReader(url.Values{"sezione": {"dighe"}, "nome": {"Nuova"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	w = httptest.NewRecorder()
	soloModeratore(&utenteFinto{u: moderatoreProva}, r.paginaEntita)(w, req)
	var s suggerimento
	if err := json.Unmarshal(w.Body.Bytes(), &s); err != nil || s.Value != "dighe/nuova" || s.Text != "Nuova · diga" {
		t.Errorf("risposta %q: %+v, %v", w.Body, s, err)
	}
}
