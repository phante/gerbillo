package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// #128: dalla griglia filtrata alla coda; Salta e Salva portano alla successiva dello stesso
// filtro, e a fine coda si torna all'elenco con gli stessi filtri e un esito.
func TestCodaDaSistemare(t *testing.T) {
	r := redazioneConIndice(t)
	h := soloModeratore(&utenteFinto{u: moderatoreProva}, r.foto)
	get := func(u string) string {
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest("GET", u, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s: HTTP %d", u, w.Code)
		}
		return w.Body.String()
	}
	// s=senza-datazione: 2, 4, 5, 6 e 9, per album e poi per pid.
	elenco := get("/admin/foto/?s=senza-datazione")
	if !strings.Contains(elenco, `href="foto/2?coda=1&amp;s=senza-datazione">Una alla volta`) {
		t.Fatalf("elenco senza «Una alla volta»:\n%s", elenco)
	}
	if strings.Contains(get("/admin/foto/"), "Una alla volta") {
		t.Error("«Una alla volta» senza un «Da sistemare» attivo")
	}
	prima := get("/admin/foto/2?coda=1&s=senza-datazione")
	if !strings.Contains(prima, "1 di 5") || !strings.Contains(prima, `href="foto/4?coda=1&amp;s=senza-datazione&amp;visti=2">Salta`) ||
		!strings.Contains(prima, `href="foto/?s=senza-datazione">← Elenco`) {
		t.Fatalf("prima della coda:\n%s", prima)
	}

	// Salva nella coda: htmx va alla successiva, con la Foto salvata fra le viste.
	v := url.Values{}
	for k, x := range moduloDi(t, r, "4") {
		v.Set(k, x)
	}
	v.Set("datazione", "1990")
	v.Set("impronta", r.impronta("4"))
	v.Set("modulo_completo", "1")
	req := httptest.NewRequest("POST", "/admin/foto/4?coda=1&s=senza-datazione&visti=2", strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	w := httptest.NewRecorder()
	h(w, req)
	if got := w.Header().Get("HX-Redirect"); got != "foto/5?coda=1&s=senza-datazione&visti=2%2C4" {
		t.Errorf("dopo Salva: HTTP %d, HX-Redirect %q", w.Code, got)
	}
	// Il salvataggio avvia un build: finisce prima che il test tolga le cartelle.
	for i := 0; i < 500 && strings.Contains(r.statoBuild(), "in corso"); i++ {
		time.Sleep(10 * time.Millisecond)
	}

	// L'ultima: Salta torna all'elenco con l'esito, e l'elenco lo mostra.
	ultima := get("/admin/foto/9?coda=1&s=senza-datazione&visti=2,4,5,6")
	if !strings.Contains(ultima, "5 di 5") || !strings.Contains(ultima, `href="foto/?coda=finita&amp;s=senza-datazione">Salta`) {
		t.Errorf("ultima della coda:\n%s", ultima)
	}
	if !strings.Contains(get("/admin/foto/?coda=finita&s=senza-datazione"), "Coda finita") {
		t.Error("elenco senza l'esito della coda")
	}
}
