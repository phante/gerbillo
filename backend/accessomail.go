package main

// Accesso con link via mail per chi non ha un account del forum (ADR 0022, #142). Il link vale
// 15 minuti e si usa una volta: la GET apre una pagina con «Entra», e solo il POST di quel
// pulsante consuma il token, perché Telegram e i filtri di posta aprono i link da soli. La
// risposta alla richiesta è sempre la stessa, così non si scopre chi è registrato.
// L'anagrafica (id mail:<ULID>, mail, nome) sta in GERBILLO_USERS/external.yaml, fuori dal
// Repository dei contenuti; le sessioni nella cache dell'istanza. La mail non va nei log.

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"log"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

const (
	durataLink     = 15 * time.Minute
	cookieSessione = "gerbillo_sessione"
	fileEsterni    = "external.yaml"
	// rispostaRichiesta è la stessa per ogni indirizzo, valido o no, e oltre i limiti.
	rispostaRichiesta = "Se l'indirizzo è valido, ti è arrivata una mail con il link per entrare. Vale 15 minuti."
	notaPrivacy       = "La mail serve solo a mandarti il link di accesso: non compare nelle Foto né altrove."
	mailCancellazione = "info@progettodighe.it"
)

type richiestaLink struct {
	token, email string
	scade        time.Time
	usato        bool
}

type sessioneMail struct {
	ID    string    `json:"id"`
	Scade time.Time `json:"scade"`
}

type esterno struct {
	ID    string `yaml:"id"`
	Email string `yaml:"email"`
	Name  string `yaml:"name"`
}

type accessoMail struct {
	postino      postino
	base         string // GERBILLO_URL: l'URL pubblico del Backend senza admin/
	gruppi       gruppiUtenti
	dirUtenti    string
	fileSessioni string
	durata       time.Duration
	perIndirizzo int // link all'ora per indirizzo
	perIP        int // link all'ora per IP
	ora          func() time.Time

	mu        sync.Mutex
	richieste []richiestaLink
	inviati   map[string][]time.Time // "a:<mail>" o "ip:<ip>" → invii dell'ultima ora
	sessioni  map[string]sessioneMail
}

// accessoMailDaAmbiente è nil senza SMTP: allora l'accesso via mail non compare.
func accessoMailDaAmbiente(a *ambiente, g gruppiUtenti) *accessoMail {
	p := postinoDaAmbiente(a)
	if p == nil {
		return nil
	}
	durata, err := time.ParseDuration(envOr("GERBILLO_MAIL_SESSIONE", "120h"))
	if err != nil {
		a.mancanti = append(a.mancanti, "GERBILLO_MAIL_SESSIONE (una durata come 120h)")
	}
	m := &accessoMail{postino: p, base: a.serve("GERBILLO_URL"), gruppi: g, dirUtenti: a.serve("GERBILLO_USERS"),
		fileSessioni: filepath.Join(a.serve("GERBILLO_CACHE"), "sessioni-mail.json"), durata: durata,
		perIndirizzo: numeroDa(a, "GERBILLO_MAIL_PER_INDIRIZZO", 3), perIP: numeroDa(a, "GERBILLO_MAIL_PER_IP", 10)}
	return m.avvia()
}

func numeroDa(a *ambiente, nome string, d int) int {
	n, err := strconv.Atoi(envOr(nome, strconv.Itoa(d)))
	if err != nil || n < 1 {
		a.mancanti = append(a.mancanti, nome+" (un numero positivo)")
	}
	return n
}

// avvia riprende le sessioni salvate nella cache, se ci sono.
func (m *accessoMail) avvia() *accessoMail {
	if m.ora == nil {
		m.ora = time.Now
	}
	m.inviati, m.sessioni = map[string][]time.Time{}, map[string]sessioneMail{}
	if b, err := os.ReadFile(m.fileSessioni); err == nil {
		if err := json.Unmarshal(b, &m.sessioni); err != nil {
			log.Printf("sessioni via mail: %v; si riparte senza", err)
			m.sessioni = map[string]sessioneMail{}
		}
	}
	return m
}

func casuale() string {
	b := make([]byte, 32)
	rand.Read(b) // crypto/rand: non restituisce errori (Go 1.24)
	return base64.RawURLEncoding.EncodeToString(b)
}

func hashSessione(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// ipDi è l'IP del client: X-Real-IP lo mette nginx, unico a raggiungere il Backend.
func ipDi(r *http.Request) string {
	if ip := r.Header.Get("X-Real-IP"); ip != "" {
		return ip
	}
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	return ip
}

// entro dice se c'è ancora posto per un invio con chiave k, e lo conta; chi lo chiama tiene m.mu.
func (m *accessoMail) entro(k string, limite int, ora time.Time) bool {
	v := slices.DeleteFunc(m.inviati[k], func(t time.Time) bool { return ora.Sub(t) >= time.Hour })
	if len(v) >= limite {
		m.inviati[k] = v
		return false
	}
	m.inviati[k] = append(v, ora)
	return true
}

// chiedi prepara il link per email e lo manda, entro i limiti. Non dice mai com'è andata.
func (m *accessoMail) chiedi(email, ip string) {
	a, err := mail.ParseAddress(strings.TrimSpace(email))
	if err != nil || a.Name != "" || len(a.Address) > 254 {
		return
	}
	email = strings.ToLower(a.Address)
	ora := m.ora()
	m.mu.Lock()
	// L'IP si conta per primo: chi prova molti indirizzi consuma il suo limite.
	if !m.entro("ip:"+ip, m.perIP, ora) || !m.entro("a:"+email, m.perIndirizzo, ora) {
		m.mu.Unlock()
		return
	}
	t := casuale()
	m.richieste = slices.DeleteFunc(m.richieste, func(x richiestaLink) bool { return ora.After(x.scade) })
	m.richieste = append(m.richieste, richiestaLink{token: t, email: email, scade: ora.Add(durataLink)})
	m.mu.Unlock()
	link := m.base + "admin/entra/link?" + url.Values{"t": {t}}.Encode()
	testo := "Per entrare in Gerbillo apri questo link entro 15 minuti e premi «Entra»:\n\n" + link +
		"\n\nSe non l'hai chiesto tu, ignora questa mail.\n"
	if err := m.postino.manda(email, "Il tuo link per entrare in Gerbillo", testo); err != nil {
		log.Printf("accesso via mail: invio fallito: %s", strings.ReplaceAll(err.Error(), email, "<indirizzo>"))
	}
}

// consuma restituisce la mail di un token valido, non scaduto e non usato, e lo segna usato.
// Confronta tutti i token a tempo costante.
func (m *accessoMail) consuma(t string) (string, bool) {
	ora := m.ora()
	m.mu.Lock()
	defer m.mu.Unlock()
	trovato := -1
	for i, x := range m.richieste {
		if subtle.ConstantTimeCompare([]byte(t), []byte(x.token)) == 1 {
			trovato = i
		}
	}
	if t == "" || trovato < 0 || m.richieste[trovato].usato || ora.After(m.richieste[trovato].scade) {
		return "", false
	}
	m.richieste[trovato].usato = true
	return m.richieste[trovato].email, true
}

// valido dice se il token si può ancora usare, senza consumarlo: per la pagina della GET.
// statoLink dice se il token si può ancora usare, senza consumarlo: per la pagina della GET.
// Gli stati sono linkValido, linkUsato, linkScaduto e "" per un token che non c'è (incompleto, o
// perso con un riavvio del Backend). Distinguerli non rivela nulla: serve già il token.
func (m *accessoMail) statoLink(t string) string {
	ora := m.ora()
	m.mu.Lock()
	defer m.mu.Unlock()
	stato := ""
	for _, x := range m.richieste {
		if t != "" && subtle.ConstantTimeCompare([]byte(t), []byte(x.token)) == 1 {
			switch {
			case x.usato:
				stato = linkUsato
			case ora.After(x.scade):
				stato = linkScaduto
			default:
				stato = linkValido
			}
		}
	}
	return stato
}

const (
	linkValido  = "valido"
	linkUsato   = "usato"
	linkScaduto = "scaduto"
)

// linkNonValido spiega perché il link non apre la sessione, e offre di chiederne un altro.
func linkNonValido(w http.ResponseWriter, r *http.Request, stato string) {
	motivo := "Questo link non vale: può essere incompleto, o il server è ripartito dopo l'invio."
	switch stato {
	case linkUsato:
		motivo = "Questo link è già stato usato: ogni link vale una volta sola."
	case linkScaduto:
		motivo = "Questo link è scaduto: vale 15 minuti dall'invio."
	}
	// href relativo alla <base>, che è /admin/: «../entra» uscirebbe dal Backend.
	pagina(w, r, http.StatusOK, "Link non valido", `<p>`+motivo+`</p><p><a class="pulsante" href="entra">Chiedi un nuovo link</a></p>`)
}

func (m *accessoMail) leggiEsterni() ([]esterno, error) {
	var e []esterno
	b, err := os.ReadFile(filepath.Join(m.dirUtenti, fileEsterni))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	return e, yaml.Unmarshal(b, &e)
}

func (m *accessoMail) scriviEsterni(e []esterno) error {
	b, err := yaml.Marshal(e)
	if err != nil {
		return err
	}
	return scriviAtomico(filepath.Join(m.dirUtenti, fileEsterni), b)
}

// esternoDi trova l'esterno con quella mail, e al primo accesso lo crea con id mail:<ULID>.
func (m *accessoMail) esternoDi(email string) (esterno, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, err := m.leggiEsterni()
	if err != nil {
		return esterno{}, err
	}
	if i := slices.IndexFunc(e, func(x esterno) bool { return x.Email == email }); i >= 0 {
		return e[i], nil
	}
	n := esterno{ID: "mail:" + nuovoULID(m.ora()), Email: email}
	return n, m.scriviEsterni(append(e, n))
}

func (m *accessoMail) rinomina(id, nome string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, err := m.leggiEsterni()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(e, func(x esterno) bool { return x.ID == id })
	if i < 0 {
		return errors.New("utente sconosciuto")
	}
	e[i].Name = nome
	return m.scriviEsterni(e)
}

// salvaSessioni scrive le sessioni nella cache; chi lo chiama tiene m.mu.
func (m *accessoMail) salvaSessioni() {
	ora := m.ora()
	for k, s := range m.sessioni {
		if ora.After(s.Scade) {
			delete(m.sessioni, k)
		}
	}
	b, _ := json.Marshal(m.sessioni)
	if err := scriviAtomico(m.fileSessioni, b); err != nil {
		log.Printf("sessioni via mail: %v", err)
	}
}

func (m *accessoMail) apriSessione(w http.ResponseWriter, id string) {
	s := casuale()
	m.mu.Lock()
	m.sessioni[hashSessione(s)] = sessioneMail{ID: id, Scade: m.ora().Add(m.durata)}
	m.salvaSessioni()
	m.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: cookieSessione, Value: s, Path: "/", MaxAge: int(m.durata.Seconds()),
		HttpOnly: true, Secure: strings.HasPrefix(m.base, "https://"), SameSite: http.SameSiteLaxMode})
}

// esterno è l'esterno della sessione della richiesta, se c'è.
func (m *accessoMail) esterno(r *http.Request) (esterno, bool) {
	c, err := r.Cookie(cookieSessione)
	if err != nil {
		return esterno{}, false
	}
	m.mu.Lock()
	s, ok := m.sessioni[hashSessione(c.Value)]
	m.mu.Unlock()
	if !ok || m.ora().After(s.Scade) {
		return esterno{}, false
	}
	m.mu.Lock()
	e, err := m.leggiEsterni()
	m.mu.Unlock()
	if err != nil {
		log.Printf("anagrafica degli esterni: %v", err)
		return esterno{}, false
	}
	i := slices.IndexFunc(e, func(x esterno) bool { return x.ID == s.ID })
	if i < 0 {
		return esterno{}, false // tolto dall'anagrafica: la sessione non vale più
	}
	return e[i], true
}

func (m *accessoMail) utente(r *http.Request) *utente {
	e, ok := m.esterno(r)
	if !ok {
		return nil
	}
	u := nuovoUtente(e.ID, e.Name, m.gruppi.predefinito())
	u.Email = e.Email
	return u
}

func (m *accessoMail) esci(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieSessione); err == nil {
		m.mu.Lock()
		delete(m.sessioni, hashSessione(c.Value))
		m.salvaSessioni()
		m.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: cookieSessione, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

// entra risponde a /admin/entra: il modulo con la mail in GET, la richiesta del link in POST.
func (m *accessoMail) entra(w http.ResponseWriter, r *http.Request) {
	c := paginaAccesso{Mail: true}
	if r.Method == http.MethodPost {
		m.chiedi(r.PostFormValue("email"), ipDi(r))
		c.Esito = rispostaRichiesta
	}
	mostraPagina(w, r, "accedi", "Entra con la mail", c)
}

// link risponde a /admin/entra/link?t=…: la GET mostra «Entra» senza consumare il token, il
// POST lo consuma e apre la sessione.
func (m *accessoMail) link(w http.ResponseWriter, r *http.Request) {
	t := r.FormValue("t")
	if r.Method != http.MethodPost {
		if s := m.statoLink(t); s != linkValido {
			linkNonValido(w, r, s)
			return
		}
		pagina(w, r, http.StatusOK, "Entra", `<form method="post"><input type="hidden" name="t" value="`+template.HTMLEscapeString(t)+
			`"><button>Entra</button></form>`)
		return
	}
	stato := m.statoLink(r.PostFormValue("t"))
	email, ok := m.consuma(r.PostFormValue("t"))
	if !ok {
		// Doppio clic su «Entra»: il primo POST ha già aperto la sessione, si va avanti.
		if _, entrato := m.esterno(r); entrato && stato == linkUsato {
			rimanda(w, "../profilo")
			return
		}
		linkNonValido(w, r, stato)
		return
	}
	e, err := m.esternoDi(email)
	if err != nil {
		log.Printf("anagrafica degli esterni: %v", err)
		http.Error(w, "errore interno", http.StatusInternalServerError)
		return
	}
	m.apriSessione(w, e.ID)
	rimanda(w, "../profilo")
}

// profilo risponde a /admin/profilo: il nome, che al primo accesso l'esterno sceglie, e la
// cancellazione con un mailto già compilato, come per il GPS (ADR 0015).
func (m *accessoMail) profilo(w http.ResponseWriter, r *http.Request) {
	e, ok := m.esterno(r)
	if !ok {
		rimanda(w, "entra")
		return
	}
	esito := ""
	if r.Method == http.MethodPost {
		nome := strings.TrimSpace(r.PostFormValue("nome"))
		switch {
		case nome == "" || utf8.RuneCountInString(nome) > 60 || strings.ContainsAny(nome, "<>\r\n"):
			esito = `<p role="alert">Il nome deve avere da 1 a 60 caratteri, senza &lt; e &gt;.</p>`
		default:
			if err := m.rinomina(e.ID, nome); err != nil {
				log.Printf("anagrafica degli esterni: %v", err)
				http.Error(w, "errore interno", http.StatusInternalServerError)
				return
			}
			e.Name, esito = nome, `<p role="status">Salvato.</p>`
		}
	}
	titolo := "Il tuo nome"
	if e.Name == "" {
		titolo = "Scegli il tuo nome"
	}
	cancella := "mailto:" + mailCancellazione + "?" + strings.ReplaceAll(url.Values{
		"subject": {"Cancellazione dell'account di Gerbillo"},
		"body":    {"Chiedo di cancellare il mio account di Gerbillo (" + e.ID + ") e la mia mail."},
	}.Encode(), "+", "%20")
	pagina(w, r, http.StatusOK, titolo, `<h1>`+titolo+`</h1>`+esito+`<form method="post">`+
		`<p><label for="nome">Nome che compare sulle tue Foto</label><br><input id="nome" name="nome" maxlength="60" required value="`+
		template.HTMLEscapeString(e.Name)+`"></p><p><button>Salva</button></p></form>`+
		`<p><small>`+notaPrivacy+`</small></p>`+
		`<p><a href="`+template.HTMLEscapeString(cancella)+`">Chiedi la cancellazione dell'account</a> · <a href="esci">Esci</a></p>`)
}

// conMail aggiunge l'accesso via mail a un altro fornitore di identità (il forum o l'anteprima).
type conMail struct {
	m     *accessoMail
	altro utenteCorrente
}

func (c conMail) Utente(r *http.Request) *utente {
	if u := c.m.utente(r); u != nil {
		return u
	}
	return c.altro.Utente(r)
}

// paginaAccesso è la pagina per chi non è entrato: i modi d'ingresso disponibili.
type paginaAccesso struct {
	Forum   string // la pagina di accesso del forum
	Mail    bool   // il link via mail (#142)
	Esito   string // dopo la richiesta del link via mail
	Privacy string
}

// invitante è un fornitore che sa dire a un ospite come entrare; ospite è falso quando la
// richiesta non è di un ospite, per esempio nell'anteprima dopo il link, alla scelta dell'utente.
type invitante interface {
	invito(r *http.Request) (p paginaAccesso, ospite bool)
}

func mostraAccesso(w http.ResponseWriter, r *http.Request, p paginaAccesso) {
	p.Privacy = notaPrivacy
	mostraPaginaCon(w, r, http.StatusUnauthorized, "accedi", "Entra in Gerbillo", p)
}

// Accedi offre a un ospite il forum (o il link dell'anteprima) e la mail.
func (c conMail) Accedi(w http.ResponseWriter, r *http.Request) {
	if inv, ok := c.altro.(invitante); ok && c.m.utente(r) == nil {
		if p, ospite := inv.invito(r); ospite {
			p.Mail = true
			mostraAccesso(w, r, p)
			return
		}
	}
	c.altro.Accedi(w, r)
}

func (c conMail) Esci(w http.ResponseWriter, r *http.Request) {
	c.m.esci(w, r)
	c.altro.Esci(w, r)
}
