package main

// gerbillo build (ADR 0012): genera la Gallery pubblica statica in dist/ dalla Foto
// pubblicata (pubblica.go). dist/ contiene solo HTML, CSS e l'Indice delle Foto: le
// Varianti stanno nella loro cartella e nginx le serve a /gallery/f/<pid>/<variante>.webp.
// Il build scrive una cartella nuova e la sostituisce alla vecchia con due rename: per un
// istante dist/ manca, e nginx risponde 404.
// ponytail: due rename, non atomico; uno symlink da scambiare se il 404 di un istante dà fastidio.

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

//go:embed modelli
var modelli embed.FS

// I modelli usano icona (SVG copiati dal sito, inseriti nel markup) e statico
// (URL di un file statico).
var pagine = template.Must(template.New("").Funcs(template.FuncMap{
	"icona":   icona,
	"statico": func(string) string { return "" },
}).ParseFS(modelli, "modelli/*.html"))

func icona(nome string) template.HTML {
	d, err := modelli.ReadFile("modelli/sito/icone/" + nome + ".svg")
	if err != nil {
		panic(err) // nome scritto nei modelli: un errore qui è un errore di battitura
	}
	return template.HTML(d)
}

// menu riproduce il menu principale del sito (config/_default e front matter delle sezioni).
var menu = []struct{ testo, percorso string }{
	{"Le dighe", "dighe/"}, {"Le centrali", "centrali/"}, {"Tecnica", "tecnica/"},
	{"Reportage", "reportage/"}, {"Biblioteca", "biblioteca/"}, {"Noi", "noi/"},
	{"Mappa", "mappa/"}, {"Forum", "forum/"}, {"Gallery", ""},
}

// fileSito sono le copie dei file del Sito principale unite in statico/stile.css,
// nell'ordine degli @import di main.css; poi le regole proprie della Gallery.
var fileSito = []string{"sito/tachyons.css", "sito/leaflet.css", "sito/map.control.verticalexpand.css",
	"sito/map.css", "sito/search.css", "sito/main.css", "stile.css"}

const perPagina = 240

type opzioniBuild struct {
	base     string // prefisso degli URL: /gallery/ in produzione, / nell'anteprima
	media    string // "" = Varianti; altrimenti URL di albums/ di Coppermine (anteprima)
	pubblico string // URL assoluto della Gallery, per la Copia per il forum
	sito     string // URL del Sito principale
	striscia string // branch e commit dell'anteprima, in fondo al footer
	// confronta: una Gallery già generata. Il build scrive solo i file diversi da quelli lì:
	// nell'anteprima il /tmp del container non contiene la Gallery intera (#43).
	confronta string
}

// opzioniDaAmbiente legge le opzioni del build. Le usa anche il Backend, per mostrare nella
// scheda le stesse immagini della Gallery (#55). I default sono quelli della produzione.
func opzioniDaAmbiente() opzioniBuild {
	return opzioniBuild{
		base:     envOr("GERBILLO_BASE", "/gallery/"),
		media:    os.Getenv("GERBILLO_ALBUMS_URL"), // anteprima: albums/ di Coppermine al posto delle Varianti
		pubblico: envOr("GERBILLO_PUBLIC_URL", "https://progettodighe.it/gallery/"),
		sito:     envOr("GERBILLO_SITE_URL", "https://progettodighe.it/"),
		striscia: os.Getenv("GERBILLO_BANNER"),
	}
}

func build(args []string) error {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	senzaIndice := fs.Bool("senza-indice", false, "solo le Entità di entita/, senza GERBILLO_INDEX né link al sito")
	confronta := fs.String("confronta", "", "Gallery già generata: scrive solo i file diversi (anteprima)")
	redazione := fs.String("redazione", "", "file in cui scrivere l'indice della redazione per il Backend (#49)")
	fs.Parse(args)
	var a ambiente
	contenuti, dist := a.serve("GERBILLO_CONTENTS"), a.serve("GERBILLO_DIST")
	indice := ""
	if !*senzaIndice {
		indice = a.serve("GERBILLO_INDEX")
	}
	if err := a.errore(); err != nil {
		return err
	}
	// Il flag esplicito: un GERBILLO_INDEX dimenticato toglierebbe in silenzio le Entità del sito.
	if *senzaIndice && os.Getenv("GERBILLO_INDEX") != "" {
		return errors.New("uno solo fra GERBILLO_INDEX e -senza-indice")
	}
	o := opzioniDaAmbiente()
	o.confronta = *confronta
	cb := configBuild{contenuti: contenuti, dist: dist, indice: indice,
		arricchimento: os.Getenv("GERBILLO_ENRICHMENT"), redazione: *redazione, o: o}
	if p := os.Getenv("GERBILLO_VOCABULARY"); p != "" {
		voc, err := leggiVocabolario(p)
		if err != nil {
			return err
		}
		cb.etichette = voc.Etichette
	}
	return eseguiBuild(cb)
}

// configBuild è quello che serve a un build: build lo legge dall'ambiente e dai flag.
type configBuild struct {
	contenuti, dist, indice, arricchimento string
	redazione                              string // facoltativo: dove scrivere l'indice della redazione
	o                                      opzioniBuild
	etichette                              map[string]string // delle Categorie, dal vocabolario (#73)
}

func eseguiBuild(cb configBuild) error {
	contenuti, dist, o := cb.contenuti, cb.dist, cb.o
	inizio := time.Now()
	cont, err := leggiContenuti(contenuti, cb.indice, nuovoLivello(contenuti, cb.arricchimento))
	if err != nil {
		return err
	}
	nuova := strings.TrimSuffix(dist, "/") + ".nuova"
	os.RemoveAll(nuova)
	if err := os.MkdirAll(nuova, 0o755); err != nil { // con -confronta può restare vuota
		return err
	}
	b := &builder{opzioniBuild: o, c: cont, dir: nuova, etichette: cb.etichette}
	pagine.Funcs(template.FuncMap{"statico": b.statico})
	if err := b.tutto(); err != nil {
		return err
	}
	if cb.redazione != "" {
		if err := b.scriviIndiceRedazione(cb.redazione); err != nil {
			return err
		}
	}
	if err := b.scriviRimosse(); err != nil {
		return err
	}
	vecchia := strings.TrimSuffix(dist, "/") + ".vecchia"
	os.RemoveAll(vecchia)
	if err := os.Rename(dist, vecchia); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(nuova, dist); err != nil {
		return err
	}
	os.RemoveAll(vecchia)
	for _, s := range cont.ignoti {
		fmt.Fprintln(os.Stderr, "slug sconosciuto:", s)
	}
	for _, s := range cont.avvisi {
		fmt.Fprintln(os.Stderr, "da sistemare:", s)
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	fmt.Printf("build: %d Foto, %d pagine in %s; memoria Go massima %d MiB\n",
		len(cont.foto), b.scritte, time.Since(inizio).Round(time.Millisecond), m.Sys>>20)
	if o.confronta != "" {
		fmt.Printf("build: %d file diversi da %s\n", b.diversi, o.confronta)
	}
	return nil
}

type builder struct {
	opzioniBuild
	c        *contenuti
	dir      string
	scritte  int
	diversi  int             // file scritti con -confronta
	generati map[string]bool // con -confronta: tutti i file della Gallery nuova, anche quelli uguali
	// per ogni Foto: l'elenco in cui sta (per precedente e successiva) e la sua posizione
	contesto map[string]contestoFoto
	mappe    map[string]int // map_ids → Entità che la hanno (stessaMappa)
	// etichette delle Categorie dal vocabolario (GERBILLO_VOCABULARY), per i titoli della
	// Vista per Categoria (#73); senza, il valore.
	etichette map[string]string
}

type contestoFoto struct {
	elenco []*fotoPubblicata
	i      int
	su     voce // la paginaSito dell'elenco
}

type paginaSito struct {
	Titolo, Base, Striscia, Indietro, Avanti, Sito string
	Briciole, Menu                                 []voce
	Corpo                                          any
}

type voce struct {
	URL, Testo, Mini, Sito string
	N                      int
}

type miniatura struct{ URL, Mini, Titolo string }

type corpoGriglia struct {
	Sottotitolo      string
	Link             []voce
	Foto             []miniatura
	Pagina, Pagine   int
	Indietro, Avanti string
	Esplora          []gruppoEsplora // solo nella prima pagina di una diga
	Mappa            *mappaDiga      // idem (#27)
}

type mappaDiga struct {
	Centro, GeoJSON string
	Zoom            int
}

type corpoRimando struct {
	Refresh    template.HTMLAttr
	URL, Testo string
}

type corpoElenco struct {
	Sottotitolo string
	Gruppi      []gruppo
}

type gruppo struct {
	Nome        string
	Sottogruppi []sottogruppo
}

type sottogruppo struct {
	Nome string
	Voci []voce
}

type corpoFoto struct {
	Formato                                       formato
	Schermo, Mini, Documento, Alt                 string
	Description, Authors, Fonte, Datazione, Luogo string
	Caricata                                      string
	BBCode                                        string
	Width, Height                                 int
	Dighe, SulSito                                []voce
	Licenza                                       voce
	Link, LinkBreve                               string
	Modifica                                      string // la scheda nel Backend, per i Moderatori (#58)
	Correzione                                    string // «Segnala una correzione» nel Backend (#45)
	Contributore                                  *voce
	Tags                                          []string
	Categorie                                     []voce // le pagine della Vista per Categoria (#73)
}

// vociMenu è il menù del Sito principale, uguale nella Gallery e nel Backend (#178): sito è
// l'URL del Sito, gallery l'indirizzo della Gallery, che è la voce in evidenza.
func vociMenu(sito, gallery string) []voce {
	var vv []voce
	for _, m := range menu {
		v := voce{URL: sito + m.percorso, Testo: m.testo}
		if m.percorso == "" {
			v.URL, v.N = gallery, 1
		}
		vv = append(vv, v)
	}
	return vv
}

func (b *builder) url(parti ...string) string {
	if len(parti) == 0 {
		return b.base
	}
	return b.base + path.Join(parti...) + "/"
}

func (b *builder) scrivi(modello string, p paginaSito, parti ...string) error {
	p.Base, p.Striscia, p.Sito = b.base, b.striscia, b.sito
	p.Menu = vociMenu(b.sito, b.base)
	var out bytes.Buffer
	if err := pagine.ExecuteTemplate(&out, modello, p); err != nil {
		return err
	}
	b.scritte++
	return b.scriviFile(filepath.Join(append(parti, "index.html")...), out.Bytes())
}

// scriviFile scrive rel nella Gallery nuova; con -confronta solo se è diverso.
func (b *builder) scriviFile(rel string, d []byte) error {
	if b.confronta != "" {
		if b.generati == nil {
			b.generati = map[string]bool{}
		}
		b.generati[filepath.ToSlash(rel)] = true
		if v, err := os.ReadFile(filepath.Join(b.confronta, rel)); err == nil && bytes.Equal(v, d) {
			return nil
		}
		b.diversi++
	}
	p := filepath.Join(b.dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, d, 0o644)
}

func (b *builder) statico(nome string) string {
	return b.base + "statico/" + nome
}

func (b *builder) mini(f *fotoPubblicata) string {
	switch {
	case f.Formato != formatoImmagine:
		return b.statico("documento.svg")
	case b.media != "":
		return b.media + miniaturaCoppermine(percorsoCoppermine(f.Original))
	}
	return b.base + "f/" + f.Pid + "/mini.webp"
}

func (b *builder) schermo(f *fotoPubblicata) string {
	switch {
	case f.Formato != formatoImmagine:
		return ""
	case b.media != "":
		return b.media + percorsoCoppermine(f.Original)
	}
	return b.base + "f/" + f.Pid + "/schermo.webp"
}

// originale è l'URL dell'Originale: con GERBILLO_ALBUMS_URL il file di Coppermine, dalla voce
// coppermine di original. Dopo lo Switch l'Originale non è pubblico (ADR 0015, 0021): vuoto.
func (b *builder) originale(f *fotoPubblicata) string {
	if p := percorsoCoppermine(f.Original); b.media != "" && p != "" {
		return b.media + p
	}
	return ""
}

// documento è l'URL di una Foto in PDF: con GERBILLO_ALBUMS_URL il file di Coppermine, altrimenti la
// Variante documento, pubblica (#90).
func (b *builder) documento(f *fotoPubblicata) string {
	switch {
	case f.Formato != formatoPDF:
		return "" // altro non si pubblica, e un'immagine non è un documento
	case b.media != "":
		return b.originale(f)
	}
	return b.base + "f/" + f.Pid + "/" + nomeDocumento(f.Formato)
}

// nomeDocumento è il nome della Variante documento: una copia dell'Originale, che per un PDF è il contenuto.
func nomeDocumento(f formato) string { return "documento." + string(f) }

// titolo ripiega sul nome della prima Entità: un terzo delle Foto non ha titolo.
func (b *builder) titolo(f *fotoPubblicata) string {
	switch {
	case f.Title != "":
		return f.Title
	case len(f.Slug) > 0:
		return b.c.entita[f.Slug[0]].Title + " · foto " + f.Pid
	}
	return "Foto " + f.Pid
}

func (b *builder) miniature(fs []*fotoPubblicata) []miniatura {
	m := make([]miniatura, len(fs))
	for i, f := range fs {
		m[i] = miniatura{b.url("f", f.Pid), b.mini(f), f.Title}
	}
	return m
}

func (b *builder) tutto() error {
	perEntita := map[string][]*fotoPubblicata{}
	perContributore := map[string][]*fotoPubblicata{}
	nomi := map[string]string{}
	altre := map[int][]*fotoPubblicata{} // Categoria Coppermine radice → Foto senza slug
	for _, f := range b.c.foto {
		for _, s := range f.Slug {
			perEntita[s] = append(perEntita[s], f)
		}
		if f.Contributore != nil {
			perContributore[f.Contributore.ID] = append(perContributore[f.Contributore.ID], f)
			nomi[f.Contributore.ID] = f.Contributore.Nome
		}
		// Da classificare: senza Entità e senza Categoria (ADR 0019).
		if len(f.Slug) == 0 && len(f.Categories) == 0 {
			r := b.radice(f.Coppermine.Aid)
			altre[r] = append(altre[r], f)
		}
	}
	b.contesto = map[string]contestoFoto{}
	casa := voce{URL: b.url(), Testo: "Gallery"}

	// Entità: una griglia per pagina del sito, che è anche il contesto delle sue Foto.
	slugs := chiaviOrdinate(perEntita)
	for _, s := range slugs {
		e, fs := b.c.entita[s], perEntita[s]
		su := voce{URL: b.url(s), Testo: e.Title}
		b.registraContesto(fs, su)
		var link []voce
		if !e.Draft {
			link = append(link, voce{URL: b.sito + s + "/", Testo: "Pagina di " + e.Title + " sul sito"})
		}
		sotto := luogoEntita(e)
		if err := b.griglie(fs, e.Title, sotto, link, []voce{casa}, b.intorno(s, perEntita, slugs), b.mappaDiga(s, perEntita, slugs), s); err != nil {
			return err
		}
	}
	// Alias: una pagina di rimando per ogni Slug vecchio di un'Entità con Foto (ADR 0018).
	for _, a := range chiaviOrdinate(b.c.rimandi) {
		s := b.c.rimandi[a]
		if len(perEntita[s]) == 0 {
			continue
		}
		u := b.url(s)
		corpo := corpoRimando{URL: u, Testo: b.c.entita[s].Title,
			Refresh: template.HTMLAttr(`content="0; url=` + template.HTMLEscapeString(u) + `"`)}
		if err := b.scrivi("rimando", paginaSito{Titolo: b.c.entita[s].Title, Corpo: corpo}, strings.Split(a, "/")...); err != nil {
			return err
		}
	}
	// Altre foto: per Categoria Coppermine, fino allo Switch (ADR 0019, #40).
	gruppiAltre := chiaviOrdinate(altre)
	altreFoto := voce{URL: b.url("altre"), Testo: "Altre foto"}
	for _, cid := range gruppiAltre {
		nome := b.c.album.Categorie[cid].Nome
		su := voce{URL: b.url("altre", strconv.Itoa(cid)), Testo: "Altre foto: " + nome}
		b.registraContesto(altre[cid], su)
		if err := b.griglie(altre[cid], nome, "", nil, []voce{casa, altreFoto}, nil, nil, "altre", strconv.Itoa(cid)); err != nil {
			return err
		}
	}
	// Contributori: la Vista per Contributore (#2). Non è il contesto delle Foto.
	contributori := voce{URL: b.url("contributori"), Testo: "Contributori"}
	ids := chiaviOrdinate(perContributore)
	for _, id := range ids {
		if err := b.griglie(perContributore[id], "Foto di "+nomi[id], "", nil, []voce{casa, contributori}, nil, nil, "contributori", percorsoContributore(id)); err != nil {
			return err
		}
	}
	if err := b.vistaCategorie(casa); err != nil {
		return err
	}
	for _, f := range b.c.foto {
		if err := b.paginaFoto(f, casa); err != nil {
			return err
		}
	}
	if err := b.home(perEntita, slugs); err != nil {
		return err
	}
	if err := b.cerca(perEntita, slugs, perContributore, ids, nomi); err != nil {
		return err
	}
	if err := b.bussola(perEntita, slugs, len(ids), altre); err != nil {
		return err
	}
	if err := b.elencoContributori(ids, nomi, perContributore, casa); err != nil {
		return err
	}
	if err := b.elencoAltre(gruppiAltre, altre, casa); err != nil {
		return err
	}
	return b.statici(perEntita)
}

// registraContesto assegna a ogni Foto l'elenco in cui navigare con le frecce.
// Vale il primo elenco che la contiene: la prima Entità, altrimenti la sua categoria.
func (b *builder) registraContesto(fs []*fotoPubblicata, su voce) {
	for i, f := range fs {
		if _, ok := b.contesto[f.Pid]; !ok {
			b.contesto[f.Pid] = contestoFoto{fs, i, su}
		}
	}
}

func (b *builder) radice(aid int) int {
	cid := b.c.album.Album[aid].Categoria
	if cid >= cidPersonali {
		return 1 // User galleries
	}
	for i := 0; i < 10; i++ {
		c, ok := b.c.album.Categorie[cid]
		if !ok || c.Parent == 0 {
			return cid
		}
		cid = c.Parent
	}
	return cid
}

// griglie scrive un elenco di Foto in pagine da perPagina: la prima in parti/, le altre in parti/<n>/.
func (b *builder) mappaDiga(s string, per map[string][]*fotoPubblicata, slugs []string) *mappaDiga {
	if c, g, z := b.geojsonDiga(s, per, slugs); g != "" {
		return &mappaDiga{c, g, z}
	}
	return nil
}

func (b *builder) griglie(fs []*fotoPubblicata, tit, sotto string, link, briciole []voce, esplora []gruppoEsplora, mappa *mappaDiga, parti ...string) error {
	n := (len(fs) + perPagina - 1) / perPagina
	pag := func(k int) string {
		if k == 1 {
			return b.url(parti...)
		}
		return b.url(append(parti, strconv.Itoa(k))...)
	}
	for k := 1; k <= n; k++ {
		fine := min(k*perPagina, len(fs))
		corpo := corpoGriglia{Foto: b.miniature(fs[(k-1)*perPagina : fine]), Pagina: k, Pagine: n}
		if k == 1 {
			corpo.Sottotitolo, corpo.Link, corpo.Esplora, corpo.Mappa = conteggio(len(fs), sotto), link, esplora, mappa
		}
		if k > 1 {
			corpo.Indietro = pag(k - 1)
		}
		if k < n {
			corpo.Avanti = pag(k + 1)
		}
		dove := parti
		if k > 1 {
			dove = append(slices.Clone(parti), strconv.Itoa(k))
		}
		p := paginaSito{Titolo: tit, Briciole: briciole, Corpo: corpo, Indietro: corpo.Indietro, Avanti: corpo.Avanti}
		if err := b.scrivi("griglia", p, dove...); err != nil {
			return err
		}
	}
	return nil
}

func conteggio(n int, dopo string) string {
	s := strconv.Itoa(n) + " foto"
	if n == 1 {
		s = "1 foto"
	}
	if dopo != "" {
		s += " · " + dopo
	}
	return s
}

func luogoEntita(e *entita) string {
	var p []string
	for _, s := range []string{e.Geolocation.Provincia, e.Geolocation.Regione, e.Geolocation.Stato} {
		if s != "" {
			p = append(p, s)
		}
	}
	return strings.Join(p, ", ")
}

func (b *builder) paginaFoto(f *fotoPubblicata, casa voce) error {
	pid := f.Pid
	c := corpoFoto{
		Schermo: b.schermo(f), Mini: b.mini(f), Formato: f.Formato,
		Alt: f.Alt, Description: f.Description, Authors: strings.Join(f.Authors, ", "), Fonte: f.Fonte,
		Datazione: f.datazioneTesto(), Luogo: f.Coppermine.Luogo, Tags: f.tagPubblici(),
		BBCode: fmt.Sprintf("[url=%sf/%s/][img]%s[/img][/url]", b.pubblico, pid, b.assoluto(b.mini(f))),
	}
	c.Licenza = voce{Testo: f.Licenza}
	if l, ok := licenze[f.Licenza]; ok {
		c.Licenza = voce{URL: l.url, Testo: l.nome}
	}
	c.Link = b.pubblico + "f/" + pid + "/"
	c.LinkBreve = strings.TrimPrefix(c.Link, "https://")
	if c.Alt == "" {
		c.Alt = f.Title
	}
	c.Documento = b.documento(f)
	c.Modifica = b.base + "admin/foto/" + pid
	c.Correzione = b.base + "admin/correzioni/nuova?pid=" + pid
	if t, err := time.Parse(time.RFC3339, f.Date); err == nil {
		c.Caricata = t.Format("02/01/2006")
	}
	// Dimensioni della Variante schermo, per riservare lo spazio prima del caricamento.
	c.Width, c.Height = f.Width, f.Height
	if l := max(f.Width, f.Height); b.media == "" && l > 1600 {
		c.Width, c.Height = f.Width*1600/l, f.Height*1600/l
	}
	for _, s := range f.Slug {
		e := b.c.entita[s]
		c.Dighe = append(c.Dighe, voce{URL: b.url(s), Testo: e.Title})
		if !e.Draft {
			c.SulSito = append(c.SulSito, voce{URL: b.sito + s + "/", Testo: e.Title})
		}
	}
	if len(c.Dighe) < 2 {
		c.Dighe = nil // una sola diga è già nelle briciole
	}
	if f.Contributore != nil {
		c.Contributore = &voce{URL: b.url("contributori", percorsoContributore(f.Contributore.ID)), Testo: f.Contributore.Nome}
	}
	for _, k := range f.Categories {
		c.Categorie = append(c.Categorie, voce{URL: b.url(append([]string{"categorie"}, strings.Split(k, "/")...)...), Testo: b.etichettaCategoria(k)})
	}
	p := paginaSito{Titolo: b.titolo(f), Corpo: c, Briciole: []voce{casa}}
	if ctx, ok := b.contesto[f.Pid]; ok {
		p.Briciole = append(p.Briciole, ctx.su)
		if ctx.i > 0 {
			p.Indietro = b.url("f", ctx.elenco[ctx.i-1].Pid)
		}
		if ctx.i+1 < len(ctx.elenco) {
			p.Avanti = b.url("f", ctx.elenco[ctx.i+1].Pid)
		}
	}
	return b.scrivi("foto", p, "f", pid)
}

// home è la Vista ad albero: stato → regione → Entità.
func (b *builder) home(perEntita map[string][]*fotoPubblicata, slugs []string) error {
	albero := map[string]map[string][]voce{}
	for _, s := range slugs {
		e, fs := b.c.entita[s], perEntita[s]
		st, reg := e.Geolocation.Stato, e.Geolocation.Regione
		if st == "" {
			st = "Senza stato"
		}
		if albero[st] == nil {
			albero[st] = map[string][]voce{}
		}
		albero[st][reg] = append(albero[st][reg], voce{URL: b.url(s), Testo: e.Title, Mini: b.mini(fs[0]), N: len(fs)})
	}
	stati := chiaviOrdinate(albero)
	if i := slices.Index(stati, "Italia"); i > 0 {
		stati = append([]string{"Italia"}, slices.Delete(stati, i, i+1)...)
	}
	var corpo corpoElenco
	collegate := 0
	for _, f := range b.c.foto {
		if len(f.Slug) > 0 {
			collegate++
		}
	}
	corpo.Sottotitolo = fmt.Sprintf("%d foto, di cui %d collegate a %d soggetti.", len(b.c.foto), collegate, len(slugs))
	for _, st := range stati {
		g := gruppo{Nome: st}
		for _, reg := range chiaviOrdinate(albero[st]) {
			v := albero[st][reg]
			slices.SortFunc(v, func(a, b voce) int { return strings.Compare(strings.ToLower(a.Testo), strings.ToLower(b.Testo)) })
			g.Sottogruppi = append(g.Sottogruppi, sottogruppo{reg, v})
		}
		corpo.Gruppi = append(corpo.Gruppi, g)
	}
	return b.scrivi("elenco", paginaSito{Titolo: "Tutti i soggetti", Corpo: corpo, Briciole: []voce{{URL: b.url(), Testo: "Gallery"}}}, "dighe")
}

type corpoBussola struct {
	Sottotitolo string
	Dati        template.JS // le Entità con foto e le Altre foto, in JSON, lette dallo script della pagina
	Porte       []voce
	Cerca       string // la pagina /cerca/, a cui porta il campo sopra la Bussola (#26)
}

// bussola è la home: si restringono le Entità per Dove, Quando, Come e Per cosa (esplora.go).
func (b *builder) bussola(perEntita map[string][]*fotoPubblicata, slugs []string, contributori int, altre map[int][]*fotoPubblicata) error {
	d, err := json.Marshal(append(b.vociBussola(perEntita, slugs), b.vociGruppi(altre)...))
	if err != nil {
		return err
	}
	senza := 0
	for _, fs := range altre {
		senza += len(fs)
	}
	corpo := corpoBussola{
		Sottotitolo: "Scegli da dove partire: ogni scelta restringe le altre.",
		Dati:        template.JS(d),
		Cerca:       b.url("cerca"),
		Porte: []voce{
			{URL: b.url("dighe"), Testo: "Tutti i soggetti", N: len(slugs), Sito: "soggetti"},
			{URL: b.url("contributori"), Testo: "Contributori", N: contributori, Sito: "contributori"},
			{URL: b.url("categorie"), Testo: "Per categoria", N: len(b.perCategoria()), Sito: "foto"},
			{URL: b.url("altre"), Testo: "Altre foto", N: senza, Sito: "foto"},
		},
	}
	return b.scrivi("bussola", paginaSito{Titolo: "Gallery", Corpo: corpo})
}

// percorsoContributore è la cartella della Vista per Contributore: l'id così com'è,
// contributori/forum:25/ e contributori/mail:<ULID>/ (deciso il 28/11/2026). I link sono
// percorsi assoluti, così «forum:» non si legge come uno schema di URL.
func percorsoContributore(id string) string { return id }

func (b *builder) elencoContributori(ids []string, nomi map[string]string, per map[string][]*fotoPubblicata, casa voce) error {
	var v []voce
	for _, id := range ids {
		v = append(v, voce{URL: b.url("contributori", percorsoContributore(id)), Testo: nomi[id], Mini: b.mini(per[id][0]), N: len(per[id])})
	}
	slices.SortFunc(v, func(a, b voce) int { return strings.Compare(strings.ToLower(a.Testo), strings.ToLower(b.Testo)) })
	corpo := corpoElenco{Sottotitolo: fmt.Sprintf("%d contributori.", len(v)), Gruppi: []gruppo{{Sottogruppi: []sottogruppo{{Voci: v}}}}}
	return b.scrivi("elenco", paginaSito{Titolo: "Contributori", Corpo: corpo, Briciole: []voce{casa}}, "contributori")
}

// perCategoria sono le Foto di ogni livello di Categoria (#73): tecnica raccoglie anche
// tecnica/turbine e tecnica/turbine/pelton. Solo i livelli con almeno una Foto.
func (b *builder) perCategoria() map[string][]*fotoPubblicata {
	out := map[string][]*fotoPubblicata{}
	for _, f := range b.c.foto {
		visti := map[string]bool{}
		for _, k := range f.Categories {
			parti := strings.Split(k, "/")
			for i := range parti {
				if p := strings.Join(parti[:i+1], "/"); !visti[p] {
					visti[p] = true
					out[p] = append(out[p], f)
				}
			}
		}
	}
	return out
}

// etichettaCategoria è il titolo di un livello: l'etichetta del vocabolario, altrimenti
// l'ultimo pezzo del valore.
func (b *builder) etichettaCategoria(k string) string {
	if e := b.etichette[k]; e != "" {
		return e
	}
	return k[strings.LastIndex(k, "/")+1:]
}

// vistaCategorie scrive /categorie/ e una griglia per livello. Non è il contesto delle Foto.
func (b *builder) vistaCategorie(casa voce) error {
	per := b.perCategoria()
	categorie := voce{URL: b.url("categorie"), Testo: "Per categoria"}
	var radici []voce
	for _, k := range chiaviOrdinate(per) {
		parti := strings.Split(k, "/")
		briciole := []voce{casa, categorie}
		for i := 1; i < len(parti); i++ {
			sopra := strings.Join(parti[:i], "/")
			briciole = append(briciole, voce{URL: b.url(append([]string{"categorie"}, parti[:i]...)...), Testo: b.etichettaCategoria(sopra)})
		}
		if err := b.griglie(per[k], b.etichettaCategoria(k), "", nil, briciole, nil, nil, append([]string{"categorie"}, parti...)...); err != nil {
			return err
		}
		if len(parti) == 1 {
			radici = append(radici, voce{URL: b.url("categorie", k), Testo: b.etichettaCategoria(k), Mini: b.mini(per[k][0]), N: len(per[k])})
		}
	}
	corpo := corpoElenco{Sottotitolo: "Le foto per tipo di soggetto: turbine, condotte, opere di presa…", Gruppi: []gruppo{{Sottogruppi: []sottogruppo{{Voci: radici}}}}}
	return b.scrivi("elenco", paginaSito{Titolo: "Per categoria", Corpo: corpo, Briciole: []voce{casa}}, "categorie")
}

func (b *builder) elencoAltre(cids []int, altre map[int][]*fotoPubblicata, casa voce) error {
	var v []voce
	n := 0
	for _, cid := range cids {
		v = append(v, voce{URL: b.url("altre", strconv.Itoa(cid)), Testo: b.c.album.Categorie[cid].Nome, Mini: b.mini(altre[cid][0]), N: len(altre[cid])})
		n += len(altre[cid])
	}
	corpo := corpoElenco{
		Sottotitolo: fmt.Sprintf("%d foto, divise per categoria.", n),
		Gruppi:      []gruppo{{Sottogruppi: []sottogruppo{{Voci: v}}}},
	}
	return b.scrivi("elenco", paginaSito{Titolo: "Altre foto", Corpo: corpo, Briciole: []voce{casa}}, "altre")
}

// statici scrive CSS, JavaScript e icone del sito e l'Indice delle Foto per il Sito principale (ADR 0002).
func (b *builder) statici(perEntita map[string][]*fotoPubblicata) error {
	var css []byte
	for _, n := range fileSito {
		d, err := modelli.ReadFile("modelli/" + n)
		if err != nil {
			return err
		}
		for _, riga := range strings.SplitAfter(string(d), "\n") {
			if !strings.HasPrefix(riga, "@import") { // i file importati sono già qui
				css = append(css, riga...)
			}
		}
		css = append(css, '\n')
	}
	if err := b.scriviFile(filepath.Join("statico", "stile.css"), css); err != nil {
		return err
	}
	for orig, dest := range map[string]string{"documento.svg": "documento.svg", "sito/PDLogo.svg": "PDLogo.svg",
		"sito/mappa.js": "mappa.js", "flexsearch.js": "flexsearch.js", "sito/search-svgrepo-com.svg": "search-svgrepo-com.svg", "sito/icone/cc.svg": "cc.svg", "sito/icone/by.svg": "by.svg", "sito/icone/sa.svg": "sa.svg"} {
		d, err := modelli.ReadFile("modelli/" + orig)
		if err != nil {
			return err
		}
		if err := b.scriviFile(filepath.Join("statico", dest), d); err != nil {
			return err
		}
	}
	indice := map[string][]string{}
	for s, fs := range perEntita {
		for _, f := range fs {
			indice[s] = append(indice[s], f.Pid)
		}
	}
	d, err := json.Marshal(indice) // le chiavi delle mappe escono ordinate
	if err != nil {
		return err
	}
	return b.scriviFile("indice-foto.json", d)
}

func chiaviOrdinate[K int | string, V any](m map[K]V) []K {
	k := make([]K, 0, len(m))
	for x := range m {
		k = append(k, x)
	}
	slices.Sort(k)
	return k
}

// fileRimosse elenca, con -confronta, i file della Gallery confrontata che il build non ha più
// generato: l'anteprima li sovrappone e non li serve più (#93).
const fileRimosse = ".rimosse"

func (b *builder) scriviRimosse() error {
	if b.confronta == "" {
		return nil
	}
	var rimosse []string
	err := filepath.WalkDir(b.confronta, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(b.confronta, p)
		if rel = filepath.ToSlash(rel); err == nil && !b.generati[rel] {
			rimosse = append(rimosse, rel)
		}
		return err
	})
	if err != nil || len(rimosse) == 0 {
		return err
	}
	return os.WriteFile(filepath.Join(b.dir, fileRimosse), []byte(strings.Join(rimosse, "\n")+"\n"), 0o644)
}
