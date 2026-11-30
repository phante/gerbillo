package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// redazioneConVarianti ha una Foto 20 con l'Originale vero in uno store di prova, e la 21 riservata.
func redazioneConVarianti(t *testing.T) (*redazione, string) {
	r := redazioneProva(t)
	store, dirVarianti := t.TempDir(), t.TempDir()
	jpg := jpegConOrientamento(t, 2000, 1000, 1)
	os.MkdirAll(filepath.Join(store, "userpics", "9"), 0o755)
	os.WriteFile(filepath.Join(store, "userpics", "9", "v.jpg"), jpg, 0o644)
	voce := "original: [{store: coppermine, path: userpics/9/v.jpg, sha256: " + impronta(jpg) + "}]\n"
	os.WriteFile(filepath.Join(r.contenuti, "importazione", "foto", "20.yaml"), []byte("pid: 20\nformato: immagine\n"+voce+"coppermine: {aid: 14}\n"), 0o644)
	os.WriteFile(filepath.Join(r.contenuti, "importazione", "foto", "21.yaml"), []byte("pid: 21\nriservata: true\nformato: immagine\n"+voce+"coppermine: {aid: 42}\n"), 0o644)
	r.rigenera = nuovoRigeneratore(storeOriginali{radici: map[string]string{storeCoppermine: store}}, dirVarianti)
	return r, dirVarianti
}

func postVarianti(r *redazione, u *utente, pid string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	soloModeratore(&utenteFinto{u: u}, r.foto)(w, httptest.NewRequest("POST", "/admin/foto/"+pid+"/varianti", nil))
	return w
}

var moderatoreProva = &utente{ID: "forum:3", Nome: "mod", Permessi: []string{permessoUpload, permessoModerate}}

// #138: dopo il clic le Varianti sono nuove e la risposta lo conferma; la scheda ha il pulsante.
func TestRigeneraVarianti(t *testing.T) {
	r, dirVarianti := redazioneConVarianti(t)
	mini := filepath.Join(dirVarianti, "20", "mini.webp")
	os.MkdirAll(filepath.Dir(mini), 0o755)
	os.WriteFile(mini, []byte("vecchia"), 0o644)
	w := postVarianti(r, moderatoreProva, "20")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Varianti rigenerate.") {
		t.Fatalf("HTTP %d: %s", w.Code, w.Body)
	}
	for _, v := range varianti {
		b, err := os.ReadFile(filepath.Join(r.rigenera.varianti, "20", v.nome+".webp"))
		if err != nil || string(b) == "vecchia" || len(b) < 12 || string(b[8:12]) != "WEBP" {
			t.Errorf("%s: %d byte, %v", v.nome, len(b), err)
		}
	}
	g := httptest.NewRecorder()
	soloModeratore(&utenteFinto{u: moderatoreProva}, r.foto)(g, httptest.NewRequest("GET", "/admin/foto/20", nil))
	if !strings.Contains(g.Body.String(), "Rigenera le Varianti") {
		t.Error("scheda senza il pulsante")
	}
}

// Senza Moderatore 403; mentre un'altra è in corso, «riprova fra poco».
func TestRigeneraPermessiEUnaAllaVolta(t *testing.T) {
	r, _ := redazioneConVarianti(t)
	if w := postVarianti(r, &utente{ID: "forum:5", Nome: "nuovo", Permessi: []string{permessoUpload}}, "20"); w.Code != http.StatusForbidden {
		t.Errorf("senza moderate: HTTP %d", w.Code)
	}
	r.rigenera.lock.Lock()
	w := postVarianti(r, moderatoreProva, "20")
	r.rigenera.lock.Unlock()
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "riprova fra poco") {
		t.Errorf("seconda richiesta: HTTP %d: %s", w.Code, w.Body)
	}
}

// Una Foto riservata non ha il pulsante, e la richiesta diretta non genera file.
func TestRigeneraRiservata(t *testing.T) {
	r, dirVarianti := redazioneConVarianti(t)
	if w := postVarianti(r, moderatoreProva, "21"); w.Code != http.StatusForbidden {
		t.Errorf("HTTP %d", w.Code)
	}
	if _, err := os.Stat(filepath.Join(dirVarianti, "21")); err == nil {
		t.Error("file per la Foto riservata")
	}
	g := httptest.NewRecorder()
	soloModeratore(&utenteFinto{u: moderatoreProva}, r.foto)(g, httptest.NewRequest("GET", "/admin/foto/21", nil))
	if strings.Contains(g.Body.String(), "Rigenera le Varianti") {
		t.Error("pulsante sulla Foto riservata")
	}
}

// Se nessuna voce è valida, la risposta lo dice e nomina la voce.
func TestRigeneraSenzaVoceValida(t *testing.T) {
	r, _ := redazioneConVarianti(t)
	os.WriteFile(filepath.Join(r.contenuti, "importazione", "foto", "20.yaml"),
		[]byte("pid: 20\nformato: immagine\noriginal: [{store: coppermine, path: userpics/9/v.jpg, sha256: sbagliata}]\ncoppermine: {aid: 14}\n"), 0o644)
	w := postVarianti(r, moderatoreProva, "20")
	if !strings.Contains(w.Body.String(), "coppermine:userpics/9/v.jpg: impronta diversa") {
		t.Errorf("HTTP %d: %s", w.Code, w.Body)
	}
}
