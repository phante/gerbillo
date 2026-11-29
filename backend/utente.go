package main

// Utente corrente del Backend (ADR 0008, #42). Le pagine dipendono solo da utenteCorrente,
// mai da come l'utente è stato riconosciuto: nell'anteprima è chi si sceglie dopo il link di
// accesso di Telegram, con il bridge phpBB (bridge.go, #66) è l'utente della sessione del forum.

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"
	"slices"
	"strings"
)

// utente è chi fa la richiesta (ADR 0022): id <fornitore>:<id>, i nomi dei suoi Gruppi e i
// Permessi che gli danno. Le pagine controllano solo i Permessi.
type utente struct {
	ID       string // forum:25, mail:<ULID>
	Nome     string
	Email    string // dal bridge; mai nei contenuti né nei log
	Gruppi   []string
	Permessi []string
}

func (u *utente) ha(permesso string) bool { return u != nil && slices.Contains(u.Permessi, permesso) }

// Moderatore dice se l'utente può approvare, rifiutare e organizzare le Foto.
func (u *utente) Moderatore() bool { return u.ha(permessoModerate) }

// Admin dice se l'utente ha le azioni sull'intera Gallery.
func (u *utente) Admin() bool { return u.ha(permessoAdmin) }

// utenteCorrente riconosce chi fa una richiesta.
type utenteCorrente interface {
	// Utente è chi fa la richiesta; nil per un ospite.
	Utente(r *http.Request) *utente
	// Accedi risponde a un ospite che deve farsi riconoscere.
	Accedi(w http.ResponseWriter, r *http.Request)
	// Esci dimentica chi ha fatto la richiesta.
	Esci(w http.ResponseWriter, r *http.Request)
}

type chiaveUtente struct{}

// utenteDi è l'utente che soloModeratore ha messo nella richiesta.
func utenteDi(r *http.Request) *utente {
	u, _ := r.Context().Value(chiaveUtente{}).(*utente)
	return u
}

// soloModeratore protegge le pagine che richiedono un Moderatore e passa loro l'utente.
func soloModeratore(uc utenteCorrente, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := uc.Utente(r)
		switch {
		case u == nil:
			uc.Accedi(w, r)
		case !u.Moderatore():
			nonModeratore(w, r, u)
		default:
			segnalaModeratore(w)
			h(w, r.WithContext(context.WithValue(r.Context(), chiaveUtente{}, u)))
		}
	}
}

// conPermesso protegge le pagine che richiedono un Permesso, come upload per le Correzioni (#45).
func conPermesso(uc utenteCorrente, permesso string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := uc.Utente(r)
		switch {
		case u == nil:
			uc.Accedi(w, r)
		case !u.ha(permesso):
			nonModeratore(w, r, u)
		default:
			if u.Moderatore() {
				segnalaModeratore(w)
			}
			h(w, r.WithContext(context.WithValue(r.Context(), chiaveUtente{}, u)))
		}
	}
}

// nonModeratore dice con chi si è entrati e offre di uscire: nell'anteprima serve a cambiare utente.
func nonModeratore(w http.ResponseWriter, r *http.Request, u *utente) {
	pagina(w, r, http.StatusForbidden, "Serve un Moderatore", fmt.Sprintf(`<p>Sei entrato come <b>%s</b> (%s): questa pagina è per i Moderatori.</p>`+
		`<p><a class="pulsante pulsante-secondario" href="esci">Esci</a> <a class="link blue ml2" href="../">Torna alla Gallery</a></p>`,
		template.HTMLEscapeString(cmp.Or(u.Nome, "un utente senza nome")), template.HTMLEscapeString(strings.Join(u.Gruppi, ", "))))
}

// cookieModeratore segnala alla Gallery pubblica che chi guarda è un Moderatore, per mostrare
// «Modifica» nella pagina della Foto (#58). Non è segreto e non dà nessun permesso: il Backend
// controlla sempre l'utente. Path=/ perché la Gallery sta fuori da /admin/. Nell'anteprima
// non c'è un login vero: il cookie si mette a ogni pagina del Backend
// vista da un Moderatore, e /admin/esci lo toglie.
const cookieModeratore = "gerbillo_moderatore"

func segnalaModeratore(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: cookieModeratore, Value: "1", Path: "/", MaxAge: 30 * 24 * 3600, SameSite: http.SameSiteLaxMode})
}

// esci toglie il cookie segnale e l'utente, e torna alla home della Gallery: una pagina in più
// non dice niente di utile. Il cookie di accesso dell'anteprima resta: rientrando si sceglie di
// nuovo con chi entrare.
func esci(uc utenteCorrente) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uc.Esci(w, r)
		http.SetCookie(w, &http.Cookie{Name: cookieModeratore, Value: "", Path: "/", MaxAge: -1, SameSite: http.SameSiteLaxMode})
		rimanda(w, "../") // relativo a /admin/esci: dietro nginx resta il prefisso /gerbillo/
	}
}

// linkAnteprima è l'utente corrente dell'anteprima dev (ADR 0011, ADR 0022, #141): a ogni avvio
// un token casuale, mandato su Telegram come link …/admin/accedi?t=<token>. Il link vale fino al
// riavvio e si usa quante volte serve: l'anteprima di Telegram che lo apre non lo consuma. Chi lo
// apre riceve il cookie di accesso e sceglie con chi entrare, tra gli utentiAnteprima.
const (
	idAdminAnteprima = "2" // in phpBB l'admin creato all'installazione ha user_id 2
	// cookieAccesso porta il token: è il segreto dell'anteprima.
	cookieAccesso = "gerbillo_accesso"
	// cookieAnteprima dice chi si è scelto. Non è segreto: il token dà già tutti gli utenti.
	cookieAnteprima = "gerbillo_anteprima"
	campoAnteprima  = "anteprima_utente"
)

// utentiAnteprima sono gli utenti di prova tra cui scegliere, nell'ordine della pagina. Hanno i
// group_id di phpBB, tradotti in Gruppi con groups.yaml come quelli del bridge: 2 REGISTERED,
// 4 GLOBAL_MODERATORS, 5 ADMINISTRATORS, 7 NEWLY_REGISTERED; 8 è Gallery unlimited nei dati di
// test (testdata/users/groups.yaml).
var utentiAnteprima = []struct {
	chiave, etichetta string
	id, nome          string
	forum             []int
}{
	{"admin", "Amministratore", "forum:" + idAdminAnteprima, "admin", []int{5, 2}},
	{"moderatore", "Moderatore", "forum:3", "moderatore", []int{4, 2}},
	{"unlimited", "Utente senza coda", "forum:4", "unlimited", []int{2, 8}},
	{"nuovo", "Utente nuovo", "forum:5", "nuovo", []int{2, 7}},
}

// utenteScelto è l'utente di utentiAnteprima con quella chiave, nil se non c'è.
func (l *linkAnteprima) utenteScelto(chiave string) *utente {
	for _, s := range utentiAnteprima {
		if s.chiave == chiave {
			return nuovoUtente(s.id, s.nome, l.gruppi.diForum(s.forum))
		}
	}
	return nil
}

type linkAnteprima struct {
	token  string
	gruppi gruppiUtenti
	forum  string // GERBILLO_FORUM_LOGIN, solo per mostrare il pulsante del forum
}

// nuovoLinkAnteprima genera il token e manda il link su Telegram. base è l'URL pubblico del
// Backend senza admin/ (GERBILLO_URL), per esempio https://dev.progettodighe.it/gerbillo/.
func nuovoLinkAnteprima(base string, g gruppiUtenti) *linkAnteprima {
	b := make([]byte, 24)
	rand.Read(b) // crypto/rand: non restituisce errori (Go 1.24)
	l := &linkAnteprima{token: base64.RawURLEncoding.EncodeToString(b), gruppi: g}
	// In locale (scripts/locale.sh start) il token resta lo stesso fra i riavvii di Air, così non
	// si rientra a ogni modifica. Vale solo qui: con il bridge (produzione) il link non esiste.
	if t := os.Getenv("GERBILLO_PREVIEW_TOKEN"); len(t) >= 32 {
		l.token = t
	}
	link := base + "admin/accedi?t=" + l.token
	msg := fmt.Sprintf("Gerbillo dev %s@%s\n<a href=\"%s\">Entra nel Backend</a>\nvale fino al prossimo riavvio",
		template.HTMLEscapeString(branch), commit, template.HTMLEscapeString(link))
	id, err := telegram(msg)
	if err != nil {
		// shortcut: senza Telegram (in locale e negli e2e) il link va nel log, che legge e2e/accesso.ts.
		log.Printf("telegram: %v; accesso: %s", err, link)
		return l
	}
	// Questa riga la legge gerbillo-dev-aggiorna.sh: al deploy cancella il messaggio del container
	// vecchio, il cui link non vale più.
	log.Printf("telegram message_id=%d", id)
	return l
}

// giusto confronta un token con quello dell'avvio, a tempo costante.
func (l *linkAnteprima) giusto(t string) bool {
	return t != "" && subtle.ConstantTimeCompare([]byte(t), []byte(l.token)) == 1
}

func (l *linkAnteprima) entrato(r *http.Request) bool {
	c, err := r.Cookie(cookieAccesso)
	return err == nil && l.giusto(c.Value)
}

// accedi è /admin/accedi?t=<token>: mette il cookie di accesso e rimanda a un URL senza token,
// così il token non resta nella barra né nella cronologia.
func (l *linkAnteprima) accedi(w http.ResponseWriter, r *http.Request) {
	if !l.giusto(r.URL.Query().Get("t")) {
		http.NotFound(w, r)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieAccesso, Value: l.token, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode})
	rimanda(w, "./") // relativo: dietro nginx il Backend non vede /gerbillo/
}

func (l *linkAnteprima) Utente(r *http.Request) *utente {
	if !l.entrato(r) {
		return nil
	}
	c, err := r.Cookie(cookieAnteprima)
	if err != nil {
		return nil
	}
	return l.utenteScelto(c.Value)
}

func (l *linkAnteprima) invito(r *http.Request) (paginaAccesso, bool) {
	// Il link di Telegram è solo per lo sviluppatore, che lo riceve a ogni avvio: la pagina non lo cita.
	return paginaAccesso{Forum: l.forum}, !l.entrato(r)
}

// Accedi rimanda al link di Telegram, poi chiede con chi entrare. La scelta torna alla stessa pagina.
func (l *linkAnteprima) Accedi(w http.ResponseWriter, r *http.Request) {
	if p, ospite := l.invito(r); ospite {
		mostraAccesso(w, r, p)
		return
	}
	if scelta := r.PostFormValue(campoAnteprima); r.Method == http.MethodPost && l.utenteScelto(scelta) != nil {
		http.SetCookie(w, &http.Cookie{Name: cookieAnteprima, Value: scelta, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode})
		rimanda(w, "?"+r.URL.RawQuery) // relativo: dietro nginx il Backend non vede /gerbillo/
		return
	}
	var bottoni strings.Builder
	for _, s := range utentiAnteprima {
		fmt.Fprintf(&bottoni, `<button class="pulsante pulsante-secondario" name="%s" value="%s">%s</button> `, campoAnteprima, s.chiave, s.etichetta)
	}
	// Senza action la scelta torna a questa pagina, con la query: <base> non conta per l'action vuota.
	pagina(w, r, http.StatusOK, "Con chi entri?", `<p class="nota">Anteprima di sviluppo: scegli un utente di prova. Con «Esci» si cambia.</p>`+
		`<form method="post" class="flex flex-wrap gap2">`+bottoni.String()+`</form>`)
}

// Esci toglie solo la scelta: il cookie di accesso resta, e rientrando si sceglie di nuovo.
func (l *linkAnteprima) Esci(w http.ResponseWriter, _ *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: cookieAnteprima, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}
