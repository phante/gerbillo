package main

// Modifica diretta di una Foto dal Backend (#43, ADR 0016): il Moderatore cambia i campi
// editoriali. Prima dello Switch si scrive in arricchimento/foto/<pid>.yaml solo ciò che
// differisce dall'Importazione, con un commit per salvataggio; dopo il congelamento (#40)
// la stessa funzione scriverà nel YAML della Foto, e il modulo non cambia. Dopo il commit
// parte un build completo in background; i salvataggi che arrivano mentre gira ne
// producono uno solo alla fine. La rigenerazione parziale è #15.

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gopkg.in/yaml.v3"
)

// campoEditoriale è un campo del modulo. I valori si confrontano come testo: le liste
// hanno una voce per riga, il Punto geografico è "latitudine, longitudine".
type campoEditoriale struct {
	chiave    string // percorso nel YAML della Foto, con i punti
	etichetta string
	lista     bool
	righe     int // textarea; 0 = una riga sola
	valore    func(f *fotoPubblicata) string
}

var campiEditoriali = []campoEditoriale{
	{"title", "Titolo", false, 0, func(f *fotoPubblicata) string { return f.Title }},
	{"description", "Descrizione", false, 5, func(f *fotoPubblicata) string { return f.Description }},
	{"alt", "Testo alternativo", false, 2, func(f *fotoPubblicata) string { return f.Alt }},
	{"slug", "Cosa ritrae?", true, 3, func(f *fotoPubblicata) string { return strings.Join(f.Slug, "\n") }},
	{"categories", "Categorie", true, 3, func(f *fotoPubblicata) string { return strings.Join(f.Categories, "\n") }},
	{"tags", "Tag", true, 3, func(f *fotoPubblicata) string { return strings.Join(f.Tags, "\n") }},
	{"datazione", "Datazione", false, 0, func(f *fotoPubblicata) string { return f.Datazione }},
	{"authors", "Autori", true, 2, func(f *fotoPubblicata) string { return strings.Join(f.Authors, "\n") }},
	{"fonte", "Fonte", false, 0, func(f *fotoPubblicata) string { return f.Fonte }},
	{"geolocation.coords", "Punto geografico", false, 0, func(f *fotoPubblicata) string {
		if c := f.Geolocation.Coords; c != nil {
			return testoPunto(c.Latitudine, c.Longitudine)
		}
		return ""
	}},
}

// normalizza un valore del modulo: righe senza spazi ai bordi, liste senza righe vuote.
func (c campoEditoriale) normalizza(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if !c.lista {
		return s
	}
	var v []string
	for _, r := range strings.Split(s, "\n") {
		if r = strings.TrimSpace(r); r != "" {
			v = append(v, r)
		}
	}
	return strings.Join(v, "\n")
}

// yaml è il valore da scrivere nel file di arricchimento.
func (c campoEditoriale) yaml(s string) (any, error) {
	switch {
	case c.lista:
		return strings.Split(s, "\n"), nil
	case c.chiave == "geolocation.coords":
		lat, lon, err := interpretaPunto(s)
		if err != nil {
			return nil, err
		}
		return map[string]any{"latitudine": lat, "longitudine": lon}, nil
	}
	return s, nil
}

type redazione struct {
	contenuti string       // Repository dei contenuti
	indice    string       // Indice delle Entità
	build     func() error // build completo della Gallery pubblica

	salvataggio sync.Mutex // un salvataggio alla volta

	// Indice della redazione (#49): fileIndice lo riscrivono i build del Backend, semeIndice
	// è quello del seme, finché non ne finisce uno.
	fileIndice, semeIndice string
	elenco                 atomic.Pointer[indiceRedazione]

	voc   *vocabolario // nil: le Categorie non si controllano (nessun vocabolario nel seme)
	cache cacheVoci    // voci note per i chip (#53)
	opz   opzioniBuild // le opzioni del build, per le immagini nella scheda (#55)

	rigenera *rigeneratore // nil: niente «Rigenera le Varianti» (#138)
	copie    *copiatore    // nil senza GERBILLO_STORE_GERBILLO: niente copie remote né pagina degli Originali (#186)

	nominatim *nominatim // nil: le aree delle Entità non si propongono (#62)

	correzioni *archivioCorrezioni // nil senza GERBILLO_STATE: niente Correzioni (#45)
	codaLunga  atomic.Bool         // già avvisato che la coda supera sogliaCoda (ADR 0023)

	mu              sync.Mutex
	inCorso, ancora bool
	ultimo          *esitoBuild // nil finché non finisce il primo build
	dopoBuild       func()      // a fine build riuscito, per esempio per ricaricare l'indice
}

type esitoBuild struct {
	Riuscito bool
	Fine     time.Time
	Durata   time.Duration
	Errore   string
}

func (r *redazione) usaVocabolario(voc vocabolario) {
	r.voc = &voc
	for _, t := range voc.TagsInterni {
		vociTagInterni[t.Nome] = t
	}
}

// richiediBuild lancia un build in background. Se ne gira già uno, ne segna un altro da
// fare alla fine: più richieste durante un build producono un solo build in più.
// ferma aspetta il salvataggio e il build in corso, entro ctx, e poi tiene r.salvataggio: dopo,
// non parte più nessun salvataggio (#152).
func (r *redazione) ferma(ctx context.Context) {
	preso := make(chan struct{})
	go func() { r.salvataggio.Lock(); close(preso) }()
	select {
	case <-preso:
	case <-ctx.Done():
		log.Print("arresto: salvataggio ancora in corso")
		return
	}
	for {
		r.mu.Lock()
		inCorso := r.inCorso
		r.mu.Unlock()
		if !inCorso {
			return
		}
		select {
		case <-ctx.Done():
			log.Print("arresto: build ancora in corso")
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (r *redazione) richiediBuild() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.inCorso {
		r.ancora = true
		return
	}
	r.inCorso = true
	go func() {
		for {
			inizio := time.Now()
			err := r.build()
			e := &esitoBuild{Riuscito: err == nil, Fine: time.Now(), Durata: time.Since(inizio).Round(time.Second)}
			if err != nil {
				e.Errore = err.Error()
				log.Printf("build: %v", err)
			} else if r.dopoBuild != nil {
				r.dopoBuild()
			}
			r.mu.Lock()
			r.ultimo = e
			if !r.ancora {
				r.inCorso = false
				r.mu.Unlock()
				return
			}
			r.ancora = false
			r.mu.Unlock()
		}
	}()
}

// statoDelBuild dice se un build gira, se ne segue un altro e com'è andato l'ultimo.
func (r *redazione) statoDelBuild() (inCorso, inCoda bool, ultimo *esitoBuild) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.inCorso, r.inCorso && r.ancora, r.ultimo
}

func (r *redazione) statoBuild() string {
	inCorso, inCoda, e := r.statoDelBuild()
	switch {
	case inCoda:
		return "in corso, poi un altro"
	case inCorso:
		return "in corso"
	case e == nil:
		return "nessuno da quando il Backend è partito"
	case !e.Riuscito:
		return "ultimo fallito: " + e.Errore
	}
	return fmt.Sprintf("ultimo riuscito alle %s, in %s", e.Fine.In(roma).Format("15:04"), e.Durata)
}

// fotoDaModificare è la Foto pubblicata e quella importata, con cui si confronta.
func (r *redazione) fotoDaModificare(pid string) (pub, imp *fotoPubblicata, idx []entita, err error) {
	st, idx, err := r.strati()
	if err != nil {
		return nil, nil, nil, err
	}
	pub, imp, err = st.fotoDaModificare(r.contenuti, pid)
	return pub, imp, idx, err
}

// strati sono i livelli sopra l'Importazione, letti una volta per salvataggio: una modifica
// in blocco (#50) li usa per tutte le sue Foto.
func (r *redazione) strati() (*strati, []entita, error) {
	var album albumCoppermine
	return leggiStrati(r.contenuti, r.indice, nuovoLivello(r.contenuti, ""), &album)
}

func (st *strati) fotoDaModificare(contenuti string, pid string) (pub, imp *fotoPubblicata, err error) {
	p := filepath.Join(contenuti, "importazione", fileFoto(pid))
	if imp, err = st.importata(p); err != nil {
		return nil, nil, err
	}
	if pub, err = st.importata(p); err != nil {
		return nil, nil, err
	}
	return pub, imp, st.arricchisci(pub)
}

// fileNuovo è il file di arricchimento di una Foto dopo una modifica, non ancora scritto.
type fileNuovo struct {
	pid            string
	rel            string // relativo al Repository dei contenuti
	vecchio, nuovo []byte // nuovo vuoto: il file si toglie
	cambiati       []string
}

func (f fileNuovo) scrivi(contenuti string) error {
	p := filepath.Join(contenuti, f.rel)
	if len(f.nuovo) == 0 {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return scriviAtomico(p, f.nuovo)
}

// scriviERegistra scrive i file e ne fa un commit solo. A un errore riporta i file com'erano
// e svuota l'indice di percorso: niente resta attivo senza commit, né finisce nel commit dopo (#87).
func (r *redazione) scriviERegistra(file []fileNuovo, percorso, msg, autore string) error {
	return r.scriviERegistraCome(file, percorso, msg, autore, "")
}

func (r *redazione) scriviERegistraCome(file []fileNuovo, percorso, msg, autore, committer string) error {
	err := func() error {
		for _, f := range file {
			if err := f.scrivi(r.contenuti); err != nil {
				return err
			}
		}
		return registraCome(r.contenuti, percorso, msg, autore, committer)
	}()
	if err == nil {
		return nil
	}
	if _, e := r.git("reset", "-q", "--", percorso); e != nil {
		log.Printf("ripristino dell'indice di %s: %v", percorso, e)
	}
	for _, f := range file {
		if e := (fileNuovo{rel: f.rel, nuovo: f.vecchio}).scrivi(r.contenuti); e != nil {
			log.Printf("ripristino di %s: %v", f.rel, e)
		}
	}
	return err
}

// impronta è lo sha256 del file di arricchimento di pid: la scheda la manda col modulo, e il
// salvataggio si rifiuta se nel frattempo il file è cambiato (#86). Vuota se il file non si legge.
func (r *redazione) impronta(pid string) string {
	b, err := os.ReadFile(filepath.Join(r.contenuti, "arricchimento", fileFoto(pid)))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "" // salva la rifiuta
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

var errFotoCambiata = errors.New("la Foto è cambiata dopo che hai aperto la scheda (un'altra modifica o un'operazione in blocco). Ricarica la pagina e rifai la modifica")

// salva scrive i valori del modulo e ne fa il commit con autore u. impronta è quella del file
// da cui è partito il modulo. Restituisce i campi cambiati rispetto alla Foto pubblicata; nessuno
// vuol dire nessun commit.
func (r *redazione) salva(pid string, impronta string, modulo map[string]string, u *utente) ([]string, error) {
	r.salvataggio.Lock()
	defer r.salvataggio.Unlock()
	if attuale := r.impronta(pid); attuale == "" || impronta != attuale {
		return nil, errFotoCambiata
	}
	st, idx, err := r.strati()
	if err != nil {
		return nil, err
	}
	f, err := r.prepara(st, idx, pid, func(map[string]string) map[string]string { return modulo })
	if err != nil || len(f.cambiati) == 0 {
		return nil, err
	}
	msg := fmt.Sprintf("foto %s: %s\n\nModifica diretta dal Backend (#43).", pid, strings.Join(f.cambiati, ", "))
	if err := r.scriviERegistra([]fileNuovo{f}, f.rel, msg, autoreCommit(u)); err != nil {
		return nil, err
	}
	return f.cambiati, nil
}

// prepara calcola il file di arricchimento di pid con i valori che modifica ricava da quelli
// pubblicati: in arricchimento/foto/<pid>.yaml va solo ciò che differisce dall'Importazione.
// Nessun campo cambiato vuol dire nessun file da scrivere.
func (r *redazione) prepara(st *strati, idx []entita, pid string, modifica func(attuali map[string]string) map[string]string) (fileNuovo, error) {
	pub, imp, err := st.fotoDaModificare(r.contenuti, pid)
	if err != nil {
		return fileNuovo{}, err
	}
	attuali := map[string]string{}
	for _, c := range campiEditoriali {
		attuali[c.chiave] = c.valore(pub)
	}
	modulo := modifica(attuali)
	rel := filepath.Join("arricchimento", fileFoto(pid))
	p := filepath.Join(r.contenuti, rel)
	vecchio, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fileNuovo{}, err
	}
	arr := map[string]any{}
	if err := yaml.Unmarshal(vecchio, &arr); err != nil {
		return fileNuovo{}, fmt.Errorf("%s: %w", rel, err)
	}
	if arr == nil {
		arr = map[string]any{}
	}
	var cambiati []string
	for _, c := range campiEditoriali {
		v := c.normalizza(modulo[c.chiave])
		if c.chiave == "datazione" {
			if v, err = normalizzaDatazione(v); err != nil {
				return fileNuovo{}, err
			}
		}
		if c.chiave == "geolocation.coords" && v != "" {
			lat, lon, err := interpretaPunto(v)
			if err != nil {
				return fileNuovo{}, err
			}
			v = testoPunto(lat, lon)
		}
		if v != c.valore(pub) {
			cambiati = append(cambiati, c.chiave)
		}
		percorso := strings.Split(c.chiave, ".")
		if v == c.valore(imp) {
			togli(arr, percorso) // il valore importato non si scrive
			continue
		}
		// Solo ciò che si aggiunge: una voce già presente e non più valida non blocca gli altri campi (#88).
		aggiunte := slices.DeleteFunc(strings.Split(v, "\n"), func(k string) bool {
			return k == "" || slices.Contains(strings.Split(attuali[c.chiave], "\n"), k)
		})
		if c.chiave == "categories" && r.voc != nil {
			for _, k := range aggiunte {
				if !slices.Contains(r.voc.Categories, k) {
					return fileNuovo{}, fmt.Errorf("Categoria %q non è nel vocabolario (dati/vocabolario.yaml)", k)
				}
			}
		}
		if c.chiave == "slug" {
			for _, s := range aggiunte {
				_, alias := st.rimandi[s] // uno Slug vecchio vale come quello attuale
				if !alias && !slices.ContainsFunc(idx, func(e entita) bool { return e.Slug == s }) {
					return fileNuovo{}, fmt.Errorf("slug %q non è fra le Entità", s)
				}
			}
		}
		// Vuoto ma diverso dall'Importazione: si scrive vuoto, per toglierlo.
		var y any = ""
		switch {
		case v == "" && c.lista:
			y = []string{}
		case v == "" && len(percorso) > 1:
			y = nil // coords: null
		case v != "":
			if y, err = c.yaml(v); err != nil {
				return fileNuovo{}, err
			}
		}
		metti(arr, percorso, y)
	}
	if len(cambiati) == 0 {
		return fileNuovo{pid: pid, rel: rel}, nil // nemmeno si riscrive il file
	}
	var nuovo []byte
	if len(arr) > 0 {
		if nuovo, err = yaml.Marshal(arr); err != nil {
			return fileNuovo{}, err
		}
	}
	if bytes.Equal(nuovo, vecchio) {
		return fileNuovo{pid: pid, rel: rel}, nil
	}
	return fileNuovo{pid: pid, rel: rel, vecchio: vecchio, nuovo: nuovo, cambiati: cambiati}, nil
}

// autoreCommit è l'autore git di una modifica: il nome dell'utente del forum, con un
// indirizzo che non esiste (.invalid) ma che porta il suo user_id.
func autoreCommit(u *utente) string {
	return fmt.Sprintf("%s <utente-%s@gerbillo.invalid>", u.Nome, strings.ReplaceAll(u.ID, ":", "-"))
}

func metti(m map[string]any, percorso []string, v any) {
	for _, k := range percorso[:len(percorso)-1] {
		sotto, ok := m[k].(map[string]any)
		if !ok {
			sotto = map[string]any{}
			m[k] = sotto
		}
		m = sotto
	}
	m[percorso[len(percorso)-1]] = v
}

// togli toglie la chiave e le mappe rimaste vuote.
func togli(m map[string]any, percorso []string) {
	if len(percorso) == 1 {
		delete(m, percorso[0])
		return
	}
	if sotto, ok := m[percorso[0]].(map[string]any); ok {
		togli(sotto, percorso[1:])
		if len(sotto) == 0 {
			delete(m, percorso[0])
		}
	}
}

type voceModulo struct {
	Chiave, Etichetta, Valore, Importato string
	Righe                                int
	Diverso                              bool
	Anteprima                            anteprimaDatazione // solo per la Datazione
	User3, User3EDTF                     string             // idem: il suggerimento da Coppermine
	Gruppi                               []gruppoCategorie  // solo per le Categorie, dal vocabolario
	TagInterni                           []tagInterno       // solo per i Tag: l'aiuto accanto
	Chip                                 string             // slug, tags, authors: campo a chip (#53)
	Opzioni                              []opzioneChip      // i valori già scelti del campo a chip
	Ereditato                            *puntoEreditato    // solo per il Punto geografico (#54)
	Vicine                               []propostaEntita   // solo per «Cosa ritrae?»: entro 5 km (#63)
	PuntoFoto                            string             // idem: il Punto, per «Non è nell'elenco»
}

// puntoEreditato è il Punto geografico della prima Entità, che la Foto eredita se non ha il suo.
type puntoEreditato struct {
	Lat, Lon float64
	Diga     string
}

// gruppoCategorie sono le Categorie del vocabolario con lo stesso primo pezzo di percorso.
type gruppoCategorie struct {
	Nome    string
	Opzioni []opzione
}

type opzione struct {
	Valore, Testo string
	Scelta        bool
}

// gruppiCategorie raggruppa il vocabolario per percorso; le Categorie scelte che non ci
// sono restano visibili, così si possono togliere.
func gruppiCategorie(voc *vocabolario, scelte []string) []gruppoCategorie {
	var g []gruppoCategorie
	aggiungi := func(gruppo, valore, testo string) {
		if len(g) == 0 || g[len(g)-1].Nome != gruppo {
			g = append(g, gruppoCategorie{Nome: gruppo})
		}
		o := &g[len(g)-1].Opzioni
		*o = append(*o, opzione{valore, testo, slices.Contains(scelte, valore)})
	}
	for _, c := range voc.Categories {
		primo, _, _ := strings.Cut(c, "/")
		aggiungi(primo, c, voc.etichetta(c)) // per etichetta: «turbina Pelton» (#63)
	}
	for _, c := range scelte {
		if c != "" && !slices.Contains(voc.Categories, c) {
			aggiungi("fuori dal vocabolario", c, c)
		}
	}
	return g
}

// corpoFotoBackend è la scheda di una Foto: il modulo e l'esito dell'ultimo salvataggio.
type corpoFotoBackend struct {
	Pid             string
	Coda            *codaFoto // «Da sistemare» una alla volta (#128)
	Azione          string    // dove manda il modulo: nella coda porta con sé filtro e visti
	Rigenera        bool      // «Rigenera le Varianti»: c'è, e la Foto è pubblica (#138)
	CopiaLocale     bool      // per l'admin: la Foto ha la copia locale, che si può cancellare (#186)
	Impronta        string    // del file di arricchimento da cui parte il modulo (#86)
	Pubblica, Build string
	Errore, Salvato string
	Voci            []voceModulo
	// Navigazione nell'elenco filtrato da cui si è aperta la scheda (#49).
	Elenco, Prima, Dopo string
	Pos, Tot            int
	Testata             testata // la Foto e le informazioni tecniche (#55)
}

// foto risponde a /admin/foto/<pid>: la scheda in GET, il salvataggio in POST. Il modulo
// salva con htmx: la risposta è il solo modulo, con i valori salvati e l'esito.
func (r *redazione) foto(w http.ResponseWriter, req *http.Request) {
	resto := strings.Trim(strings.TrimPrefix(req.URL.Path, "/admin/foto"), "/")
	switch resto {
	case "":
		q := req.URL.Query()
		if c := strings.TrimSpace(cmp.Or(q.Get("cerca"), q.Get("pid"))); c != "" {
			rimanda(w, r.dove(c))
			return
		}
		r.elencoFoto(w, req)
		return
	case "freschezza":
		r.freschezza(w, req)
		return
	}
	// Un pid che non è né cifre né ULID non diventa un nome di file: 404 (#130).
	if p, ok := strings.CutSuffix(resto, "/file"); ok && pidValido(p) {
		r.fileDellaFoto(w, req, p)
		return
	}
	if p, ok := strings.CutSuffix(resto, "/varianti"); ok && pidValido(p) {
		r.rigeneraVarianti(w, req, p)
		return
	}
	pid := resto
	if !pidValido(pid) {
		http.NotFound(w, req)
		return
	}
	c := corpoFotoBackend{Pid: pid, Pubblica: "../f/" + pid + "/"}
	q := req.URL.Query()
	fCoda, visti := leggiFiltro(q), leggiPids(q.Get("visti"))
	if q.Get("coda") == "1" {
		c.Coda = r.codaDi(pid, fCoda, visti)
		c.Azione = "foto/" + pid + "?" + valoriCoda(fCoda, visti).Encode()
	}
	{
		f := leggiFiltro(req.URL.Query())
		prima, dopo, pos, tot := r.vicine(pid, f)
		c.Elenco, c.Pos, c.Tot = "foto/"+f.query(), pos, tot
		if prima != "" {
			c.Prima = "foto/" + prima + f.query()
		}
		if dopo != "" {
			c.Dopo = "foto/" + dopo + f.query()
		}
	}
	modulo := map[string]string{}
	if req.Method == http.MethodPost {
		// Un campo assente varrebbe vuoto. La sentinella è l'ultimo campo del modulo, così
		// manca anche in un corpo troncato (#85).
		if err := req.ParseForm(); err != nil || req.PostForm.Get("modulo_completo") != "1" {
			http.Error(w, "Modulo incompleto: non è stato salvato nulla. Ricarica la pagina.", http.StatusBadRequest)
			return
		}
		for _, k := range campiEditoriali {
			// Le liste arrivano come più valori (select multiple, chip) o come righe di un testo.
			modulo[k.chiave] = strings.Join(req.PostForm[k.chiave], "\n")
		}
		cambiati, err := r.salva(pid, req.PostForm.Get("impronta"), modulo, utenteDi(req))
		switch {
		case errors.Is(err, errFotoCambiata):
			// Si tiene l'impronta vecchia: un altro Salva non sovrascrive quello che è cambiato.
			c.Errore, c.Impronta = "Non salvato: "+err.Error()+".", req.PostForm.Get("impronta")
		case err != nil:
			c.Errore = "Non salvato: " + err.Error()
		case len(cambiati) == 0:
			c.Salvato = "Nessun campo cambiato."
			modulo = map[string]string{}
		default:
			r.richiediBuild()
			c.Salvato = "Salvato: " + strings.Join(cambiati, ", ") + ". La pagina della Foto cambia dopo il build."
			modulo = map[string]string{}
		}
		// Nella coda, dopo Salva si passa alla successiva (#128).
		if c.Coda != nil && err == nil {
			if dopo := r.dopoInCoda(pid, fCoda, visti); daHtmx(req) {
				w.Header().Set("HX-Redirect", dopo)
			} else {
				rimanda(w, "../"+dopo) // relativo a /admin/foto/<pid>
				return
			}
		}
	}
	pub, imp, idx, err := r.fotoDaModificare(pid)
	if errors.Is(err, os.ErrNotExist) {
		http.NotFound(w, req)
		return
	} else if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	for _, k := range campiEditoriali {
		v := k.valore(pub)
		if inviato, ok := modulo[k.chiave]; ok {
			v = inviato // dopo un errore si ripropone quello che si era scritto
		}
		vm := voceModulo{Chiave: k.chiave, Etichetta: k.etichetta, Valore: v, Importato: k.valore(imp),
			Righe: k.righe, Diverso: k.valore(pub) != k.valore(imp)}
		if k.lista && k.chiave != "categories" {
			vm.Chip, vm.Opzioni = k.chiave, r.opzioniChip(k.chiave, strings.Split(v, "\n"))
		}
		if p := pub.Geolocation.Coords; k.chiave == "slug" && p != nil {
			vm.Vicine = r.vociNote().vicine(p.Latitudine, p.Longitudine, strings.Split(v, "\n"))
			vm.PuntoFoto = testoPunto(p.Latitudine, p.Longitudine)
		}
		if k.chiave == "categories" && r.voc != nil {
			vm.Gruppi = gruppiCategorie(r.voc, strings.Split(v, "\n"))
		}
		if k.chiave == "tags" && r.voc != nil {
			vm.TagInterni = r.voc.TagsInterni
		}
		if k.chiave == "geolocation.coords" && len(pub.Slug) > 0 {
			if i := slices.IndexFunc(idx, func(e entita) bool { return e.Slug == pub.Slug[0] }); i >= 0 && idx[i].Geolocation.Coords != nil {
				c := idx[i].Geolocation.Coords
				vm.Ereditato = &puntoEreditato{c.Latitudine, c.Longitudine, idx[i].Title}
			}
		}
		if k.chiave == "datazione" {
			vm.Anteprima = anteprimaDi(v)
			if pub.Datazione == "" && strings.TrimSpace(pub.Coppermine.Data) != "" {
				vm.User3 = pub.Coppermine.Data
				if d, ok := interpretaUser3(pub.Coppermine.Data, annoCaricamento(pub)); ok {
					vm.User3EDTF = d.edtf
				}
			}
		}
		c.Voci = append(c.Voci, vm)
	}
	c.Impronta = cmp.Or(c.Impronta, r.impronta(pid))
	if r.rigenera != nil && (pub.Formato == formatoImmagine || pub.Formato == formatoPDF) {
		if st, _, err := r.strati(); err == nil {
			_, c.Rigenera, _ = st.foto(filepath.Join(r.contenuti, "importazione", fileFoto(pid)))
		}
	}
	if r.copie != nil && utenteDi(req).Admin() {
		c.CopiaLocale = slices.ContainsFunc(pub.Original, func(v voceOriginale) bool { return v.Store == storeGerbillo })
	}
	c.Build = r.statoBuild()
	c.Testata = r.testataDi(pub)
	if req.Method == http.MethodPost && daHtmx(req) {
		mostraFrammento(w, "modulo", c)
		return
	}
	mostraPagina(w, req, "foto", "Foto "+pid, c)
}

// anteprimaDatazione è la resa in italiano della Datazione mentre si scrive (#51).
type anteprimaDatazione struct {
	Testo, EDTF, Errore string
}

func anteprimaDi(v string) anteprimaDatazione {
	if strings.TrimSpace(v) == "" {
		return anteprimaDatazione{}
	}
	e, err := normalizzaDatazione(v)
	if err != nil {
		return anteprimaDatazione{Errore: "Non valida: non si salva."}
	}
	a := anteprimaDatazione{Testo: datazioneItaliana(e)}
	if e != strings.TrimSpace(v) {
		a.EDTF = e // forma italiana: si salva in EDTF
	}
	return a
}

// datazione risponde a /admin/datazione?datazione=…, che il campo chiede mentre si scrive.
func datazione(w http.ResponseWriter, req *http.Request) {
	// Il campo si chiama datazione nella scheda, valore.datazione nella modifica in blocco.
	v := req.URL.Query().Get("datazione")
	for _, x := range req.URL.Query() {
		v = cmp.Or(v, x[0])
	}
	mostraFrammento(w, "anteprima-datazione", anteprimaDi(v))
}

func annoCaricamento(f *fotoPubblicata) int {
	if t, err := time.Parse(time.RFC3339, f.Date); err == nil {
		return t.Year()
	}
	return time.Now().Year()
}

var rePidURL = regexp.MustCompile(`/f/([0-9a-z]+)(?:/|$|\?|#)`)

// dove porta il campo della barra (#57), relativo a /admin/foto/: un numero apre la Foto se
// esiste, l'URL di una pagina pubblica della Foto apre quella Foto, un testo apre l'elenco
// con il filtro testo libero.
func (r *redazione) dove(c string) string {
	pid := strings.ToLower(strings.TrimPrefix(c, "#"))
	if m := rePidURL.FindStringSubmatch(c); m != nil {
		pid = m[1]
	}
	if pidValido(pid) {
		if _, ok := r.indiceCorrente().perPid[pid]; ok || esiste(filepath.Join(r.contenuti, "importazione", fileFoto(pid))) {
			return pid
		}
	}
	return "./?" + url.Values{"q": {c}}.Encode()
}

// rimanda con un Location relativo: http.Redirect lo renderebbe assoluto, e dietro nginx
// si perderebbe il prefisso /gerbillo/ dell'anteprima.
func rimanda(w http.ResponseWriter, dove string) {
	w.Header().Set("Location", dove)
	w.WriteHeader(http.StatusSeeOther)
}

// admin è la home del Backend.
func (r *redazione) admin(w http.ResponseWriter, req *http.Request) {
	if req.URL.Path != "/admin/" {
		http.NotFound(w, req)
		return
	}
	idx := r.indiceCorrente()
	mostraPagina(w, req, "home", "Gerbillo", corpoHome{Build: r.statoBuild(), Aggiornato: aggiornatoAlle(idx),
		Filtri: filtro{}.vociDaSistemare(idx), Totale: len(idx.Foto), Admin: utenteDi(req).Admin(), Avvisi: idx.Avvisi, Correzioni: r.quanteInCoda(),
		Originali: r.copie != nil && utenteDi(req).Admin()})
}

// ricalcola rilancia il build completo, e con lui l'indice. Solo per l'admin.
func (r *redazione) ricalcola(w http.ResponseWriter, req *http.Request) {
	if req.Method != http.MethodPost {
		http.Error(w, "serve un POST", http.StatusMethodNotAllowed)
		return
	}
	if !utenteDi(req).Admin() {
		http.Error(w, "serve l'admin", http.StatusForbidden)
		return
	}
	r.richiediBuild()
	fmt.Fprint(w, `<span class="nota" role="status">Build richiesto: segui il widget in alto.</span>`)
}

// redazioneAnteprima prepara la modifica diretta nell'anteprima (ADR 0011). L'immagine ha in
// seme/ l'Importazione dei dati di test, l'Indice delle Entità e testdata/arricchimento; le opzioni
// del build vengono dall'ambiente, come nella CI (#131). All'avvio il Backend crea in /tmp un Repository dei
// contenuti con il solo Livello di arricchimento (l'Importazione resta nell'immagine), e i
// build scrivono in /tmp solo i file diversi dalla Gallery dell'immagine. Senza seme/
// la modifica non c'è.
func redazioneAnteprima(seme, contenuti, dist, modifiche, indiceRed string) (*redazione, error) {
	if !esiste(filepath.Join(seme, "indice.json")) {
		return nil, nil
	}
	if !esiste(filepath.Join(contenuti, ".git")) {
		if err := os.MkdirAll(contenuti, 0o755); err != nil {
			return nil, err
		}
		if err := os.Symlink(filepath.Join(seme, "importazione"), filepath.Join(contenuti, "importazione")); err != nil {
			return nil, err
		}
		if err := os.CopyFS(filepath.Join(contenuti, "arricchimento"), os.DirFS(filepath.Join(seme, "arricchimento"))); err != nil {
			return nil, err
		}
		// Le Entità della Gallery stanno fuori dal Livello di arricchimento (ADR 0018).
		if semeEntita := filepath.Join(contenuti, "arricchimento", "entita"); esiste(semeEntita) {
			if err := os.Rename(semeEntita, filepath.Join(contenuti, "entita")); err != nil {
				return nil, err
			}
			if err := registra(contenuti, "entita", "anteprima: Entità da testdata/arricchimento/entita", ""); err != nil {
				return nil, err
			}
		}
		if err := registra(contenuti, "arricchimento", "anteprima: Livello di arricchimento da testdata/arricchimento", ""); err != nil {
			return nil, err
		}
	}
	// Un commit interrotto da un arresto brusco lascia il lock, e ogni salvataggio dopo fallirebbe:
	// all'avvio nessun git è in corso, quindi si toglie (#152).
	if err := os.Remove(filepath.Join(contenuti, ".git", "index.lock")); err == nil {
		log.Print("Repository dei contenuti: tolto .git/index.lock lasciato da un arresto brusco")
	}
	opz := opzioniDaAmbiente()
	// Il build del Backend eredita l'ambiente, con i percorsi del Repository dei contenuti di
	// /tmp e della Gallery delle modifiche al posto di quelli dell'immagine.
	args := []string{"build", "-confronta", dist, "-redazione", indiceRed}
	env := append(os.Environ(), "GERBILLO_CONTENTS="+contenuti, "GERBILLO_INDEX="+filepath.Join(seme, "indice.json"),
		"GERBILLO_DIST="+modifiche, "GERBILLO_ENRICHMENT=")
	eseguibile, err := os.Executable()
	if err != nil {
		return nil, err
	}
	store := storeDaAmbiente()
	r := &redazione{contenuti: contenuti, indice: filepath.Join(seme, "indice.json"),
		fileIndice: indiceRed, semeIndice: filepath.Join(seme, "redazione.json"), opz: opz,
		rigenera: nuovoRigeneratore(store, os.Getenv("GERBILLO_VARIANTS")), nominatim: nominatimDaAmbiente()}
	if dir := store.radici[storeGerbillo]; dir != "" {
		// Nell'anteprima le copie locali di prova vengono dal seme, la prima volta (#186).
		if da := filepath.Join(seme, "originals"); esiste(da) && !esiste(filepath.Join(dir, ".dal-seme")) {
			if err := os.CopyFS(dir, os.DirFS(da)); err != nil {
				return nil, fmt.Errorf("copie locali dal seme: %w", err)
			}
			if err := os.WriteFile(filepath.Join(dir, ".dal-seme"), nil, 0o644); err != nil {
				return nil, err
			}
		}
		r.copie = nuovoCopiatore(r, store, os.Getenv("GERBILLO_CACHE"))
	}
	if s := os.Getenv("GERBILLO_STATE"); s != "" {
		r.correzioni = &archivioCorrezioni{dir: filepath.Join(s, "correzioni")}
	}
	if err := r.caricaIndice(); err != nil {
		log.Printf("indice della redazione: %v", err)
	}
	if voc, err := leggiVocabolario(filepath.Join(seme, "vocabolario.yaml")); err != nil {
		log.Printf("vocabolario: %v; le Categorie non si controllano", err)
	} else {
		r.usaVocabolario(voc)
	}
	r.dopoBuild = func() {
		if err := r.caricaIndice(); err != nil {
			log.Printf("indice della redazione: %v", err)
		}
	}
	r.build = func() error {
		cmd := exec.Command(eseguibile, args...)
		cmd.Env = env
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		return cmd.Run()
	}
	return r, nil
}
