package main

import (
	"bytes"
	"errors"
	"fmt"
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
		if w := entraCol(m, "GET", tok); !strings.Contains(w.Body.String(), ">Entra</button>") || len(w.Result().Cookies()) > 0 {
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

// I limiti rispondono come un indirizzo valido, e non mandano nulla. La risposta ripete solo
// l'indirizzo scritto: tolto quello, è sempre la stessa.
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
	if b := chiedi(m, "non una mail", "3.3.3.3"); strings.ReplaceAll(b, "non una mail", "x@example.org") != attesa || len(p.mail) != 13 {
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
	// Al primo accesso solo il nome: niente Esci né cancellazione, niente nota sulla mail.
	if b := w.Body.String(); !strings.Contains(b, "Scegli il tuo nome") || strings.Contains(b, "mailto:") || strings.Contains(b, notaPrivacy) {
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
	w = httptest.NewRecorder()
	m.profilo(w, get)
	if b := w.Body.String(); !strings.Contains(b, "mailto:info@progettodighe.it?") || !strings.Contains(b, `href="esci"`) ||
		!strings.Contains(b, "Cosa puoi fare") || !strings.Contains(b, `href="../"`) {
		t.Errorf("profilo con il nome: %s", b)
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
	if b := entraCol(m, "POST", "inventato").Body.String(); !strings.Contains(b, "forse è incompleto") || strings.Contains(b, `href="../entra"`) {
		t.Errorf("link che non c'è:\n%s", b)
	}
}

// #170: un link nuovo per la stessa mail annulla i precedenti, non quelli di altre mail; una
// richiesta respinta dal limite non annulla nulla.
func TestLinkAnnullato(t *testing.T) {
	m, p, _ := accessoProva(t)
	chiedi(m, "anna@example.org", "1.1.1.1")
	primo := p.token(t)
	chiedi(m, "bruno@example.org", "1.1.1.1")
	altro := p.token(t)
	chiedi(m, "anna@example.org", "1.1.1.1")
	secondo := p.token(t)
	if b := entraCol(m, "GET", primo).Body.String(); !strings.Contains(b, "un link più recente") || !strings.Contains(b, `href="entra"`) {
		t.Errorf("link annullato:\n%s", b)
	}
	if w := entraCol(m, "POST", primo); len(w.Result().Cookies()) > 0 {
		t.Error("link annullato accettato")
	}
	if w := entraCol(m, "POST", altro); len(w.Result().Cookies()) != 1 {
		t.Error("il link di un'altra mail è stato annullato")
	}
	// anna è a 2 richieste su 3: la terza passa e annulla il secondo, la quarta è respinta.
	chiedi(m, "anna@example.org", "1.1.1.1")
	terzo := p.token(t)
	n := len(p.mail)
	chiedi(m, "anna@example.org", "1.1.1.1")
	if len(p.mail) != n {
		t.Fatal("richiesta oltre il limite mandata")
	}
	if s, _ := m.statoLink(secondo); s != linkAnnullato {
		t.Errorf("secondo link: %q", s)
	}
	if w := entraCol(m, "POST", terzo); len(w.Result().Cookies()) != 1 {
		t.Error("richiesta respinta ha annullato il link valido")
	}
}

// GERBILLO_LINK_MINUTES cambia la durata e i testi che la dicono.
func TestDurataLink(t *testing.T) {
	m, p, ora := accessoProva(t)
	m.minuti = 30
	if b := chiedi(m, "anna@example.org", "1.1.1.1"); !strings.Contains(b, "entro 30 minuti") {
		t.Errorf("conferma: %s", b)
	}
	if !strings.Contains(p.mail[0], "entro 30 minuti") {
		t.Errorf("mail: %s", p.mail[0])
	}
	tok := p.token(t)
	*ora = ora.Add(29 * time.Minute)
	if s, _ := m.statoLink(tok); s != linkValido {
		t.Errorf("a 29 minuti: %q", s)
	}
	*ora = ora.Add(2 * time.Minute)
	if b := entraCol(m, "GET", tok).Body.String(); !strings.Contains(b, "vale 30 minuti") {
		t.Errorf("scaduto:\n%s", b)
	}
}

// Chi arriva da una pagina del Backend ci torna dopo il link via mail; al primo accesso passa
// prima dalla scelta del nome. Il ritorno resta dentro /admin/.
func TestRitornoDopoAccesso(t *testing.T) {
	m, p, _ := accessoProva(t)
	w := httptest.NewRecorder()
	conMail{m, &linkAnteprima{token: "segreto", gruppi: gruppiProva(t)}}.Accedi(w, httptest.NewRequest("GET", "/admin/correzioni/nuova?pid=7", nil))
	if b := w.Body.String(); !strings.Contains(b, `name="ritorno" value="correzioni/nuova?pid=7"`) || !strings.Contains(b, "torni a questa pagina") {
		t.Fatalf("pagina d'accesso: %s", b)
	}
	chiediDa := func(ritorno string) *http.Cookie {
		r := httptest.NewRequest("POST", "/admin/entra", strings.NewReader(url.Values{"email": {"anna@example.org"}, "ritorno": {ritorno}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("X-Real-IP", "1.1.1.1")
		m.entra(httptest.NewRecorder(), r)
		w := entraCol(m, "POST", p.token(t))
		if w.Code != http.StatusSeeOther {
			t.Fatalf("link: HTTP %d", w.Code)
		}
		return w.Result().Cookies()[0]
	}
	c := chiediDa("correzioni/nuova?pid=7")
	// Primo accesso: il nome, poi la pagina di partenza.
	post := httptest.NewRequest("POST", "/admin/profilo", strings.NewReader(url.Values{"nome": {"Anna"}, "ritorno": {"correzioni/nuova?pid=7"}}.Encode()))
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	post.AddCookie(c)
	w = httptest.NewRecorder()
	m.profilo(w, post)
	if l := w.Header().Get("Location"); w.Code != http.StatusSeeOther || l != "correzioni/nuova?pid=7" {
		t.Errorf("dopo il nome: HTTP %d, %q", w.Code, l)
	}
	r := httptest.NewRequest("POST", "/admin/entra", strings.NewReader(url.Values{"email": {"anna@example.org"}, "ritorno": {"foto/7"}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	m.entra(httptest.NewRecorder(), r)
	if l := entraCol(m, "POST", p.token(t)).Header().Get("Location"); l != "../foto/7" {
		t.Errorf("con il nome: %q", l)
	}
	// Un ritorno fuori dal Backend si ignora. Una mail
	// diversa per ogni caso, per il limite per indirizzo: è il primo accesso, quindi chi ha un
	// ritorno valido passa dal nome.
	i := 0
	for ritorno, atteso := range map[string]string{"foto/7": "../profilo?ritorno=foto%2F7", "https://male.example/": "../profilo", "//male.example/": "../profilo", "../../x": "../profilo", `\\male.example`: "../profilo", "esci": "../profilo"} {
		r := httptest.NewRequest("POST", "/admin/entra", strings.NewReader(url.Values{"email": {fmt.Sprintf("caso%d@example.org", i)}, "ritorno": {ritorno}}.Encode()))
		i++
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("X-Real-IP", "2.2.2.2")
		m.entra(httptest.NewRecorder(), r)
		if l := entraCol(m, "POST", p.token(t)).Header().Get("Location"); l != atteso {
			t.Errorf("ritorno %q: %q, atteso %q", ritorno, l, atteso)
		}
	}
}

// La pagina d'accesso dice perché si entra, e la conferma ripete l'indirizzo scritto, escapato.
func TestTestiAccesso(t *testing.T) {
	m, _, _ := accessoProva(t)
	w := httptest.NewRecorder()
	conMail{m, &linkAnteprima{token: "segreto", gruppi: gruppiProva(t), forum: "https://forum/login"}}.Accedi(w, httptest.NewRequest("GET", "/admin/correzioni/nuova?pid=7", nil))
	if b := w.Body.String(); !strings.Contains(b, "Per segnalare una correzione devi entrare in Gerbillo.") || !strings.Contains(b, "Non hai un account del forum") {
		t.Errorf("pagina d'accesso: %s", b)
	}
	if b := chiedi(m, "<b>x</b>@example.org", "1.1.1.1"); !strings.Contains(b, "&lt;b&gt;x&lt;/b&gt;@example.org") || !strings.Contains(b, "Controlla la posta") || !strings.Contains(b, "al massimo 3 in un'ora") {
		t.Errorf("conferma: %s", b)
	}
}

// Le strade di recupero non perdono la pagina di partenza, e «Usa un'altra mail» mostra anche il forum.
func TestRecuperoConRitorno(t *testing.T) {
	m, p, ora := accessoProva(t)
	r := httptest.NewRequest("POST", "/admin/entra", strings.NewReader(url.Values{"email": {"anna@example.org"}, "ritorno": {"correzioni/nuova?pid=7"}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	m.entra(httptest.NewRecorder(), r)
	tok := p.token(t)
	*ora = ora.Add(16 * time.Minute)
	if b := entraCol(m, "GET", tok).Body.String(); !strings.Contains(b, `href="entra?ritorno=correzioni%2Fnuova%3Fpid%3D7"`) {
		t.Errorf("link scaduto senza ritorno:\n%s", b)
	}
	w := httptest.NewRecorder()
	conMail{m, &linkAnteprima{token: "segreto", gruppi: gruppiProva(t), forum: "https://forum/login"}}.entra(w, httptest.NewRequest("GET", "/admin/entra?ritorno=foto%2F7", nil))
	if b := w.Body.String(); !strings.Contains(b, "Entra con il forum") || !strings.Contains(b, `value="foto/7"`) || !strings.Contains(b, notaPrivacy) {
		t.Errorf("entra senza forum o ritorno:\n%s", b)
	}
}

// #178: anche le pagine del Backend hanno il menù del Sito; la barra tecnica è solo per chi è entrato.
func TestIntestazionePubblica(t *testing.T) {
	m, _, _ := accessoProva(t)
	w := httptest.NewRecorder()
	m.entra(w, httptest.NewRequest("GET", "/admin/entra", nil))
	b := w.Body.String()
	if !strings.Contains(b, `id="pd-map-nav"`) || !strings.Contains(b, `href="../">Gallery</a>`) || !strings.Contains(b, `href="https://progettodighe.it/dighe/"`) {
		t.Errorf("menù del Sito mancante:\n%s", b)
	}
	if strings.Contains(b, `class="barra"`) {
		t.Error("barra tecnica per chi non è entrato")
	}
}
