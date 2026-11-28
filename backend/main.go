// Command gerbillo è il Backend di Gerbillo (ADR 0007).
// Sottocomandi: serve, l'anteprima dev (ADR 0011) con un admin protetto da una
// link di accesso inviato via Telegram (#141) e la modifica diretta delle Foto (#43);
// importa, l'Importazione da Coppermine (#9), con il rapporto sulla Mappatura degli
// album (#10, #38); indice-entita, l'Indice delle Entità provvisorio.
// varianti, le Varianti WebP (#11); build, la Gallery pubblica (#12).
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // l'immagine distroless non ha i fusi orari
)

// Impostati in build con -ldflags "-X main.branch=… -X main.commit=…".
var branch, commit = "locale", "sconosciuto"

var roma, _ = time.LoadLocation("Europe/Rome")

var avvio = time.Now()

// comandi sono i sottocomandi oltre a serve. importa si aggiunge solo con -tags migrazione.
var comandi = map[string]func([]string) error{"indice-entita": indiceEntita, "varianti": generaVarianti, "build": build}

func main() {
	if len(os.Args) >= 2 && comandi[os.Args[1]] != nil {
		if err := comandi[os.Args[1]](os.Args[2:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) < 2 || os.Args[1] != "serve" {
		nomi := slices.Sorted(maps.Keys(comandi))
		fmt.Fprintln(os.Stderr, "uso: gerbillo serve | "+strings.Join(nomi, " | "))
		os.Exit(2)
	}
	// Con GERBILLO_BRIDGE l'utente corrente è quello del forum (#66). Nell'anteprima, che non ha
	// il forum, è chi si sceglie dopo il link di accesso mandato su Telegram (#141).
	var uc utenteCorrente
	if u := os.Getenv("GERBILLO_BRIDGE"); u != "" {
		cookie := os.Getenv("GERBILLO_FORUM_COOKIE")
		if cookie == "" {
			fmt.Fprintln(os.Stderr, "GERBILLO_FORUM_COOKIE mancante: il cookie_name di phpBB, per esempio phpbb3_brrc7")
			os.Exit(2)
		}
		uc = nuovoBridge(u, os.Getenv("GERBILLO_FORUM_LOGIN"), cookie)
	} else {
		base := os.Getenv("GERBILLO_URL")
		if base == "" {
			fmt.Fprintln(os.Stderr, "GERBILLO_URL mancante: l'URL pubblico del Backend senza admin/, per il link di accesso")
			os.Exit(2)
		}
		uc = nuovoLinkAnteprima(base)
	}
	// Nell'anteprima la Gallery pubblica generata in CI sta in /dist (ADR 0011, 0012); quella
	// rigenerata dopo una modifica (#43) sta in /tmp/dist, con i soli file cambiati, e vince.
	dist := envOr("GERBILLO_DIST", "/dist")
	modifiche := envOr("GERBILLO_DIST_MODIFICHE", "/tmp/dist")
	red, err := redazioneAnteprima(envOr("GERBILLO_SEME", "/seme"), envOr("GERBILLO_CONTENUTI", "/tmp/contenuti"), dist, modifiche,
		envOr("GERBILLO_REDAZIONE", "/tmp/redazione.json"))
	if err != nil {
		log.Printf("modifica delle Foto non disponibile: %v", err)
	}
	mux := http.NewServeMux()
	if esiste(filepath.Join(dist, "index.html")) {
		mux.Handle("/", http.FileServer(sovrapposte{http.Dir(modifiche), http.Dir(dist)}))
	} else {
		mux.HandleFunc("/", home)
	}
	rotteBackend(mux, uc, red)
	var h http.Handler = mux
	// Come nginx nell'anteprima, che toglie /gerbillo/: serve ai test end-to-end (e2e/).
	if p := os.Getenv("GERBILLO_PREFISSO"); p != "" {
		h = http.StripPrefix(strings.TrimSuffix(p, "/"), mux)
	}
	addr := envOr("GERBILLO_ADDR", ":8080")
	log.Printf("gerbillo %s@%s in ascolto su %s", branch, commit, addr)
	log.Fatal(http.ListenAndServe(addr, h))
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
	tok, chat := os.Getenv("TELEGRAM_TOKEN"), os.Getenv("TELEGRAM_CHAT_ID")
	if tok == "" || chat == "" {
		return fmt.Errorf("TELEGRAM_TOKEN o TELEGRAM_CHAT_ID mancanti")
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

// adminSenzaRedazione è la home del Backend quando manca il seme della modifica delle Foto.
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

// sovrapposte serve ogni file dalla prima cartella che lo ha.
type sovrapposte []http.Dir

func (s sovrapposte) Open(nome string) (http.File, error) {
	// Le pagine che il build della prima cartella ha tolto non si servono dalle altre (#93).
	// ponytail: legge .rimosse a ogni richiesta; una cache sul tempo di modifica se pesasse.
	rel := strings.TrimPrefix(path.Clean("/"+nome), "/")
	if rel == fileRimosse {
		return nil, os.ErrNotExist
	}
	if b, err := os.ReadFile(filepath.Join(string(s[0]), fileRimosse)); err == nil {
		// Una cartella senza più index.html sparisce anche lei: niente elenco dei file.
		if r := strings.Split(string(b), "\n"); slices.Contains(r, rel) || slices.Contains(r, path.Join(rel, "index.html")) {
			return nil, os.ErrNotExist
		}
	}
	var primo error
	for _, d := range s {
		f, err := d.Open(nome)
		if err == nil {
			return f, nil
		}
		if primo == nil {
			primo = err
		}
	}
	return nil, primo
}

func esiste(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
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
