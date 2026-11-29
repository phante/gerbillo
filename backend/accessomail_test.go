package main

import (
	"bytes"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

type postinoFinto struct {
	mail []string // «destinatario\ntesto»
	err  error
}

func (p *postinoFinto) manda(a, _, testo string) error {
	p.mail = append(p.mail, a+"\n"+testo)
	return p.err
}

var reLink = regexp.MustCompile(`admin/entra/link\?t=([A-Za-z0-9_-]+)`)

func (p *postinoFinto) token(t *testing.T) string {
	t.Helper()
	if len(p.mail) == 0 {
		t.Fatal("nessuna mail")
	}
	m := reLink.FindStringSubmatch(p.mail[len(p.mail)-1])
	if m == nil {
		t.Fatalf("mail senza link: %s", p.mail[len(p.mail)-1])
	}
	return m[1]
}

func accessoProva(t *testing.T) (*accessoMail, *postinoFinto, *time.Time) {
	p := &postinoFinto{}
	ora := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	m := &accessoMail{postino: p, base: "https://dev.progettodighe.it/gerbillo/", gruppi: gruppiProva(t), dirUtenti: t.TempDir(),
		fileSessioni: filepath.Join(t.TempDir(), "sessioni-mail.json"), durata: 120 * time.Hour, perIndirizzo: 3, perIP: 10,
		ora: func() time.Time { return ora }}
	return m.avvia(), p, &ora
}

func chiedi(m *accessoMail, email, ip string) string {
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/admin/entra", strings.NewReader(url.Values{"email": {email}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("X-Real-IP", ip)
	m.entra(w, r)
	return w.Body.String()
}

func entraCol(m *accessoMail, metodo, token string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(metodo, "/admin/entra/link?t="+url.QueryEscape(token), strings.NewReader(url.Values{"t": {token}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	m.link(w, r)
	return w
}

// #142: la GET del link non lo consuma; il POST apre la sessione una volta sola; un link usato,
// scaduto o falsificato non apre nulla.
func TestLinkViaMail(t *testing.T) {
	m, p, ora := accessoProva(t)
	chiedi(m, "Anna@Example.org", "1.2.3.4")
	tok := p.token(t)
	if !strings.HasPrefix(p.mail[0], "anna@example.org\n") {
		t.Errorf("destinatario: %q", p.mail[0])
	}
	for range 2 { // l'anteprima di Telegram e il clic dell'utente
		if w := entraCol(m, "GET", tok); !strings.Contains(w.Body.String(), "<button>Entra</button>") || len(w.Result().Cookies()) > 0 {
			t.Fatalf("GET: %s", w.Body)
		}
	}
	w := entraCol(m, "POST", tok)
	c := w.Result().Cookies()
	if w.Code != http.StatusSeeOther || len(c) != 1 || c[0].Name != cookieSessione || !c[0].HttpOnly || !c[0].Secure {
		t.Fatalf("POST: HTTP %d, cookie %v", w.Code, c)
	}
	r := httptest.NewRequest("GET", "/admin/", nil)
	r.AddCookie(c[0])
	u := m.utente(r)
	if u == nil || !strings.HasPrefix(u.ID, "mail:") || !pidValido(strings.TrimPrefix(u.ID, "mail:")) ||
		!slices.Equal(u.Permessi, []string{permessoUpload}) || u.Email != "anna@example.org" {
		t.Fatalf("utente %+v", u)
	}
	if w := entraCol(m, "POST", tok); len(w.Result().Cookies()) > 0 {
		t.Error("link usato due volte")
	}
	chiedi(m, "anna@example.org", "1.2.3.4")
	vecchio := p.token(t)
	*ora = ora.Add(16 * time.Minute)
	if w := entraCol(m, "POST", vecchio); len(w.Result().Cookies()) > 0 {
		t.Error("link scaduto accettato")
	}
	if w := entraCol(m, "POST", vecchio[:len(vecchio)-1]+"x"); len(w.Result().Cookies()) > 0 {
		t.Error("link falsificato accettato")
	}
	// Secondo accesso con la stessa mail: lo stesso id.
	chiedi(m, "anna@example.org", "1.2.3.4")
	w = entraCol(m, "POST", p.token(t))
	r2 := httptest.NewRequest("GET", "/admin/", nil)
	r2.AddCookie(w.Result().Cookies()[0])
	if u2 := m.utente(r2); u2 == nil || u2.ID != u.ID {
		t.Errorf("secondo accesso: %+v, prima %s", u2, u.ID)
	}
	// La sessione sopravvive a un riavvio, e dopo 5 giorni scade.
	m2 := &accessoMail{gruppi: m.gruppi, dirUtenti: m.dirUtenti, fileSessioni: m.fileSessioni, ora: m.ora}
	if m2.avvia().utente(r2) == nil {
		t.Error("sessione persa al riavvio")
	}
	*ora = ora.Add(121 * time.Hour)
	if m.utente(r2) != nil {
		t.Error("sessione oltre i 5 giorni")
	}
}

// I limiti rispondono come un indirizzo valido, e non mandano nulla.
func TestLimitiViaMail(t *testing.T) {
	m, p, ora := accessoProva(t)
	attesa := chiedi(m, "x@example.org", "1.1.1.1")
	for range 3 {
		if b := chiedi(m, "x@example.org", "1.1.1.1"); b != attesa {
			t.Fatalf("risposta diversa: %s", b)
		}
	}
	if len(p.mail) != 3 {
		t.Errorf("per indirizzo: %d mail, attese 3", len(p.mail))
	}
	for i := range 12 {
		chiedi(m, strings.Repeat("y", i+1)+"@example.org", "2.2.2.2")
	}
	if len(p.mail) != 13 {
		t.Errorf("per IP: %d mail, attese 3 + 10", len(p.mail))
	}
	if b := chiedi(m, "non una mail", "3.3.3.3"); b != attesa || len(p.mail) != 13 {
		t.Errorf("indirizzo non valido: %s", b)
	}
	*ora = ora.Add(time.Hour)
	chiedi(m, "x@example.org", "1.1.1.1")
	if len(p.mail) != 14 {
		t.Error("dopo un'ora il limite non si libera")
	}
}

// La mail non finisce nei log, nemmeno quando l'SMTP la ripete nell'errore.
func TestMailFuoriDaiLog(t *testing.T) {
	m, p, _ := accessoProva(t)
	p.err = errors.New("550 5.1.1 <segreto@example.org>: Recipient address rejected")
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	chiedi(m, "segreto@example.org", "1.1.1.1")
	if strings.Contains(buf.String(), "segreto@example.org") || !strings.Contains(buf.String(), "invio fallito") {
		t.Errorf("log: %q", buf.String())
	}
}

// Al primo accesso l'esterno sceglie il nome, e la cancellazione è un mailto a info@.
func TestProfiloEsterno(t *testing.T) {
	m, p, _ := accessoProva(t)
	chiedi(m, "anna@example.org", "1.1.1.1")
	c := entraCol(m, "POST", p.token(t)).Result().Cookies()[0]
	get := httptest.NewRequest("GET", "/admin/profilo", nil)
	get.AddCookie(c)
	w := httptest.NewRecorder()
	m.profilo(w, get)
	if b := w.Body.String(); !strings.Contains(b, "Scegli il tuo nome") || !strings.Contains(b, "mailto:info@progettodighe.it?") {
		t.Fatalf("profilo: %s", b)
	}
	post := httptest.NewRequest("POST", "/admin/profilo", strings.NewReader("nome=Anna+R."))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.AddCookie(c)
	m.profilo(httptest.NewRecorder(), post)
	r := httptest.NewRequest("GET", "/admin/", nil)
	r.AddCookie(c)
	if u := m.utente(r); u == nil || u.Nome != "Anna R." {
		t.Errorf("nome: %+v", u)
	}
	b, _ := os.ReadFile(filepath.Join(m.dirUtenti, fileEsterni))
	if !strings.Contains(string(b), "email: anna@example.org") || !strings.Contains(string(b), "name: Anna R.") {
		t.Errorf("anagrafica:\n%s", b)
	}
}

// Un ospite vede il forum (o il link dell'anteprima) e la mail; dopo il link dell'anteprima
// si sceglie l'utente come prima.
func TestAccediConMail(t *testing.T) {
	m, _, _ := accessoProva(t)
	l := &linkAnteprima{token: "segreto", gruppi: gruppiProva(t)}
	c := conMail{m, l}
	w := httptest.NewRecorder()
	c.Accedi(w, httptest.NewRequest("GET", "/admin/foto/", nil))
	if b := w.Body.String(); w.Code != http.StatusUnauthorized || !strings.Contains(b, "Entra in Gerbillo") || !strings.Contains(b, `action="entra"`) {
		t.Errorf("ospite: HTTP %d: %s", w.Code, b)
	}
	r := httptest.NewRequest("GET", "/admin/", nil)
	r.AddCookie(&http.Cookie{Name: cookieAccesso, Value: "segreto"})
	w = httptest.NewRecorder()
	c.Accedi(w, r)
	if !strings.Contains(w.Body.String(), "Con chi entri?") {
		t.Errorf("dopo il link: %s", w.Body)
	}
}

// Il link scaduto, quello già usato e quello che non esiste si spiegano in modo diverso, e
// portano a «Chiedi un nuovo link» dentro il Backend; il doppio clic su «Entra» va avanti.
func TestLinkNonValido(t *testing.T) {
	m, p, ora := accessoProva(t)
	chiedi(m, "anna@example.org", "1.1.1.1")
	tok := p.token(t)
	primo := entraCol(m, "POST", tok)
	sessione := primo.Result().Cookies()[0]
	// Il secondo clic arriva con la sessione appena aperta.
	req := httptest.NewRequest("POST", "/admin/entra/link", strings.NewReader(url.Values{"t": {tok}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(sessione)
	w := httptest.NewRecorder()
	m.link(w, req)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "../profilo" {
		t.Errorf("doppio clic: HTTP %d, Location %q", w.Code, w.Header().Get("Location"))
	}
	if b := entraCol(m, "GET", tok).Body.String(); !strings.Contains(b, "già stato usato") || !strings.Contains(b, `href="entra"`) {
		t.Errorf("link usato:\n%s", b)
	}
	chiedi(m, "anna@example.org", "1.1.1.1")
	vecchio := p.token(t)
	*ora = ora.Add(16 * time.Minute)
	if b := entraCol(m, "GET", vecchio).Body.String(); !strings.Contains(b, "è scaduto") {
		t.Errorf("link scaduto:\n%s", b)
	}
	if b := entraCol(m, "POST", "inventato").Body.String(); !strings.Contains(b, "può essere incompleto") || strings.Contains(b, `href="../entra"`) {
		t.Errorf("link che non c'è:\n%s", b)
	}
}
