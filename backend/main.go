// Command gerbillo è il Backend di Gerbillo (ADR 0007).
// Sottocomandi: serve, l'anteprima dev (ADR 0011) con un admin protetto da una
// link di accesso inviato via Telegram (#141) e la modifica diretta delle Foto (#43);
// importa, l'Importazione da Coppermine (#9), con il rapporto sulla Mappatura degli
// album (#10, #38); indice-entita, l'Indice delle Entità provvisorio.
// varianti, le Varianti WebP (#11); build, la Gallery pubblica (#12).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // l'immagine distroless non ha i fusi orari
)

// Impostati in build con -ldflags "-X main.branch=… -X main.commit=…".
var branch, commit = "locale", "sconosciuto"

var roma, _ = time.LoadLocation("Europe/Rome")

var avvio = time.Now()

// comandi sono i sottocomandi oltre a serve. importa si aggiunge solo con -tags migrazione.
var comandi = map[string]func([]string) error{"indice-entita": indiceEntita, "varianti": generaVarianti, "build": build,
	"verifica-gruppi": verificaGruppi}

func main() {
	if err := caricaConfig(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if len(os.Args) >= 2 && comandi[os.Args[1]] != nil {
		if err := comandi[os.Args[1]](os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err) // senza data: verifica-gruppi stampa un errore per riga
			os.Exit(1)
		}
		return
	}
	if len(os.Args) < 2 || os.Args[1] != "serve" {
		nomi := slices.Sorted(maps.Keys(comandi))
		fmt.Fprintln(os.Stderr, "uso: gerbillo serve | "+strings.Join(nomi, " | "))
		os.Exit(2)
	}
	if err := serve(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// configServe è la configurazione di serve (ADR 0028).
type configServe struct {
	dist, addr, prefisso string
	// Con bridge l'utente corrente è quello del forum (#66); senza, nell'anteprima, è chi si
	// sceglie dopo il link di accesso mandato su Telegram (#141). Con preview_link: true (solo dev)
	// valgono tutti e due (#44).
	bridge, forumLogin, forumCookie, url string
	anteprima                            bool
	// Gruppi da config/groups.yaml (ADR 0022, #140): un file sbagliato ferma l'avvio.
	gruppi gruppiUtenti
	// Con smtp.host, anche l'accesso con link via mail (#142).
	mail *accessoMail
}

func leggiConfigServe() (configServe, error) {
	var a configurazione
	c := configServe{dist: a.dentro("dist"), addr: confOr("addr", ":8080"), prefisso: cfg["prefix"],
		bridge: cfg["bridge"], forumLogin: cfg["forum_login"]}
	c.anteprima = c.bridge == "" || cfg["preview_link"] == "true"
	if c.bridge != "" {
		c.forumCookie = a.serve("forum_cookie")
	}
	if c.anteprima {
		c.url = a.serve("url")
	}
	// Prima le chiavi che mancano: senza GERBILLO_DATA anche groups.yaml manca.
	if err := a.errore(); err != nil {
		return c, err
	}
	g, err := gruppiDaConfig(&a)
	if err != nil {
		return c, err
	}
	c.mail = accessoMailDaConfig(&a, g)
	if err := a.errore(); err != nil {
		return c, err
	}
	c.gruppi = g
	if c.mail != nil {
		c.mail.gruppi = g
	}
	return c, nil
}

func serve() error {
	c, err := leggiConfigServe()
	if err != nil {
		return err
	}
	var uc utenteCorrente
	var link string
	var b *bridgeForum
	if c.bridge != "" {
		b = nuovoBridge(c.bridge, c.forumLogin, c.forumCookie, c.gruppi)
		uc = b
	}
	if c.anteprima {
		var l *linkAnteprima
		l, link = nuovoLinkAnteprima(c.url, c.gruppi)
		// Senza bridge il forum non fa entrare, ma la pagina d'accesso si vede come in produzione.
		l.forum, l.bridge = c.forumLogin, b
		uc = l
	}
	if c.mail != nil {
		uc = conMail{c.mail, uc}
	}
	red, err := nuovaRedazione()
	if err != nil {
		log.Printf("modifica delle Foto non disponibile: %v", err)
	}
	// Con mysql.* il Backend sincronizza le Foto nuove da Coppermine (#133).
	var a configurazione
	if s, ogni := sincronizzazioneDaConfig(&a, red); a.errore() != nil {
		return a.errore()
	} else if s != nil {
		go s.gira(ogni)
	}
	var my *configMySQL
	if cfg["mysql.user"] != "" {
		var b configurazione
		cm := leggiConfigMySQL(&b)
		my = &cm
	}
	// Ogni giorno: le Correzioni degli account cancellati si chiudono (#46).
	if red != nil && red.correzioni != nil {
		go red.ogniGiorno(my, c.mail)
	}
	// Un messaggio solo all'avvio (avvio.go). Prima del copiatore: gli store che non rispondono
	// partono già come guasti, e il primo tentativo fallito non manda un altro messaggio.
	var righe []rigaAvvio
	if red != nil && red.copie != nil {
		righe = red.copie.controlla()
	}
	if red != nil {
		righe = append(righe, red.rigaCoda()...)
	}
	mandaAvvio(link, righe)
	if red != nil && red.copie != nil {
		if p := postinoDaConfig(&configurazione{}); p != nil {
			red.copie.posta = postaAdmin(p, func() ([]string, error) { return mailAdmin(my, c.gruppi) })
		}
		avvisiAdmin = red.copie.avvisi
		go red.copie.gira()
	}
	mux := http.NewServeMux()
	if esiste(filepath.Join(c.dist, "index.html")) {
		mux.Handle("/", http.FileServer(http.Dir(c.dist)))
	} else {
		mux.HandleFunc("/", home)
	}
	rotteBackend(mux, uc, red)
	var h http.Handler = mux
	// Come nginx nell'anteprima, che toglie /gerbillo/: serve ai test end-to-end (e2e/).
	if c.prefisso != "" {
		h = http.StripPrefix(strings.TrimSuffix(c.prefisso, "/"), mux)
	}
	log.Printf("gerbillo %s@%s in ascolto su %s", branch, commit, c.addr)
	return ascoltaFinoAlSegnale(&http.Server{Addr: c.addr, Handler: h}, red)
}

// tempoArresto è quanto si aspetta, dopo SIGTERM, che finiscano le richieste, il salvataggio e il
// build in corso (#152). Il container deve concederne almeno altrettanto (docker stop -t, systemd
// TimeoutStopSec): oltre, il processo muore comunque, e al riavvio si toglie .git/index.lock.
const tempoArresto = 60 * time.Second

// ascoltaFinoAlSegnale serve finché non arriva SIGTERM o Ctrl-C, poi si ferma in ordine: niente
// richieste nuove, si aspettano quelle in corso, poi il salvataggio e il build (#152).
func ascoltaFinoAlSegnale(srv *http.Server, red *redazione) error {
	segnali := make(chan os.Signal, 1)
	signal.Notify(segnali, syscall.SIGTERM, os.Interrupt)
	fine := make(chan error, 1)
	go func() { fine <- srv.ListenAndServe() }()
	select {
	case err := <-fine:
		return err
	case s := <-segnali:
		log.Printf("%v: arresto ordinato, al massimo %s", s, tempoArresto)
	}
	ctx, annulla := context.WithTimeout(context.Background(), tempoArresto)
	defer annulla()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("arresto: richieste ancora aperte: %v", err)
	}
	if red != nil {
		red.ferma(ctx)
	}
	log.Print("arresto completato")
	return nil
}

// apiTelegram è una variabile per i test.
var apiTelegram = "https://api.telegram.org"

// clientTelegram ha un timeout: senza, un Telegram che non risponde bloccherebbe l'accesso all'anteprima.
var clientTelegram = &http.Client{Timeout: 15 * time.Second}

// telegram manda il messaggio e ne restituisce l'id.
func telegram(testo string) (int, error) {
	var risposta struct {
		Result struct {
			MessageID int `json:"message_id"`
		} `json:"result"`
	}
	err := chiamaTelegram("sendMessage", url.Values{"text": {testo}, "parse_mode": {"HTML"}}, &risposta)
	return risposta.Result.MessageID, err
}

func telegramCancella(id int) error {
	return chiamaTelegram("deleteMessage", url.Values{"message_id": {strconv.Itoa(id)}}, nil)
}

// chiamaTelegram chiama un metodo della Bot API sulla chat configurata. Con risposta non nil
// vi decodifica il JSON restituito.
func chiamaTelegram(metodo string, v url.Values, risposta any) error {
	tok, chat := cfg["telegram.token"], cfg["telegram.chat_id"]
	if tok == "" || chat == "" {
		return fmt.Errorf("telegram.token o telegram.chat_id mancanti")
	}
	v.Set("chat_id", chat)
	r, err := clientTelegram.PostForm(apiTelegram+"/bot"+tok+"/"+metodo, v)
	if ue := (*url.Error)(nil); errors.As(err, &ue) {
		return fmt.Errorf("telegram %s: %w", metodo, ue.Err) // l'URL contiene il token: fuori dall'errore
	} else if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", r.StatusCode)
	}
	if risposta == nil {
		return nil
	}
	return json.NewDecoder(r.Body).Decode(risposta)
}

func home(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	fmt.Fprintf(w, "Gerbillo %s: la Gallery pubblica non è stata generata. Backend: admin/\n", striscia())
}

// adminSenzaRedazione è la home del Backend quando manca il Repository dei contenuti.
func adminSenzaRedazione(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/admin/" {
		http.NotFound(w, r)
		return
	}
	mostraPagina(w, r, "home", "Gerbillo", corpoHome{})
}

// conBarra rimanda alla stessa pagina con la barra finale, con un Location relativo.
func conBarra(w http.ResponseWriter, r *http.Request) {
	rimanda(w, path.Base(r.URL.Path)+"/")
}

func esiste(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// suffissoTemporaneo distingue i file temporanei di scriviAtomico: registra non li mette nei commit.
const suffissoTemporaneo = ".tmp-"

// scriviAtomico scrive d in p su un file temporaneo nella stessa cartella e poi fa rename:
// un disco pieno o un errore a metà non lasciano un file troncato (#87).
func scriviAtomico(p string, d []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), "."+filepath.Base(p)+suffissoTemporaneo+"*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(d)
	err = errors.Join(err, tmp.Chmod(0o644), tmp.Close())
	if err == nil {
		err = os.Rename(tmp.Name(), p)
	}
	if err != nil {
		os.Remove(tmp.Name()) // l'errore che conta è quello della scrittura
	}
	return err
}
