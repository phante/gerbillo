package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const rispostaModeratore = `{"v":2,"authenticated":true,"user_id":8,"username":"mod","group_ids":[2,4],"email":"mod@example.org"}`

// bridgeFinto è un controller che dà sempre la stessa risposta e conta le chiamate.
func bridgeFinto(t *testing.T, codice int, risposta string) (*bridgeForum, *int, *string) {
	t.Helper()
	chiamate, cookie := 0, ""
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chiamate++
		cookie = r.Header.Get("Cookie")
		w.WriteHeader(codice)
		w.Write([]byte(risposta))
	}))
	t.Cleanup(s.Close)
	return nuovoBridge(s.URL, "https://forum/ucp.php?mode=login", "phpbb3_x", gruppiProva(t)), &chiamate, &cookie
}

func richiestaForum() *http.Request {
	r := httptest.NewRequest("GET", "/admin/", nil)
	r.Header.Set("Cookie", "phpbb3_x_u=8; phpbb3_x_k=segreta; phpbb3_x_sid=abc")
	return r
}

func TestBridgeRiconosceUtenteEGruppi(t *testing.T) {
	b, chiamate, cookie := bridgeFinto(t, http.StatusOK, rispostaModeratore)
	u := b.Utente(richiestaForum())
	if u == nil || u.ID != "forum:8" || u.Email != "mod@example.org" || u.Nome != "mod" || !u.Moderatore() {
		t.Fatalf("utente %+v", u)
	}
	if !strings.Contains(*cookie, "phpbb3_x_sid=abc") || strings.Contains(*cookie, "_k=") {
		t.Errorf("cookie inviati al bridge: %q", *cookie)
	}
	// La sessione del Backend evita altre chiamate, finché non scade.
	b.Utente(richiestaForum())
	if *chiamate != 1 {
		t.Errorf("%d chiamate con la sessione valida", *chiamate)
	}
	b.sessioni["abc"] = sessioneBackend{u, time.Now().Add(-time.Second)}
	b.Utente(richiestaForum())
	if *chiamate != 2 {
		t.Errorf("%d chiamate con la sessione scaduta", *chiamate)
	}
	// Uscendo la sessione del Backend sparisce.
	b.Esci(nil, richiestaForum())
	if _, ok := b.sessioni["abc"]; ok {
		t.Error("Esci non ha tolto la sessione")
	}
}

func TestBridgeOspite(t *testing.T) {
	for _, c := range []struct {
		nome     string
		codice   int
		risposta string
	}{
		{"ospite", http.StatusOK, `{"v":2,"authenticated":false,"user_id":1,"username":"","group_ids":[],"email":""}`},
		{"versione sconosciuta", http.StatusOK, strings.Replace(rispostaModeratore, `"v":2`, `"v":1`, 1)},
		{"errore HTTP", http.StatusForbidden, rispostaModeratore},
		{"redirect", http.StatusFound, rispostaModeratore},
		{"non JSON", http.StatusOK, "<html>"},
	} {
		b, _, _ := bridgeFinto(t, c.codice, c.risposta)
		if u := b.Utente(richiestaForum()); u != nil {
			t.Errorf("%s: utente %+v", c.nome, u)
		}
		if len(b.sessioni) != 0 {
			t.Errorf("%s: sessione creata", c.nome)
		}
	}
}

func TestBridgeNonRisponde(t *testing.T) {
	b, _, _ := bridgeFinto(t, http.StatusOK, rispostaModeratore)
	b.url = "http://127.0.0.1:1/"
	if u := b.Utente(richiestaForum()); u != nil {
		t.Errorf("utente %+v", u)
	}
}

func TestBridgeSenzaSessioneDelForum(t *testing.T) {
	b, chiamate, _ := bridgeFinto(t, http.StatusOK, rispostaModeratore)
	if u := b.Utente(httptest.NewRequest("GET", "/admin/", nil)); u != nil || *chiamate != 0 {
		t.Errorf("utente %+v, %d chiamate", u, *chiamate)
	}
}

func TestBridgeAccedi(t *testing.T) {
	b, _, _ := bridgeFinto(t, http.StatusOK, "")
	w := httptest.NewRecorder()
	b.Accedi(w, httptest.NewRequest("GET", "/admin/", nil))
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "ucp.php?mode=login") {
		t.Errorf("HTTP %d: %s", w.Code, w.Body)
	}
}

// #120: con due cookie …_sid vale quello del forum configurato, anche se arriva per secondo.
func TestBridgeSidDelForum(t *testing.T) {
	b, chiamate, _ := bridgeFinto(t, http.StatusOK, rispostaModeratore)
	r := httptest.NewRequest("GET", "/admin/", nil)
	r.Header.Set("Cookie", "altro_sid=fisso; phpbb3_x_u=8; phpbb3_x_sid=abc")
	if b.sidForum(r) != "abc" {
		t.Fatalf("sid %q", b.sidForum(r))
	}
	b.Utente(r)
	// Esce dal forum e ne entra un altro: il sid cambia, l'altro cookie no.
	r2 := httptest.NewRequest("GET", "/admin/", nil)
	r2.Header.Set("Cookie", "altro_sid=fisso; phpbb3_x_u=9; phpbb3_x_sid=def")
	b.Utente(r2)
	if *chiamate != 2 {
		t.Errorf("chiamate al bridge: %d, attese 2", *chiamate)
	}
	solo := httptest.NewRequest("GET", "/admin/", nil)
	solo.Header.Set("Cookie", "altro_sid=fisso")
	if b.sidForum(solo) != "" {
		t.Error("cookie _sid di un'altra applicazione usato come sessione")
	}
}

// Esci chiude anche la sessione del forum: manda al controller sid e chiave del «ricordami» nel
// corpo, non come cookie, all'azione esci accanto a utente.
func TestBridgeEsci(t *testing.T) {
	var percorso, corpo, cookie string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		percorso, cookie = r.URL.Path, r.Header.Get("Cookie")
		r.ParseForm()
		corpo = r.PostForm.Encode()
		w.Write([]byte(`{"v":2,"uscito":true}`))
	}))
	t.Cleanup(s.Close)
	b := nuovoBridge(s.URL+"/app.php/gerbillo/utente", "", "phpbb3_x", gruppiProva(t))
	b.sessioni["abc"] = sessioneBackend{&utente{ID: "forum:8"}, time.Now().Add(time.Hour)}
	b.Esci(nil, richiestaForum())
	if percorso != "/app.php/gerbillo/esci" || corpo != "k=segreta&sid=abc" || cookie != "" {
		t.Errorf("esci: %s %q, cookie %q", percorso, corpo, cookie)
	}
	if _, ok := b.sessioni["abc"]; ok {
		t.Error("la sessione del Backend resta")
	}
}
