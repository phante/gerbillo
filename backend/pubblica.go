package main

// Foto pubblicata (ADR 0009, 0013): l'Importazione con gli alias degli Autori, poi la
// Mappatura dell'album (abbina.go), poi arricchimento/foto/<pid>.yaml.
// Per ogni campo vince il livello più specifico.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

type fotoPubblicata struct {
	Pid          string
	Title        string
	Description  string
	Alt          string
	Date         string
	Authors      []string
	Datazione    string
	Fonte        string // da dove proviene la Foto, se non è opera di chi la carica
	Licenza      string // identificativo SPDX; vuota = quella del sito (ADR 0010)
	Riservata    bool   // album non pubblico di Coppermine (#9): fuori dalla Gallery pubblica
	Slug         []string
	Tags         []string
	Categories   []string
	Geolocation  geolocFoto
	Contributore *struct {
		ID   string // <fornitore>:<id>, come forum:25 (ADR 0022)
		Nome string
	}
	Formato formato
	Width   int
	Height  int
	// Original: una voce per ogni copia dell'Originale, da leggere dall'alto (ADR 0021). Non si
	// pubblica: la Gallery ne ricava solo i link ad albums/ fino allo Switch.
	Original   []voceOriginale
	Coppermine struct {
		Aid      int
		Keywords string
		Luogo    string
		Data     string
		DataExif string `yaml:"data_exif"`
	}
}

type geolocFoto struct {
	Stato     string
	Regione   string
	Provincia string
	Coords    *struct{ Latitudine, Longitudine float64 }
}

// tagInterni sono promemoria di lavoro, mai mostrati nella Gallery pubblica.
// Gli stessi di tags_interni in dati/vocabolario.yaml (TestVocabolarioDelRepo).
var tagInterni = map[string]bool{daClassificare: true, "da-collegare": true, "da-separare": true,
	tagFileCambiato: true, tagToltaDaCoppermine: true}

type contenuti struct {
	foto   []*fotoPubblicata
	album  albumCoppermine
	entita map[string]*entita
	ignoti []string // "pid: slug" non presenti fra le Entità
	// rimandi: Alias → Slug attuale; avvisi: cose da sistemare, segnalate dal build (entita.go)
	rimandi map[string]string
	avvisi  []string
}

// livelloArricchimento sono le cartelle del Livello di arricchimento, dalla più specifica:
// prima quella di -arricchimento (nell'anteprima testdata/arricchimento/, #38, #39), poi
// arricchimento/ del Repository dei contenuti. Si sovrappongono file per file.
type livelloArricchimento []string

func nuovoLivello(contenuti, sopra string) livelloArricchimento {
	l := livelloArricchimento{filepath.Join(contenuti, "arricchimento")}
	if sopra != "" {
		l = append(livelloArricchimento{sopra}, l...)
	}
	return l
}

// leggi decodifica in v il file rel della cartella più specifica che lo ha.
// Se nessuna lo ha, v resta com'è.
func (l livelloArricchimento) leggi(rel string, v any) error {
	for _, d := range l {
		p := filepath.Join(d, rel)
		b, err := os.ReadFile(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return err
		}
		if err := yaml.Unmarshal(b, v); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		return nil
	}
	return nil
}

func leggiContenuti(dir, indice string, l livelloArricchimento) (*contenuti, error) {
	c := &contenuti{entita: map[string]*entita{}}
	st, idx, err := leggiStrati(dir, indice, l, &c.album)
	if err != nil {
		return nil, err
	}
	for i := range idx {
		c.entita[idx[i].Slug] = &idx[i]
	}
	c.rimandi, c.avvisi = st.rimandi, st.avvisi
	file, err := filepath.Glob(filepath.Join(dir, "importazione", "foto", "*.yaml"))
	if err != nil {
		return nil, err
	}
	for _, p := range file {
		f, pubblica, err := st.foto(p)
		if err != nil {
			return nil, err
		}
		if !pubblica {
			continue
		}
		c.completa(f)
		c.foto = append(c.foto, f)
	}
	slices.SortFunc(c.foto, ordineCaricamento)
	return c, nil
}

// strati sono i livelli che compongono la Foto pubblicata sopra l'Importazione.
type strati struct {
	l         livelloArricchimento
	mappe     map[int]*mappatura // aid → Mappatura
	decisioni map[int]string     // riservati.yaml
	alias     aliasAutori
	rimandi   map[string]string
	avvisi    []string
}

func leggiStrati(dir, indice string, l livelloArricchimento, album *albumCoppermine) (*strati, []entita, error) {
	unite, err := leggiEntita(dir, indice, l)
	if err != nil {
		return nil, nil, err
	}
	idx := unite.idx
	b, err := os.ReadFile(filepath.Join(dir, "importazione", "album.yaml"))
	if err != nil {
		return nil, nil, err
	}
	if err := yaml.Unmarshal(b, album); err != nil {
		return nil, nil, err
	}
	st := &strati{l: l, rimandi: unite.rimandi, avvisi: unite.avvisi}
	var manuali fileMappature
	if err := l.leggi("mappature.yaml", &manuali); err != nil {
		return nil, nil, err
	}
	st.mappe, _ = mappature(*album, idx, manuali)
	if st.decisioni, err = leggiRiservati(l, *album); err != nil {
		return nil, nil, err
	}
	if st.alias, err = leggiAlias(l); err != nil {
		return nil, nil, err
	}
	return st, idx, nil
}

// foto è la Foto pubblicata dal YAML p, e se va nella Gallery pubblica. È la sola regola che
// decide cosa è pubblico (#119): la usano il build, varianti e la rigenerazione (#138).
func (st *strati) foto(p string) (f *fotoPubblicata, pubblica bool, err error) {
	if f, err = st.importata(p); err != nil {
		return nil, false, err
	}
	switch st.decisioni[f.Coppermine.Aid] {
	case cancellaAlbum:
		return f, false, nil
	case pubblicaAlbum:
		f.Riservata = false
	}
	if err := st.arricchisci(f); err != nil {
		return nil, false, err
	}
	// Il Formato altro (zip, xls) resta fuori finché non si decide file per file (#21).
	return f, !f.Riservata && f.Formato != formatoAltro, nil
}

// importata è la Foto dell'Importazione con gli alias degli Autori e la Mappatura dell'album:
// tutto tranne arricchimento/foto/<pid>.yaml. Il Backend confronta con questa (#43).
func (st *strati) importata(p string) (*fotoPubblicata, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	f := &fotoPubblicata{}
	if err := yaml.Unmarshal(b, f); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	f.Authors = st.alias.applica(f.Authors)
	if mp := st.mappe[f.Coppermine.Aid]; mp != nil {
		f.Slug, f.Tags, f.Categories = slices.Clone(mp.Slug), slices.Clone(mp.Tags), slices.Clone(mp.Categories)
	}
	return f, nil
}

// arricchisci applica arricchimento/foto/<pid>.yaml, che sovrascrive solo i campi presenti.
func (st *strati) arricchisci(f *fotoPubblicata) error {
	return st.l.leggi(fileFoto(f.Pid), f)
}

func fileFoto(pid string) string { return filepath.Join("foto", nomeFoto(pid)) }

// nomeFoto è il nome del YAML di una Foto, in importazione/foto/ e in arricchimento/foto/.
func nomeFoto(pid string) string { return pid + ".yaml" }

// formato è il Formato di una Foto (CONTEXT): dice quali Varianti si possono generare.
type formato string

const (
	formatoImmagine formato = "immagine"
	formatoPDF      formato = "pdf"
	formatoAltro    formato = "altro" // non si pubblica
)

// Tag interni con un significato nel codice.
const daClassificare = "da-classificare" // né Entità né Categoria (CONTEXT)

// Decisioni su un album non pubblico di Coppermine, in arricchimento/riservati.yaml (#35).
// Un album senza riga resta riservato: la protezione di #9 regge anche senza arricchimento.
// Le eccezioni sulla singola Foto vanno in foto/<pid>.yaml con riservata: false.
const (
	pubblicaAlbum = "pubblica" // toglie riservata alle Foto dell'album
	cancellaAlbum = "cancella" // le Foto restano fuori dal build; Coppermine non si tocca
)

func leggiRiservati(l livelloArricchimento, album albumCoppermine) (map[int]string, error) {
	var r struct {
		Album map[int]string `yaml:"album"`
	}
	if err := l.leggi("riservati.yaml", &r); err != nil {
		return nil, err
	}
	var errori []string
	for _, aid := range chiaviOrdinate(r.Album) {
		v := r.Album[aid]
		if _, ok := album.Album[aid]; !ok {
			errori = append(errori, fmt.Sprintf("album %d inesistente", aid))
		} else if v != pubblicaAlbum && v != cancellaAlbum {
			errori = append(errori, fmt.Sprintf("album %d: %q, ammessi %s o %s", aid, v, pubblicaAlbum, cancellaAlbum))
		}
	}
	if len(errori) > 0 {
		return nil, fmt.Errorf("riservati.yaml:\n%s", strings.Join(errori, "\n"))
	}
	return r.Album, nil
}

// aliasAutori viene da arricchimento/autori.yaml, scritto solo a mano (#19): valore grezzo
// di Coppermine → Autori. Più Autori per i composti, nessuno per scartare il valore.
type aliasAutori map[string][]string

func leggiAlias(l livelloArricchimento) (aliasAutori, error) {
	a := aliasAutori{}
	return a, l.leggi("autori.yaml", &a)
}

// applica sostituisce i valori che hanno un alias; gli altri passano grezzi.
func (a aliasAutori) applica(grezzi []string) []string {
	var out []string
	for _, g := range grezzi {
		if v, ok := a[g]; ok {
			out = append(out, v...)
		} else {
			out = append(out, g)
		}
	}
	return out
}

// licenzaSito è la Licenza predefinita delle Foto, la stessa del Sito principale.
const licenzaSito = "CC-BY-SA-4.0"

// licenze sono quelle che chi carica potrà scegliere (ADR 0010 rivisto): nome e testo.
var licenze = map[string]struct{ nome, url string }{
	"CC-BY-SA-4.0":    {"CC BY-SA 4.0", "https://creativecommons.org/licenses/by-sa/4.0/"},
	"CC-BY-4.0":       {"CC BY 4.0", "https://creativecommons.org/licenses/by/4.0/"},
	"CC-BY-NC-SA-4.0": {"CC BY-NC-SA 4.0", "https://creativecommons.org/licenses/by-nc-sa/4.0/"},
	"CC0-1.0":         {"CC0 1.0", "https://creativecommons.org/publicdomain/zero/1.0/"},
}

// completa valida gli slug ed eredita dalla prima Entità i campi geografici mancanti.
// Le coords no: se la Foto non ha un Punto geografico vale quello della prima Entità,
// calcolato quando serve e mai copiato nella Foto (ADR 0013).
func (c *contenuti) completa(f *fotoPubblicata) {
	if f.Licenza == "" {
		f.Licenza = licenzaSito
	}
	var validi []string
	for _, s := range f.Slug {
		if nuovo, ok := c.rimandi[s]; ok { // uno Slug vecchio vale come quello attuale
			s = nuovo
		}
		if c.entita[s] == nil {
			c.ignoti = append(c.ignoti, fmt.Sprintf("%s: %s", f.Pid, s))
			continue
		}
		if !slices.Contains(validi, s) {
			validi = append(validi, s)
		}
	}
	f.Slug = validi
	// Da classificare è chi non ha né Entità né Categoria (CONTEXT).
	// Il tag non si aggiunge: chi non ha né l'una né l'altra lo riceve dall'Importazione, o ha da-collegare.
	if len(f.Slug) > 0 || len(f.Categories) > 0 {
		f.Tags = slices.DeleteFunc(f.Tags, func(t string) bool { return t == daClassificare })
	}
	if len(f.Slug) == 0 {
		return
	}
	// Si sa cosa ritrae.
	f.Tags = slices.DeleteFunc(f.Tags, func(t string) bool { return t == daCollegare })
	g := c.entita[f.Slug[0]].Geolocation
	if f.Geolocation.Stato == "" {
		f.Geolocation.Stato, f.Geolocation.Regione, f.Geolocation.Provincia = g.Stato, g.Regione, g.Provincia
	}
}

// tagPubblici sono i tag senza i promemoria interni.
func (f *fotoPubblicata) tagPubblici() []string {
	var t []string
	for _, s := range f.Tags {
		if !tagInterni[s] {
			t = append(t, s)
		}
	}
	return t
}
