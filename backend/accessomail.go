package main

// Accesso con link via mail per chi non ha un account del forum (ADR 0022, #142). Il link vale
// GERBILLO_LINK_MINUTES (15) e si usa una volta (uno nuovo annulla i precedenti, #170): la GET apre una pagina con «Entra», e solo il POST di quel
// pulsante consuma il token, perché Telegram e i filtri di posta aprono i link da soli. La
// risposta alla richiesta è sempre la stessa, così non si scopre chi è registrato.
// L'anagrafica (id mail:<ULID>, mail, nome) sta in GERBILLO_USERS/external.yaml, fuori dal
// Repository dei contenuti; le sessioni nella cache dell'istanza. La mail non va nei log.

import (
	"cmp"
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
	cookieSessione    = "gerbillo_sessione"
	fileEsterni       = "external.yaml"
	notaPrivacy       = "La mail serve solo a mandarti il link di accesso: non compare nelle Foto né altrove."
	mailCancellazione = "info@progettodighe.it"
)

type richiestaLink struct {
	token, email string
	ritorno      string // la pagina del Backend da cui si è partiti, già controllata da ritornoSicuro
	scade        time.Time
	usato        bool
	annullato    bool // superato da un link più recente per la stessa mail (#170)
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
	minuti       int // durata del link (GERBILLO_LINK_MINUTES)
	ora          func() time.Time
	correzioni   bool // c'è «Le tue correzioni» (correzioni/mie): il Backend ha la coda (#45)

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
		perIndirizzo: numeroDa(a, "GERBILLO_MAIL_PER_INDIRIZZO", 3), perIP: numeroDa(a, "GERBILLO_MAIL_PER_IP", 10),
		minuti: numeroDa(a, "GERBILLO_LINK_MINUTES", 15)}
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
	if m.minuti == 0 {
		m.minuti = 15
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
func (m *accessoMail) chiedi(email, ip, ritorno string) {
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
	// Solo dopo i limiti: una richiesta respinta non annulla il link di nessuno.
	for i := range m.richieste {
		if m.richieste[i].email == email {
			m.richieste[i].annullato = true
		}
	}
	m.richieste = append(m.richieste, richiestaLink{token: t, email: email, ritorno: ritornoSicuro(ritorno),
		scade: ora.Add(time.Duration(m.minuti) * time.Minute)})
	m.mu.Unlock()
	link := m.base + "admin/entra/link?" + url.Values{"t": {t}}.Encode()
	testo := "Per entrare in Gerbillo apri questo link entro " + strconv.Itoa(m.minuti) + " minuti e premi «Entra»:\n\n" + link +
		"\n\nSe non l'hai chiesto tu, ignora questa mail.\n"
	if err := m.postino.manda(email, "Il tuo link per entrare in Gerbillo", testo); err != nil {
		log.Printf("accesso via mail: invio fallito: %s", strings.ReplaceAll(err.Error(), email, "<indirizzo>"))
	}
}

// consuma restituisce la richiesta di un token valido, non scaduto e non usato, e la segna usata.
// Confronta tutti i token a tempo costante.
func (m *accessoMail) consuma(t string) (richiestaLink, bool) {
	ora := m.ora()
	m.mu.Lock()
	defer m.mu.Unlock()
	trovato := -1
	for i, x := range m.richieste {
		if subtle.ConstantTimeCompare([]byte(t), []byte(x.token)) == 1 {
			trovato = i
		}
	}
	if t == "" || trovato < 0 || m.richieste[trovato].usato || m.richieste[trovato].annullato || ora.After(m.richieste[trovato].scade) {
		return richiestaLink{}, false
	}
	m.richieste[trovato].usato = true
	return m.richieste[trovato], true
}

// statoLink dice se il token si può ancora usare, senza consumarlo: per la pagina della GET.
// Gli stati sono linkValido, linkUsato, linkAnnullato, linkScaduto e "" per un token che non c'è (incompleto, o
// perso con un riavvio del Backend). Distinguerli non rivela nulla: serve già il token.
// Con lo stato dà la pagina di partenza della richiesta, per non perderla chiedendo un altro link.
func (m *accessoMail) statoLink(t string) (stato, ritorno string) {
	ora := m.ora()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.richieste {
		if t != "" && subtle.ConstantTimeCompare([]byte(t), []byte(x.token)) == 1 {
			ritorno = x.ritorno
			switch {
			case x.usato:
				stato = linkUsato
			case x.annullato:
				stato = linkAnnullato
			case ora.After(x.scade):
				stato = linkScaduto
			default:
				stato = linkValido
			}
		}
	}
	return stato, ritorno
}

const (
	linkValido    = "valido"
	linkUsato     = "usato"
	linkAnnullato = "annullato"
	linkScaduto   = "scaduto"
)

// linkNonValido spiega perché il link non apre la sessione, e offre di chiederne un altro.
func (m *accessoMail) linkNonValido(w http.ResponseWriter, r *http.Request, stato, ritorno string) {
	motivo := "Questo link non funziona: forse è incompleto, o Gerbillo è stato aggiornato dopo l'invio."
	switch stato {
	case linkUsato:
		motivo = "Questo link è già stato usato: ogni link vale una volta sola."
	case linkAnnullato:
		motivo = "Hai chiesto un link più recente: usa quello dell'ultima mail."
	case linkScaduto:
		motivo = "Questo link è scaduto: vale " + strconv.Itoa(m.minuti) + " minuti dall'invio."
	}
	// href relativo alla <base>, che è /admin/: «../entra» uscirebbe dal Backend.
	nuovo := "entra"
	if ritorno != "" {
		nuovo += "?" + url.Values{"ritorno": {ritorno}}.Encode()
	}
	pagina(w, r, http.StatusOK, "Link non valido", `<p>`+motivo+`</p><p><a class="pulsante" href="`+template.HTMLEscapeString(nuovo)+`">Chiedi un nuovo link</a></p>`)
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
func (m *accessoMail) entra(w http.ResponseWriter, r *http.Request) { m.entraCon(w, r, "") }

// entraCon è entra con il pulsante del forum, se c'è: chi arriva da «Chiedi un nuovo link» o
// «Usa un'altra mail» vede gli stessi modi d'ingresso della pagina d'accesso.
func (m *accessoMail) entraCon(w http.ResponseWriter, r *http.Request, forum string) {
	c := paginaAccesso{Mail: true, Minuti: m.minuti, Forum: forum, Privacy: notaPrivacy, Ritorno: ritornoSicuro(r.FormValue("ritorno"))}
	c.Motivo = motivoAccesso(c.Ritorno)
	titolo := "Entra in Gerbillo" // lo stesso della pagina d'accesso: è la stessa pagina
	if r.Method == http.MethodPost {
		m.chiedi(r.PostFormValue("email"), ipDi(r), c.Ritorno)
		// Si ripete l'indirizzo scritto, per vedere un errore di battitura; non dice se è partita.
		c.Esito, titolo, c.Limite = strings.TrimSpace(r.PostFormValue("email")), "Controlla la posta", m.perIndirizzo
	}
	mostraPagina(w, r, "accedi", titolo, c)
}

// link risponde a /admin/entra/link?t=…: la GET mostra «Entra» senza consumare il token, il
// POST lo consuma e apre la sessione.
func (m *accessoMail) link(w http.ResponseWriter, r *http.Request) {
	t := r.FormValue("t")
	if r.Method != http.MethodPost {
		if s, ritorno := m.statoLink(t); s != linkValido {
			m.linkNonValido(w, r, s, ritorno)
			return
		}
		// Il POST serve perché chi controlla le mail per conto di altri apre i link senza consumarli.
		pagina(w, r, http.StatusOK, "Entra in Gerbillo", `<p>Il link è valido. Premi «Entra» per continuare su questo dispositivo.</p>`+
			`<form method="post"><input type="hidden" name="t" value="`+template.HTMLEscapeString(t)+
			`"><button class="pulsante">Entra</button></form>`)
		return
	}
	stato, ritorno := m.statoLink(r.PostFormValue("t"))
	rl, ok := m.consuma(r.PostFormValue("t"))
	if !ok {
		// Doppio clic su «Entra»: il primo POST ha già aperto la sessione, si va avanti.
		if _, entrato := m.esterno(r); entrato && stato == linkUsato {
			rimanda(w, "../"+cmp.Or(ritorno, "profilo"))
			return
		}
		m.linkNonValido(w, r, stato, ritorno)
		return
	}
	e, err := m.esternoDi(rl.email)
	if err != nil {
		log.Printf("anagrafica degli esterni: %v", err)
		http.Error(w, "errore interno", http.StatusInternalServerError)
		return
	}
	m.apriSessione(w, e.ID)
	// Al primo accesso si sceglie il nome, poi si torna alla pagina da cui si era partiti.
	switch {
	case e.Name == "" && rl.ritorno != "":
		rimanda(w, "../profilo?"+url.Values{"ritorno": {rl.ritorno}}.Encode())
	case rl.ritorno != "":
		rimanda(w, "../"+rl.ritorno)
	default:
		rimanda(w, "../profilo")
	}
}

// motivoAccesso dice con un verbo che cosa si stava per fare, dalla pagina di partenza.
func motivoAccesso(ritorno string) string {
	switch {
	case strings.HasPrefix(ritorno, "correzioni/nuova"):
		return "segnalare una correzione"
	case strings.HasPrefix(ritorno, "foto/"):
		return "modificare la Foto"
	}
	return ""
}

// ritornoSicuro accetta solo un percorso relativo a /admin/ (per esempio «foto/123» o
// «correzioni/nuova?pid=123»), così il ritorno dopo l'accesso non esce mai dal Backend.
func ritornoSicuro(s string) string {
	u, err := url.Parse(s)
	if err != nil || s == "" || u.Scheme != "" || u.Host != "" || u.User != nil || strings.ContainsAny(s, "\\") ||
		strings.HasPrefix(s, "/") || strings.Contains(s, "..") || strings.HasPrefix(u.Path, "entra") || strings.HasPrefix(u.Path, "esci") {
		return ""
	}
	return s
}

// profilo risponde a /admin/profilo: il nome, che al primo accesso l'esterno sceglie, e la
// cancellazione con un mailto già compilato, come per il GPS (ADR 0015).
func (m *accessoMail) profilo(w http.ResponseWriter, r *http.Request) {
	e, ok := m.esterno(r)
	if !ok {
		rimanda(w, "entra")
		return
	}
	esito, ritorno := "", ritornoSicuro(r.FormValue("ritorno"))
	if r.Method == http.MethodPost {
		nome := strings.TrimSpace(r.PostFormValue("nome"))
		switch {
		case nome == "" || utf8.RuneCountInString(nome) > 60 || strings.ContainsAny(nome, "<>\r\n"):
			esito = `<p class="esito errore" role="alert">Il nome deve avere da 1 a 60 caratteri, senza &lt; e &gt;.</p>`
		default:
			if err := m.rinomina(e.ID, nome); err != nil {
				log.Printf("anagrafica degli esterni: %v", err)
				http.Error(w, "errore interno", http.StatusInternalServerError)
				return
			}
			if ritorno != "" {
				rimanda(w, ritorno) // relativo a /admin/profilo: resta in /admin/
				return
			}
			e.Name, esito = nome, `<p class="esito ok" role="status">Nome salvato.</p>`
		}
	}
	titolo, salva, classe := "Il tuo account", "Salva il nome", "pulsante pulsante-secondario"
	if e.Name == "" {
		titolo, salva, classe = "Scegli il tuo nome", "Salva", "pulsante"
	}
	if ritorno != "" {
		salva = "Salva e continua"
	}
	cancella := "mailto:" + mailCancellazione + "?" + strings.ReplaceAll(url.Values{
		"subject": {"Cancellazione dell'account di Gerbillo"},
		"body":    {"Chiedo di cancellare il mio account di Gerbillo (" + e.ID + ") e la mia mail."},
	}.Encode(), "+", "%20")
	pagina(w, r, http.StatusOK, titolo, esito+m.cosaPuoiFare(e.Name)+`<form class="modulo" method="post">`+
		`<input type="hidden" name="ritorno" value="`+template.HTMLEscapeString(ritorno)+`">`+
		`<div class="campo mt0"><label for="nome">Nome pubblico</label>`+
		`<p class="nota mt0 mb2" id="nome-aiuto">Compare accanto alle tue correzioni. Va bene anche un soprannome; puoi cambiarlo dopo.</p>`+
		`<input id="nome" name="nome" maxlength="60" required autocomplete="nickname" aria-describedby="nome-aiuto" value="`+template.HTMLEscapeString(e.Name)+`"></div>`+
		`<div class="campo"><button class="`+classe+`">`+salva+`</button></div></form>`+
		account(e.Name, cancella))
}

// cosaPuoiFare è la prima cosa del profilo, che per un esterno fa da pagina iniziale: senza, dopo
// il nome non si capisce dove andare. Al primo accesso c'è solo il nome.
func (m *accessoMail) cosaPuoiFare(nome string) string {
	if nome == "" {
		return ""
	}
	mie := ""
	if m.correzioni {
		mie = ` <a class="link underline black-80 ml3" href="correzioni/mie">Le tue correzioni</a>`
	}
	return `<h2 class="f5 mt0">Cosa puoi fare</h2>` +
		`<p>Per proporre una correzione, apri una Foto nella Gallery e premi «Segnala una correzione».</p>` +
		`<p class="flex items-center flex-wrap"><a class="pulsante" href="../">Vai alla Gallery</a>` + mie + `</p>` +
		`<h2 class="f5 mt4">Il tuo nome</h2>`
}

// account sono le azioni sull'account, separate fra loro: al primo accesso, quando si sceglie il
// nome, non servono.
func account(nome, cancella string) string {
	if nome == "" {
		return ""
	}
	return `<p class="mt4"><a class="pulsante pulsante-secondario" href="esci">Esci</a></p>` +
		`<p class="nota mt4">Vuoi cancellare l'account e la tua mail? <a class="link underline black-80" href="` +
		template.HTMLEscapeString(cancella) + `">Chiedi la cancellazione</a>.</p>`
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
	Minuti  int    // quanto vale il link via mail (GERBILLO_LINK_MINUTES)
	Esito   string // dopo la richiesta del link via mail: l'indirizzo scritto
	Motivo  string // perché si entra, dalla pagina di partenza: «segnalare una correzione»
	Limite  int    // link all'ora per indirizzo (GERBILLO_MAIL_PER_INDIRIZZO), detto nella conferma
	Privacy string
	// La pagina del Backend da cui si è partiti, relativa a /admin/: il link via mail ci riporta lì.
	Ritorno string
}

// invitante è un fornitore che sa dire a un ospite come entrare; ospite è falso quando la
// richiesta non è di un ospite, per esempio nell'anteprima dopo il link, alla scelta dell'utente.
type invitante interface {
	invito(r *http.Request) (p paginaAccesso, ospite bool)
}

func mostraAccesso(w http.ResponseWriter, r *http.Request, p paginaAccesso) {
	p.Privacy = notaPrivacy
	if r.Method == http.MethodGet {
		ritorno := strings.TrimPrefix(r.URL.Path, "/admin/")
		if r.URL.RawQuery != "" {
			ritorno += "?" + r.URL.RawQuery
		}
		p.Ritorno = ritornoSicuro(ritorno)
		p.Motivo = motivoAccesso(p.Ritorno)
	}
	mostraPaginaCon(w, r, http.StatusUnauthorized, "accedi", "Entra in Gerbillo", p)
}

// Accedi offre a un ospite il forum (o il link dell'anteprima) e la mail.
func (c conMail) Accedi(w http.ResponseWriter, r *http.Request) {
	if inv, ok := c.altro.(invitante); ok && c.m.utente(r) == nil {
		if p, ospite := inv.invito(r); ospite {
			p.Mail, p.Minuti = true, c.m.minuti
			mostraAccesso(w, r, p)
			return
		}
	}
	c.altro.Accedi(w, r)
}

func (c conMail) entra(w http.ResponseWriter, r *http.Request) {
	forum := ""
	if inv, ok := c.altro.(invitante); ok {
		p, _ := inv.invito(r)
		forum = p.Forum
	}
	c.m.entraCon(w, r, forum)
}

func (c conMail) Esci(w http.ResponseWriter, r *http.Request) {
	c.m.esci(w, r)
	c.altro.Esci(w, r)
}
