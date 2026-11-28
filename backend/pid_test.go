package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPidValido(t *testing.T) {
	u := nuovoULID(time.Now())
	for _, s := range []string{"1", "10025", "9999999", u, "01jdxq3m8r0000000000000000"} {
		if !pidValido(s) {
			t.Errorf("%q rifiutato", s)
		}
	}
	for _, s := range []string{"", "12345678", "-1", "1a", "../1", "01JDXQ3M8R0000000000000000", "01jdxq3m8r000000000000000i", "81jdxq3m8r0000000000000000", u + "0"} {
		if pidValido(s) {
			t.Errorf("%q accettato", s)
		}
	}
}

// Un ULID ha 26 caratteri, si ordina come il tempo e due generati insieme sono diversi.
func TestNuovoULID(t *testing.T) {
	t0 := time.UnixMilli(1764000000000)
	a, b := nuovoULID(t0), nuovoULID(t0.Add(time.Millisecond))
	if len(a) != 26 || a >= b || !pidValido(a) {
		t.Errorf("%q, %q", a, b)
	}
	if c, d := nuovoULID(t0), nuovoULID(t0); c == d || c[:10] != d[:10] {
		t.Errorf("stesso millisecondo: %q, %q", c, d)
	}
	// Il prefisso di 10 caratteri è il tempo: per il millisecondo 0 è tutto zero.
	if z := nuovoULID(time.UnixMilli(0)); z[:10] != "0000000000" {
		t.Errorf("tempo zero: %q", z)
	}
}

func TestOrdineCaricamento(t *testing.T) {
	u := nuovoULID(time.Now())
	fs := []*fotoPubblicata{
		{Pid: u, Date: "2026-11-28T10:00:00+01:00"},
		{Pid: "10", Date: "2006-01-01T10:00:00+02:00"},
		{Pid: "9", Date: "2006-01-01T09:30:00+01:00"}, // dopo il 10: 08:30 UTC contro 08:00
		{Pid: "100"},
		{Pid: "2"},
	}
	slices.SortFunc(fs, ordineCaricamento)
	var got []string
	for _, f := range fs {
		got = append(got, f.Pid)
	}
	if want := []string{"10", "9", u, "2", "100"}; !slices.Equal(got, want) {
		t.Errorf("ordine %v, atteso %v", got, want)
	}
}

// #130: una Foto con pid ULID si costruisce, si pubblica a f/<ulid>/ e si ordina per Data di
// caricamento.
func TestBuildFotoULID(t *testing.T) {
	dir, indice := contenutiProva(t)
	u := nuovoULID(time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
	y := "pid: " + u + "\ntitle: Caricata in Gerbillo\nformato: immagine\ndate: \"2026-11-28T13:00:00+01:00\"\ncoppermine: {aid: 14}\n"
	if err := os.WriteFile(filepath.Join(dir, "importazione", "foto", u+".yaml"), []byte(y), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := leggiContenuti(dir, indice, nuovoLivello(dir, ""))
	if err != nil {
		t.Fatal(err)
	}
	// Fra le Foto con la Data viene dopo la 1, del 2006; quelle senza Data vengono dopo tutte.
	if len(c.foto) < 2 || c.foto[0].Pid != "1" || c.foto[1].Pid != u || c.foto[1].Title != "Caricata in Gerbillo" {
		t.Errorf("prime Foto %+v, %+v", c.foto[0], c.foto[1])
	}
	dist := filepath.Join(dir, "dist")
	if err := eseguiBuild(configBuild{contenuti: dir, indice: indice, dist: dist, o: opzioniBuild{base: "/g/"}}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dist, "f", u, "index.html")); err != nil || !strings.Contains(string(b), "Caricata in Gerbillo") {
		t.Errorf("f/%s/: %v", u, err)
	}
}

// #130: nel Backend un pid che non è né cifre né ULID dà 404, non un errore.
func TestPidNonValido404(t *testing.T) {
	r := redazioneProva(t)
	for _, p := range []string{"abc", "12345678", "1.yaml", "%2e%2e", "01JDXQ3M8R0000000000000000", "1/file/x"} {
		w := httptest.NewRecorder()
		r.foto(w, httptest.NewRequest("GET", "/admin/foto/"+p, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: HTTP %d", p, w.Code)
		}
	}
}
