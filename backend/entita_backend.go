package main

// Elenco e scheda delle Entità nel Backend (#62, ADR 0018 e 0019): le Entità delle due fonti,
// con il filtro «Senza pagina» per quelle della sola Gallery. Si modificano solo queste: un file
// entita/<sezione>/<nome>.yaml nel Repository dei contenuti, con un commit, lo stesso lock dei
// salvataggi delle Foto e Annulla (#59). Chi crea non sceglie lo Slug: lo genera il sistema da
// tipo e nome, con un numero se è occupato. Le aree le propone Nominatim, e il valore a mano vince.

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// fileEntitaGallery è il file entita/<sezione>/<nome>.yaml.
type fileEntitaGallery struct {
	Title       string `yaml:"title"`
	Geolocation struct {
		Stato     string `yaml:"stato,omitempty"`
		Regione   string `yaml:"regione,omitempty"`
		Provincia string `yaml:"provincia,omitempty"`
		Coords    *struct {
			Latitudine  float64 `yaml:"latitudine"`
			Longitudine float64 `yaml:"longitudine"`
		} `yaml:"coords,omitempty"`
	} `yaml:"geolocation"`
	Aliases []string `yaml:"aliases,omitempty"`
}

// rigaEntita è un'Entità nell'elenco.
type rigaEntita struct {
	Slug, Nome, Sezione, Aree string
	SenzaPagina               bool
	Foto                      int
}

type corpoEntita struct {
	Superflui   []string // file entita/ che il sito rende superflui (#72)
	Righe       []rigaEntita
	SenzaPagina bool
	Sezioni     []string // per «Crea»
	Errore      string
}

// schedaEntita è la scheda di un'Entità.
type schedaEntita struct {
	Slug, Sezione, Nome               string
	Stato, Regione, Provincia, Punto  string
	Alias                             string // uno per riga
	Proposte                          []propostaArea
	Modificabile                      bool         // solo le Entità della Gallery
	AltreGallery                      []rigaEntita // per «Unisci» (#71)
	ProposteSito                      []rigaEntita // pagine del sito con un nome simile (#72)
	Foto                              int
	Errore, Salvato, Avviso, Pubblica string
}

// propostaArea è un valore di Nominatim diverso da quello scritto, che non lo sovrascrive.
type propostaArea struct {
	Campo, Etichetta, Valore string
}

var sezioniEntita = map[string]string{"dighe": "Diga", "centrali": "Centrale", "opere": "Opera", "eventi": "Evento"}

func (r *redazione) entitaUnite() (*entitaUnite, error) {
	return leggiEntita(r.contenuti, r.indice, nuovoLivello(r.contenuti, ""))
}

func fotoPerSlug(idx *indiceRedazione) map[string]int {
	n := map[string]int{}
	for _, f := range idx.Foto {
		for _, s := range f.Slug {
			n[s]++
		}
	}
	return n
}

func areeDi(e entita) string {
	var v []string
	for _, x := range []string{e.Geolocation.Provincia, e.Geolocation.Regione, e.Geolocation.Stato} {
		if x != "" {
			v = append(v, x)
		}
	}
	return strings.Join(v, ", ")
}

// paginaEntita risponde a /admin/entita/…: l'elenco, la scheda, «nuova».
func (r *redazione) paginaEntita(w http.ResponseWriter, req *http.Request) {
	resto := strings.Trim(strings.TrimPrefix(req.URL.Path, "/admin/entita"), "/")
	switch {
	case resto == "":
		r.elencoEntita(w, req)
	case resto == "nuova" && req.Method == http.MethodPost:
		r.creaEntita(w, req)
	case resto == "simili":
		r.simili(w, req)
	case resto == "da-album":
		r.daAlbum(w, req)
	case slugValido(resto):
		r.schedaEntita(w, req, resto)
	default:
		http.NotFound(w, req)
	}
}

func (r *redazione) elencoEntita(w http.ResponseWriter, req *http.Request) {
	u, err := r.entitaUnite()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	n := fotoPerSlug(r.indiceCorrente())
	if req.Method == http.MethodPost {
		if err := r.togliSuperfluo(req.PostFormValue("togli"), utenteDi(req)); err != nil {
			mostraPagina(w, req, "entita-errore", "Non fatto", err.Error())
			return
		}
		rimanda(w, "./")
		return
	}
	c := corpoEntita{SenzaPagina: req.URL.Query().Get("senza-pagina") == "1", Sezioni: chiaviOrdinate(sezioniEntita), Superflui: r.superflui(u.idx)}
	for _, e := range u.idx {
		if c.SenzaPagina && !e.Draft {
			continue
		}
		c.Righe = append(c.Righe, rigaEntita{Slug: e.Slug, Nome: e.Title, Sezione: e.Slug[:strings.Index(e.Slug, "/")],
			Aree: areeDi(e), SenzaPagina: e.Draft, Foto: n[e.Slug]})
	}
	slices.SortFunc(c.Righe, func(a, b rigaEntita) int {
		return cmp.Or(cmp.Compare(a.Sezione, b.Sezione), cmp.Compare(a.Nome, b.Nome))
	})
	mostraPagina(w, req, "entita", "Entità", c)
}

// slugPer è lo Slug di un'Entità nuova: sezione/nome in minuscolo, senza accenti, e con un
// numero se è già preso da un'Entità o da un Alias.
func slugPer(sezione, nome string, occupato func(string) bool) string {
	var b strings.Builder
	trattino := false
	for _, c := range strings.ToLower(nome) {
		if s, ok := senzaAccento[c]; ok {
			c = s
		}
		switch {
		case c >= 'a' && c <= 'z' || c >= '0' && c <= '9':
			b.WriteRune(c)
			trattino = false
		case !trattino && b.Len() > 0:
			b.WriteByte('-')
			trattino = true
		}
	}
	base := sezione + "/" + strings.TrimSuffix(b.String(), "-")
	if strings.HasSuffix(base, "/") {
		base += "entita"
	}
	s := base
	for i := 2; occupato(s); i++ {
		s = base + "-" + strconv.Itoa(i)
	}
	return s
}

var senzaAccento = map[rune]rune{'à': 'a', 'á': 'a', 'â': 'a', 'ä': 'a', 'è': 'e', 'é': 'e', 'ê': 'e', 'ë': 'e', 'ì': 'i', 'í': 'i',
	'î': 'i', 'ï': 'i', 'ò': 'o', 'ó': 'o', 'ô': 'o', 'ö': 'o', 'ù': 'u', 'ú': 'u', 'û': 'u', 'ü': 'u', 'ç': 'c', 'ñ': 'n'}

func (r *redazione) fileDiEntita(slug string) string {
	return filepath.Join(r.contenuti, "entita", filepath.FromSlash(slug)+".yaml")
}

func (r *redazione) leggiFileEntita(slug string) (*fileEntitaGallery, error) {
	b, err := os.ReadFile(r.fileDiEntita(slug))
	if err != nil {
		return nil, err
	}
	f := &fileEntitaGallery{}
	return f, yaml.Unmarshal(b, f)
}

// scriviEntita scrive il file e ne fa il commit; chi la chiama tiene r.salvataggio.
func yamlDi(f *fileEntitaGallery) ([]byte, error) { return yaml.Marshal(f) }

func (r *redazione) scriviEntita(slug string, f *fileEntitaGallery, msg string, u *utente) error {
	b, err := yamlDi(f)
	if err != nil {
		return err
	}
	if err := scriviAtomico(r.fileDiEntita(slug), b); err != nil {
		return err
	}
	if err := registra(r.contenuti, "entita", msg, autoreCommit(u)); err != nil {
		return err
	}
	r.cache.mu.Lock()
	r.cache.voci = nil // i suggerimenti rileggono le Entità
	r.cache.mu.Unlock()
	r.richiediBuild()
	return nil
}

// proponiAree chiede a Nominatim le aree del punto: riempie i campi vuoti e propone gli altri.
func (r *redazione) proponiAree(f *fileEntitaGallery, c *schedaEntita) {
	if r.nominatim == nil || f.Geolocation.Coords == nil {
		return
	}
	a, err := r.nominatim.aree(f.Geolocation.Coords.Latitudine, f.Geolocation.Coords.Longitudine)
	if err != nil {
		c.Avviso = "Nominatim non risponde: le aree restano come sono. Riprova con «Ricalcola dal punto»."
		return
	}
	for _, x := range []struct {
		campo, etichetta string
		attuale          *string
		nuovo            string
	}{{"stato", "Stato", &f.Geolocation.Stato, a.Stato}, {"regione", "Regione", &f.Geolocation.Regione, a.Regione},
		{"provincia", "Provincia", &f.Geolocation.Provincia, a.Provincia}} {
		switch {
		case x.nuovo == "" || x.nuovo == *x.attuale:
		case *x.attuale == "":
			*x.attuale = x.nuovo
		default:
			c.Proposte = append(c.Proposte, propostaArea{x.campo, x.etichetta, x.nuovo})
		}
	}
}

func (r *redazione) creaEntita(w http.ResponseWriter, req *http.Request) {
	sezione, nome := req.PostFormValue("sezione"), strings.TrimSpace(req.PostFormValue("nome"))
	if _, ok := sezioniEntita[sezione]; !ok || nome == "" {
		http.Error(w, "Servono tipo e nome.", http.StatusBadRequest)
		return
	}
	r.salvataggio.Lock()
	defer r.salvataggio.Unlock()
	u, err := r.entitaUnite()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	slug := slugPer(sezione, nome, func(s string) bool {
		return u.rimandi[s] != "" || esiste(r.fileDiEntita(s)) || slices.ContainsFunc(u.idx, func(e entita) bool { return e.Slug == s })
	})
	f := &fileEntitaGallery{Title: nome}
	var c schedaEntita
	if p := strings.TrimSpace(req.PostFormValue("geolocation.coords")); p != "" {
		lat, lon, err := interpretaPunto(p)
		if err != nil {
			http.Error(w, "Punto geografico non valido.", http.StatusBadRequest)
			return
		}
		f.Geolocation.Coords = &struct {
			Latitudine  float64 `yaml:"latitudine"`
			Longitudine float64 `yaml:"longitudine"`
		}{lat, lon}
		r.proponiAree(f, &c)
	}
	if err := r.scriviEntita(slug, f, "entità "+slug+": creata\n\nCreata dal Backend (#62).", utenteDi(req)); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// «Non è nell'elenco» nella scheda della Foto (#63): l'opzione per i chip, senza lasciare la scheda.
	if strings.Contains(req.Header.Get("Accept"), "application/json") {
		entitaCreataJSON(w, r.vociNote(), slug, nome)
		return
	}
	rimanda(w, "../entita/"+slug) // relativo a /admin/entita/nuova
}

func (r *redazione) schedaEntita(w http.ResponseWriter, req *http.Request, slug string) {
	u, err := r.entitaUnite()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	i := slices.IndexFunc(u.idx, func(e entita) bool { return e.Slug == slug })
	if i < 0 {
		http.NotFound(w, req)
		return
	}
	e := u.idx[i]
	c := schedaEntita{Slug: slug, Sezione: slug[:strings.Index(slug, "/")], Nome: e.Title, Modificabile: e.Draft,
		Foto: fotoPerSlug(r.indiceCorrente())[slug], Pubblica: "../" + slug + "/"}
	var f *fileEntitaGallery
	if e.Draft {
		if f, err = r.leggiFileEntita(slug); errors.Is(err, os.ErrNotExist) {
			c.Modificabile = false // viene dal seme dell'anteprima o da un Livello sovrapposto
		} else if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if req.Method == http.MethodPost && c.Modificabile {
		if r.azioneEntita(w, req, slug) {
			return
		}
		r.salvaEntita(req, slug, f, &c)
	}
	if c.Modificabile {
		c.ProposteSito = proposteSito(e, u.idx)
		for _, x := range u.idx {
			if x.Draft && x.Slug != slug {
				c.AltreGallery = append(c.AltreGallery, rigaEntita{Slug: x.Slug, Nome: x.Title})
			}
		}
	}
	if f != nil && c.Modificabile {
		c.Nome, c.Stato, c.Regione, c.Provincia = f.Title, f.Geolocation.Stato, f.Geolocation.Regione, f.Geolocation.Provincia
		c.Alias = strings.Join(f.Aliases, "\n")
		if p := f.Geolocation.Coords; p != nil {
			c.Punto = testoPunto(p.Latitudine, p.Longitudine)
		}
	} else {
		c.Stato, c.Regione, c.Provincia = e.Geolocation.Stato, e.Geolocation.Regione, e.Geolocation.Provincia
		if p := e.Geolocation.Coords; p != nil {
			c.Punto = testoPunto(p.Latitudine, p.Longitudine)
		}
	}
	mostraPagina(w, req, "entita-scheda", c.Nome, c)
}

// salvaEntita applica il modulo: con un punto nuovo, o con «Ricalcola dal punto», chiede le
// aree a Nominatim, che riempie i campi vuoti e propone gli altri.
func (r *redazione) salvaEntita(req *http.Request, slug string, f *fileEntitaGallery, c *schedaEntita) {
	r.salvataggio.Lock()
	defer r.salvataggio.Unlock()
	prima := *f
	f.Title = strings.TrimSpace(req.PostFormValue("title"))
	if f.Title == "" {
		c.Errore = "Non salvato: il nome non può essere vuoto."
		*f = prima
		return
	}
	f.Geolocation.Stato = strings.TrimSpace(req.PostFormValue("stato"))
	f.Geolocation.Regione = strings.TrimSpace(req.PostFormValue("regione"))
	f.Geolocation.Provincia = strings.TrimSpace(req.PostFormValue("provincia"))
	f.Aliases = nil
	u, _ := r.entitaUnite()
	for _, a := range strings.Split(req.PostFormValue("aliases"), "\n") {
		a = strings.TrimSpace(a)
		switch {
		case a == "":
		case !slugValido(a):
			c.Errore = fmt.Sprintf("Non salvato: l'Alias %q non è uno Slug (sezione/nome).", a)
		case u != nil && slices.ContainsFunc(u.idx, func(e entita) bool { return e.Slug == a }):
			c.Errore = fmt.Sprintf("Non salvato: %s è già un'Entità.", a)
		default:
			f.Aliases = append(f.Aliases, a)
		}
	}
	if c.Errore != "" {
		*f = prima
		return
	}
	nuovoPunto := false
	if p := strings.TrimSpace(req.PostFormValue("geolocation.coords")); p == "" {
		f.Geolocation.Coords = nil
	} else if lat, lon, err := interpretaPunto(p); err != nil {
		c.Errore = "Non salvato: Punto geografico non valido."
		*f = prima
		return
	} else {
		nuovoPunto = prima.Geolocation.Coords == nil || prima.Geolocation.Coords.Latitudine != lat || prima.Geolocation.Coords.Longitudine != lon
		f.Geolocation.Coords = &struct {
			Latitudine  float64 `yaml:"latitudine"`
			Longitudine float64 `yaml:"longitudine"`
		}{lat, lon}
	}
	if nuovoPunto || req.PostFormValue("azione") == "ricalcola" {
		r.proponiAree(f, c)
	}
	var cambiati []string
	if f.Title != prima.Title {
		cambiati = append(cambiati, "title")
	}
	if f.Geolocation != prima.Geolocation && (nuovoPunto || f.Geolocation.Stato != prima.Geolocation.Stato ||
		f.Geolocation.Regione != prima.Geolocation.Regione || f.Geolocation.Provincia != prima.Geolocation.Provincia ||
		(f.Geolocation.Coords == nil) != (prima.Geolocation.Coords == nil)) {
		cambiati = append(cambiati, "geolocation")
	}
	if !slices.Equal(f.Aliases, prima.Aliases) {
		cambiati = append(cambiati, "aliases")
	}
	if len(cambiati) == 0 {
		c.Salvato = "Nessun campo cambiato."
		return
	}
	msg := "entità " + slug + ": " + strings.Join(cambiati, ", ") + "\n\nModifica dal Backend (#62)."
	if err := r.scriviEntita(slug, f, msg, utenteDi(req)); err != nil {
		c.Errore = "Non salvato: " + err.Error()
		*f = prima
		return
	}
	c.Salvato = "Salvato: " + strings.Join(cambiati, ", ") + ". La Gallery cambia dopo il build."
}
