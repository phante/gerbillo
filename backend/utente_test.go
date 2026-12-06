package main

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// utenteFinto riconosce sempre lo stesso utente, o nessuno.
type utenteFinto struct {
	u       *utente
	accessi int
}

func (f *utenteFinto) Utente(*http.Request) *utente { return f.u }
func (f *utenteFinto) Accedi(w http.ResponseWriter, _ *http.Request) {
	f.accessi++
	w.WriteHeader(http.StatusUnauthorized)
}
func (f *utenteFinto) Esci(http.ResponseWriter, *http.Request) { f.u = nil }

// La password inviata riporta l'id del messaggio, che poi si cancella dalla stessa chat.
func TestTelegramMandaECancella(t *testing.T) {
	var cancellato, chat string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/botTOK/sendMessage":
			w.Write([]byte(`{"ok":true,"result":{"message_id":42}}`))
		case "/botTOK/deleteMessage":
			cancellato, chat = r.FormValue("message_id"), r.FormValue("chat_id")
		default:
			t.Errorf("percorso inatteso: %s", r.URL.Path)
		}
	}))
	defer s.Close()
	vecchia := apiTelegram
	apiTelegram = s.URL
	defer func() { apiTelegram = vecchia }()
	conConfig(t, "", map[string]string{"telegram.token": "TOK", "telegram.chat_id": "7"})

	id, err := telegram("ciao")
	if err != nil || id != 42 {
		t.Fatalf("telegram = %d, %v", id, err)
	}
	if err := telegramCancella(id); err != nil {
		t.Fatal(err)
	}
	if cancellato != "42" || chat != "7" {
		t.Errorf("cancellato %q dalla chat %q", cancellato, chat)
	}
}

func TestSoloModeratore(t *testing.T) {
	var visto *utente
	pagina := func(w http.ResponseWriter, r *http.Request) { visto = utenteDi(r) }
	casi := []struct {
		nome   string
		u      *utente
		codice int
	}{
		{"ospite", nil, http.StatusUnauthorized},
		{"utente registrato", &utente{ID: "forum:7", Nome: "nuovo", Permessi: []string{permessoUpload}}, http.StatusForbidden},
		{"moderatore globale", &utente{ID: "forum:8", Nome: "mod", Permessi: []string{permessoUpload, permessoModerate}}, http.StatusOK},
		{"admin", &utente{ID: "forum:2", Nome: "admin", Permessi: []string{permessoUpload, permessoModerate, permessoAdmin}}, http.StatusOK},
	}
	for _, c := range casi {
		visto = nil
		f := &utenteFinto{u: c.u}
		w := httptest.NewRecorder()
		soloModeratore(f, pagina)(w, httptest.NewRequest("GET", "/admin/", nil))
		if w.Code != c.codice {
			t.Errorf("%s: HTTP %d, atteso %d", c.nome, w.Code, c.codice)
		}
		if (c.codice == http.StatusOK) != (visto == c.u && visto != nil) {
			t.Errorf("%s: la pagina ha visto %+v", c.nome, visto)
		}
		if (c.u == nil) != (f.accessi == 1) {
			t.Errorf("%s: Accedi chiamato %d volte", c.nome, f.accessi)
		}
	}
}

// #141: con il token giusto si entra e si torna a un URL senza token; sbagliato o assente no.
func TestLinkAnteprima(t *testing.T) {
	l := &linkAnteprima{token: "segreto", gruppi: gruppiProva(t)}
	for _, q := range []string{"", "?t=", "?t=sbagliato", "?t=segret"} {
		w := httptest.NewRecorder()
		l.accedi(w, httptest.NewRequest("GET", "/admin/accedi"+q, nil))
		if w.Code != http.StatusNotFound || len(w.Result().Cookies()) != 0 {
			t.Errorf("%q: HTTP %d, cookie %v", q, w.Code, w.Result().Cookies())
		}
	}
	w := httptest.NewRecorder()
	l.accedi(w, httptest.NewRequest("GET", "/admin/accedi?t=segreto", nil))
	if w.Code != http.StatusSeeOther || strings.Contains(w.Header().Get("Location"), "segreto") {
		t.Fatalf("HTTP %d, Location %q", w.Code, w.Header().Get("Location"))
	}
	accesso := w.Result().Cookies()[0]
	// Il link si riusa: l'anteprima di Telegram non lo consuma.
	w = httptest.NewRecorder()
	l.accedi(w, httptest.NewRequest("GET", "/admin/accedi?t=segreto", nil))
	if w.Code != http.StatusSeeOther {
		t.Errorf("seconda apertura: HTTP %d", w.Code)
	}

	r := httptest.NewRequest("GET", "/admin/", nil)
	r.AddCookie(&http.Cookie{Name: cookieAnteprima, Value: "admin"})
	if l.Utente(r) != nil {
		t.Error("scelta senza accesso riconosciuta")
	}
	w = httptest.NewRecorder()
	l.Accedi(w, r)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "Entra in Gerbillo") {
		t.Errorf("Accedi senza accesso: HTTP %d: %s", w.Code, w.Body)
	}
	falso := httptest.NewRequest("GET", "/admin/", nil)
	falso.AddCookie(&http.Cookie{Name: cookieAccesso, Value: "sbagliato"})
	falso.AddCookie(&http.Cookie{Name: cookieAnteprima, Value: "admin"})
	if l.Utente(falso) != nil {
		t.Error("cookie di accesso falso riconosciuto")
	}
	r.AddCookie(accesso)
	if u := l.Utente(r); u == nil || u.ID != "forum:"+idAdminAnteprima {
		t.Errorf("con accesso e scelta: %+v", u)
	}
}

// #44: con preview_link su dev valgono sia il forum sia il link; Esci chiude anche il forum.
func TestLinkAnteprimaConBridge(t *testing.T) {
	b, _, _ := bridgeFinto(t, http.StatusOK, rispostaModeratore)
	l := &linkAnteprima{token: "segreto", gruppi: gruppiProva(t), bridge: b}
	if u := l.Utente(richiestaForum()); u == nil || u.ID != "forum:8" {
		t.Fatalf("dal forum: %+v", u)
	}
	r := httptest.NewRequest("GET", "/admin/", nil)
	r.AddCookie(&http.Cookie{Name: cookieAccesso, Value: "segreto"})
	r.AddCookie(&http.Cookie{Name: cookieAnteprima, Value: "admin"})
	if u := l.Utente(r); u == nil || u.ID != "forum:"+idAdminAnteprima {
		t.Errorf("dal link: %+v", u)
	}
	l.Esci(httptest.NewRecorder(), richiestaForum())
	if _, ok := b.sessioni["abc"]; ok {
		t.Error("Esci non ha chiuso la sessione del forum")
	}
}

// Con il bridge la rotta del link non esiste; con l'anteprima sì.
func TestRottaAccedi(t *testing.T) {
	for _, c := range []struct {
		uc     utenteCorrente
		codice int
	}{{nuovoBridge("http://127.0.0.1:1/", "", "phpbb3_x", nil), http.StatusUnauthorized}, {&linkAnteprima{token: "x"}, http.StatusSeeOther}} {
		mux := http.NewServeMux()
		rotteBackend(mux, c.uc, nil)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/admin/accedi?t=x", nil))
		if w.Code != c.codice {
			t.Errorf("%T: HTTP %d, atteso %d", c.uc, w.Code, c.codice)
		}
	}
}

// #66: dopo il link si sceglie con chi entrare, e i permessi seguono la scelta.
func TestSceltaAnteprima(t *testing.T) {
	l := &linkAnteprima{token: "segreto", gruppi: gruppiProva(t)}
	accesso := &http.Cookie{Name: cookieAccesso, Value: "segreto"}
	r := httptest.NewRequest("GET", "/admin/", nil)
	r.AddCookie(accesso)
	if l.Utente(r) != nil {
		t.Error("utente riconosciuto prima della scelta")
	}
	w := httptest.NewRecorder()
	l.Accedi(w, r)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Utente senza coda") {
		t.Errorf("pagina di scelta: HTTP %d: %s", w.Code, w.Body)
	}

	for _, c := range []struct {
		chiave     string
		moderatore bool
		gruppo     string
	}{{"admin", true, "Amministratori"}, {"moderatore", true, "Moderatori"}, {"unlimited", false, "Gallery unlimited"}, {"nuovo", false, "Utenti del forum"}} {
		post := httptest.NewRequest("POST", "/admin/foto/?x=1", strings.NewReader(campoAnteprima+"="+c.chiave))
		post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		post.AddCookie(accesso)
		w := httptest.NewRecorder()
		l.Accedi(w, post)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "?x=1" {
			t.Fatalf("%s: HTTP %d, Location %q", c.chiave, w.Code, w.Header().Get("Location"))
		}
		g := httptest.NewRequest("GET", "/admin/", nil)
		g.AddCookie(accesso)
		g.AddCookie(w.Result().Cookies()[0])
		u := l.Utente(g)
		if u == nil || u.Moderatore() != c.moderatore || !slices.Contains(u.Gruppi, c.gruppo) {
			t.Errorf("%s: utente %+v", c.chiave, u)
		}
	}

	// Una scelta che non esiste non entra.
	r.AddCookie(&http.Cookie{Name: cookieAnteprima, Value: "root"})
	if u := l.Utente(r); u != nil {
		t.Errorf("scelta inventata: %+v", u)
	}
}

// #66: chi non è Moderatore vede con chi è entrato, con il nome sottoposto a escape.
func TestNonModeratore(t *testing.T) {
	w := httptest.NewRecorder()
	u := &utente{ID: "forum:7", Nome: "<b>x", Gruppi: []string{"Gallery unlimited"}, Permessi: []string{permessoUpload, permessoUploadUnmoderated}}
	soloModeratore(&utenteFinto{u: u}, func(http.ResponseWriter, *http.Request) {})(w, httptest.NewRequest("GET", "/admin/foto/8", nil))
	if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "<b>x") ||
		!strings.Contains(w.Body.String(), "Gallery unlimited") || !strings.Contains(w.Body.String(), `href="esci"`) {
		t.Errorf("HTTP %d: %s", w.Code, w.Body)
	}
}

// Dietro nginx il Backend non vede il prefisso /gerbillo/: il redirect deve essere relativo.
func TestConBarra(t *testing.T) {
	for in, out := range map[string]string{"/admin": "admin/", "/admin/foto": "foto/"} {
		w := httptest.NewRecorder()
		conBarra(w, httptest.NewRequest("GET", in, nil))
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != out {
			t.Errorf("%s: HTTP %d, Location %q", in, w.Code, w.Header().Get("Location"))
		}
	}
}

// #58: il cookie segnale va ai Moderatori, non agli altri, ed esci lo toglie.
func TestCookieModeratore(t *testing.T) {
	pagina := func(http.ResponseWriter, *http.Request) {}
	for _, c := range []struct {
		u         *utente
		segnalato bool
	}{{nil, false}, {&utente{ID: "forum:7", Permessi: []string{permessoUpload}}, false}, {&utente{ID: "forum:8", Permessi: []string{permessoUpload, permessoModerate}}, true}} {
		w := httptest.NewRecorder()
		soloModeratore(&utenteFinto{u: c.u}, pagina)(w, httptest.NewRequest("GET", "/admin/", nil))
		if got := strings.Contains(w.Header().Get("Set-Cookie"), cookieModeratore+"=1; Path=/"); got != c.segnalato {
			t.Errorf("%+v: Set-Cookie %q", c.u, w.Header().Get("Set-Cookie"))
		}
	}
	w := httptest.NewRecorder()
	f := &utenteFinto{u: &utente{ID: "forum:8"}}
	esci(f)(w, httptest.NewRequest("GET", "/admin/esci", nil))
	if !strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0") || f.u != nil || w.Code != http.StatusSeeOther || w.Header().Get("Location") != "../" {
		t.Errorf("esci: HTTP %d verso %q, %q, utente %+v", w.Code, w.Header().Get("Location"), w.Header().Get("Set-Cookie"), f.u)
	}
}

// Un errore di rete non porta nel testo l'URL della Bot API, che contiene il token (#93).
func TestTelegramErroreSenzaToken(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	s.Close() // nessuno risponde
	vecchio := apiTelegram
	apiTelegram = s.URL
	t.Cleanup(func() { apiTelegram = vecchio })
	conConfig(t, "", map[string]string{"telegram.token": "SEGRETO", "telegram.chat_id": "1"})
	if _, err := telegram("ciao"); err == nil || strings.Contains(err.Error(), "SEGRETO") {
		t.Errorf("errore: %v", err)
	}
}
