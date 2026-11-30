package main

// Elenco delle Foto del Backend (#49): l'indice redazione.json, scritto dal build con i
// valori risolti delle Foto pubblicate, compresi i tag interni che la Gallery pubblica non
// mostra. Il Backend lo tiene in memoria e lo ricarica a fine build: l'elenco e i filtri
// non leggono mai i YAML. Non si calcolano risultati parziali durante un build.

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// fotoIndice è una Foto nell'indice della redazione.
type fotoIndice struct {
	Pid          string   `json:"pid"`
	Titolo       string   `json:"titolo,omitempty"`
	Descrizione  string   `json:"descrizione,omitempty"`
	Slug         []string `json:"slug,omitempty"`
	Categorie    []string `json:"categorie,omitempty"`
	Tag          []string `json:"tag,omitempty"` // compresi gli interni
	Autori       []string `json:"autori,omitempty"`
	Datazione    string   `json:"datazione,omitempty"`
	User3        string   `json:"user3,omitempty"`
	Aid          int      `json:"aid"`
	Album        string   `json:"album,omitempty"`
	Contributore *struct {
		ID   string `json:"id"`
		Nome string `json:"nome"`
	} `json:"contributore,omitempty"`
	Formato formato `json:"formato"`
	Data    string  `json:"data,omitempty"` // Data di caricamento, RFC 3339
	Mini    string  `json:"mini"`           // URL della miniatura, come nella Gallery pubblica
}

type indiceRedazione struct {
	Generato time.Time    `json:"generato"`
	Foto     []fotoIndice `json:"foto"` // per album, poi per pid
	Avvisi   []string     `json:"avvisi,omitempty"`
	perPid   map[string]int
}

// scriviIndiceRedazione è la parte del build che scrive redazione.json (build -redazione).
func (b *builder) scriviIndiceRedazione(p string) error {
	idx := indiceRedazione{Generato: time.Now(), Avvisi: b.c.avvisiRedazione()}
	for _, f := range b.c.foto {
		v := fotoIndice{Pid: f.Pid, Titolo: f.Title, Descrizione: f.Description, Slug: f.Slug, Categorie: f.Categories,
			Tag: f.Tags, Autori: f.Authors, Datazione: f.Datazione, User3: f.Coppermine.Data, Aid: f.Coppermine.Aid,
			Album: b.c.album.Album[f.Coppermine.Aid].Title, Formato: f.Formato, Data: f.Date, Mini: b.mini(f)}
		if c := f.Contributore; c != nil {
			v.Contributore = &struct {
				ID   string `json:"id"`
				Nome string `json:"nome"`
			}{c.ID, c.Nome}
		}
		idx.Foto = append(idx.Foto, v)
	}
	ordinaIndice(idx.Foto)
	d, err := json.Marshal(idx)
	if err != nil {
		return err
	}
	return scriviAtomico(p, d)
}

// avvisiRedazione sono le cose da sistemare per i Moderatori (#91): gli avvisi delle Entità
// e gli Slug sconosciuti, una riga per Slug perché le Foto di un album sono spesso centinaia.
func (c *contenuti) avvisiRedazione() []string {
	perSlug := map[string]int{}
	for _, s := range c.ignoti {
		_, slug, _ := strings.Cut(s, ": ")
		perSlug[slug]++
	}
	avvisi := slices.Clone(c.avvisi)
	for _, s := range chiaviOrdinate(perSlug) {
		avvisi = append(avvisi, fmt.Sprintf("slug %s non è fra le Entità: %d Foto", s, perSlug[s]))
	}
	return avvisi
}

func ordinaIndice(fs []fotoIndice) {
	slices.SortFunc(fs, func(a, b fotoIndice) int { return cmp.Or(a.Aid-b.Aid, cmpPid(a.Pid, b.Pid)) })
}

func leggiIndiceRedazione(p string) (*indiceRedazione, error) {
	d, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	idx := &indiceRedazione{}
	if err := json.Unmarshal(d, idx); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	idx.perPid = make(map[string]int, len(idx.Foto))
	for i, f := range idx.Foto {
		idx.perPid[f.Pid] = i
	}
	return idx, nil
}

// caricaIndice legge l'indice più recente: quello dei build del Backend, altrimenti quello
// del seme. Senza nessuno dei due l'elenco è vuoto finché non finisce un build.
func (r *redazione) caricaIndice() error {
	var ultimo error
	for _, p := range []string{r.fileIndice, r.semeIndice} {
		if p == "" {
			continue
		}
		idx, err := leggiIndiceRedazione(p)
		if err == nil {
			r.elenco.Store(idx)
			// Il vecchio indice e il JSON letto sono qualche decina di MiB: si rendono subito
			// al sistema, perché il container ha 384 MiB (ADR 0011).
			debug.FreeOSMemory()
			return nil
		}
		ultimo = err
	}
	return ultimo
}

func (r *redazione) indiceCorrente() *indiceRedazione {
	if idx := r.elenco.Load(); idx != nil {
		return idx
	}
	return &indiceRedazione{}
}

// Filtri «Da sistemare»: ciascun tag interno, più due sulla Datazione.
const (
	senzaDatazione       = "senza-datazione"
	datazioneDaSistemare = "datazione-da-sistemare" // user3 c'è, ma nessuna Datazione: i residui di #39
	fotoPerPaginaBackend = 60
)

type daSistemare struct {
	chiave, nome, aiuto string
	vale                func(f *fotoIndice) bool
}

// conDatazioneDaSistemare è il filtro datazioneDaSistemare, usato anche da segni.
func conDatazioneDaSistemare(f *fotoIndice) bool {
	return f.Datazione == "" && strings.TrimSpace(f.User3) != ""
}

// filtriDaSistemare si calcola una volta: tagInterni e il vocabolario non cambiano.
// Il nome è l'etichetta del vocabolario; la sigla resta nell'aiuto, perché è il Tag da togliere.
var filtriDaSistemare = sync.OnceValue(func() []daSistemare {
	var d []daSistemare
	for _, t := range chiaviOrdinate(tagInterni) {
		v := vociTagInterni[t]
		aiuto := strings.TrimPrefix(v.Descrizione+" (tag "+t+")", " ")
		d = append(d, daSistemare{t, cmp.Or(v.Etichetta, t), aiuto, func(f *fotoIndice) bool { return slices.Contains(f.Tag, t) }})
	}
	return append(d,
		daSistemare{senzaDatazione, "Senza Datazione", "nessuna Datazione", func(f *fotoIndice) bool { return f.Datazione == "" }},
		daSistemare{datazioneDaSistemare, "Datazione da sistemare", "user3 di Coppermine c'è, ma non è diventato una Datazione",
			conDatazioneDaSistemare})
})

type miniaturaBackend struct {
	Pid                 string
	Titolo, Album, Mini string
	Link                string
	Segni               []segno
}

// segno è un «Da sistemare» di una Foto, mostrato sulla sua miniatura.
type segno struct {
	Nome    string
	Interno bool // un tag interno, con il colore Interno di DESIGN.md
}

// segni sono i «Da sistemare» che valgono per x, tranne quelli del filtro: lì li hanno tutte.
func (f filtro) segni(x *fotoIndice) []segno {
	var out []segno
	for _, d := range filtriDaSistemare() {
		// «Datazione da sistemare» dice già che la Datazione manca.
		if slices.Contains(f.sistemare, d.chiave) || !d.vale(x) || d.chiave == senzaDatazione && conDatazioneDaSistemare(x) {
			continue
		}
		out = append(out, segno{d.nome, tagInterni[d.chiave]})
	}
	return out
}

type corpoElencoBackend struct {
	Filtri               []voceFiltro
	Foto                 []miniaturaBackend
	Totale, Pagina       int
	Pagine               int
	Indietro, Avanti     string
	Aggiornato, Versione string
	Avviso               string // build in corso o in coda
	Query                string
	// Altri filtri e ordinamento (#57)
	Faccette      []faccetta
	Testo, Ordine string
	Ordinamenti   []opzioneFaccetta
	Attivi        int
	Sistemare     []string     // i «Da sistemare» attivi, da rimandare con il modulo
	Filtro        string       // la query del filtro senza la pagina: la selezione vale per lui (#50)
	Togli         []voceFiltro // con l'elenco vuoto: i filtri attivi, da togliere uno a uno
	UnaAllaVolta  string       // con un «Da sistemare» attivo: la prima Foto della coda (#128)
	FineCoda      bool         // si torna dalla coda finita
	DaAlbum       string       // con il filtro per album: «Crea dall'album» (#71)
}

func (r *redazione) avvisoBuild() string {
	inCorso, inCoda, _ := r.statoDelBuild()
	switch {
	case inCoda:
		return "Build in corso, poi un altro: l'elenco si aggiorna alla fine."
	case inCorso:
		return "Build in corso: l'elenco si aggiorna alla fine."
	}
	return ""
}

// elencoFoto risponde a /admin/foto/: la griglia filtrata e paginata.
func (r *redazione) elencoFoto(w http.ResponseWriter, req *http.Request) {
	idx := r.indiceCorrente()
	f := leggiFiltro(req.URL.Query())
	trovate := f.applica(idx)
	c := corpoElencoBackend{Filtri: f.vociDaSistemare(idx), Totale: len(trovate), Query: f.query(),
		Faccette: f.faccette(idx, r.vociNote().testoSlug), Testo: f.testo, Ordine: cmp.Or(f.ordine, "album"), Attivi: f.attivi(), Sistemare: f.sistemare,
		Filtro: f.valoriURL().Encode()}
	if len(f.sistemare) > 0 {
		c.UnaAllaVolta = r.primaDellaCoda(f)
	}
	if a := req.URL.Query().Get("a"); a != "" {
		c.DaAlbum = "entita/da-album?" + url.Values{"a": {a}}.Encode()
	}
	if req.URL.Query().Get("coda") == "finita" {
		c.FineCoda = true
	}
	for _, o := range ordinamenti {
		c.Ordinamenti = append(c.Ordinamenti, opzioneFaccetta{Valore: o.chiave, Testo: o.nome})
	}
	c.Pagine = max(1, (len(trovate)+fotoPerPaginaBackend-1)/fotoPerPaginaBackend)
	c.Pagina = min(max(1, atoi(req.URL.Query().Get("p"))), c.Pagine)
	pagina := func(k int) string {
		v := f.valoriURL()
		if k > 1 {
			v.Set("p", strconv.Itoa(k))
		}
		if q := v.Encode(); q != "" {
			return "foto/?" + q
		}
		return "foto/"
	}
	if c.Pagina > 1 {
		c.Indietro = pagina(c.Pagina - 1)
	}
	if c.Pagina < c.Pagine {
		c.Avanti = pagina(c.Pagina + 1)
	}
	for _, x := range trovate[min((c.Pagina-1)*fotoPerPaginaBackend, len(trovate)):min(c.Pagina*fotoPerPaginaBackend, len(trovate))] {
		c.Foto = append(c.Foto, miniaturaBackend{Pid: x.Pid, Titolo: x.Titolo, Album: x.Album, Mini: x.Mini, Link: "foto/" + x.Pid + c.Query, Segni: f.segni(x)})
	}
	if c.Totale == 0 && len(idx.Foto) > 0 { // senza indice togliere i filtri non serve
		c.Togli = f.togli(c.Faccette)
	}
	c.Versione, c.Aggiornato, c.Avviso = versioneIndice(idx), aggiornatoAlle(idx), r.avvisoBuild()
	mostraPagina(w, req, "elenco", "Foto", c)
}

func versioneIndice(idx *indiceRedazione) string {
	return strconv.FormatInt(idx.Generato.UnixMilli(), 10)
}

func aggiornatoAlle(idx *indiceRedazione) string {
	if idx.Generato.IsZero() {
		return ""
	}
	return idx.Generato.In(roma).Format("02/01 15:04")
}

// freschezza risponde a /admin/foto/freschezza, che l'elenco chiede ogni 5 secondi con htmx:
// se l'indice è cambiato fa ricaricare la pagina, altrimenti rimanda l'avviso del build.
func (r *redazione) freschezza(w http.ResponseWriter, req *http.Request) {
	idx := r.indiceCorrente()
	if req.URL.Query().Get("v") != versioneIndice(idx) {
		w.Header().Set("HX-Refresh", "true")
		return
	}
	mostraFrammento(w, "freschezza", corpoElencoBackend{Aggiornato: aggiornatoAlle(idx), Avviso: r.avvisoBuild(), Versione: versioneIndice(idx)})
}

// vicine sono la Foto precedente e la successiva di pid nell'elenco filtrato, e la sua posizione.
func (r *redazione) vicine(pid string, f filtro) (prima, dopo string, pos, tot int) {
	trovate := f.applica(r.indiceCorrente())
	i := slices.IndexFunc(trovate, func(x *fotoIndice) bool { return x.Pid == pid })
	if i < 0 {
		return "", "", 0, len(trovate)
	}
	if i > 0 {
		prima = trovate[i-1].Pid
	}
	if i+1 < len(trovate) {
		dopo = trovate[i+1].Pid
	}
	return prima, dopo, i + 1, len(trovate)
}

type corpoHome struct {
	Build      string
	Aggiornato string
	Filtri     []voceFiltro
	Totale     int
	Admin      bool
	Avvisi     []string
	Correzioni int  // il contatore della coda (#46)
	Originali  bool // il link alla pagina degli Originali, per l'admin (#186)
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// vociTagInterni sono etichette e aiuti dei tag interni, da tags_interni del vocabolario (#52).
var vociTagInterni = map[string]tagInterno{}
