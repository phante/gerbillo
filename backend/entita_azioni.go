package main

// Strumenti dei Moderatori sulle Entità della Gallery (#71, ADR 0018): unire due Entità,
// rinominarne lo Slug e crearne una da un album di Coppermine. Ogni azione è un commit solo, con
// le Foto spostate e lo Slug vecchio come Alias, così il vecchio URL rimanda al nuovo e Annulla
// (#59) riporta tutto indietro.

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// fotoConSlug sono i pid delle Foto che hanno slug fra le Entità, anche riservate.
func (r *redazione) fotoConSlug(st *strati, slug string) ([]string, error) {
	file, err := filepath.Glob(filepath.Join(r.contenuti, "importazione", "foto", "*.yaml"))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range file {
		f, _, err := st.foto(p)
		if err != nil {
			return nil, err
		}
		if slices.Contains(f.Slug, slug) {
			out = append(out, f.Pid)
		}
	}
	slices.SortFunc(out, cmpPid)
	return out, nil
}

// spostaFoto prepara le Foto da uno Slug all'altro; chi la chiama tiene r.salvataggio.
func (r *redazione) spostaFoto(da, a string) ([]fileNuovo, error) {
	st, _, err := r.strati()
	if err != nil {
		return nil, err
	}
	pids, err := r.fotoConSlug(st, da)
	if err != nil || len(pids) == 0 {
		return nil, err
	}
	e, err := r.calcolaBlocco(pids, modificaBlocco{aggiungi: map[string][]string{"slug": {a}}, togli: map[string][]string{"slug": {da}}})
	if err != nil {
		return nil, err
	}
	if len(e.errori) > 0 {
		return nil, fmt.Errorf("%d Foto non si possono spostare: %s", len(e.errori), strings.Join(e.errori, "; "))
	}
	return e.file, nil
}

// registraEntita scrive i file delle Foto e fa un commit solo con le Entità già scritte.
func (r *redazione) registraEntita(file []fileNuovo, msg string, u *utente) error {
	for _, f := range file {
		if err := f.scrivi(r.contenuti); err != nil {
			return err
		}
	}
	if err := registra(r.contenuti, ".", msg+"\n\nOperazione: "+idOperazione(), autoreCommit(u)); err != nil {
		return err
	}
	r.cache.mu.Lock()
	r.cache.voci = nil
	r.cache.mu.Unlock()
	r.richiediBuild()
	return nil
}

// sposta porta l'Entità da in a: le sue Foto, e lo Slug e gli Alias di da diventano Alias di a.
// Con a nuova (Rinomina) il file di da diventa quello di a.
func (r *redazione) sposta(da, a string, u *utente, rinomina bool) error {
	r.salvataggio.Lock()
	defer r.salvataggio.Unlock()
	fd, err := r.leggiFileEntita(da)
	if err != nil {
		return fmt.Errorf("%s non è un'Entità della Gallery", da)
	}
	fa := fd
	if !rinomina {
		if fa, err = r.leggiFileEntita(a); err != nil {
			return fmt.Errorf("%s non è un'Entità della Gallery", a)
		}
	} else if esiste(r.fileDiEntita(a)) {
		return fmt.Errorf("%s esiste già", a)
	}
	alias := append(slices.Clone(fa.Aliases), da)
	if !rinomina {
		alias = append(alias, fd.Aliases...)
	}
	fa.Aliases = slices.DeleteFunc(slices.Compact(sortedCopy(alias)), func(x string) bool { return x == a })
	// Prima il file di a: le Foto si controllano contro le Entità, e a deve già esserci.
	vecchio, _ := os.ReadFile(r.fileDiEntita(a))
	b, err := yamlDi(fa)
	if err != nil {
		return err
	}
	if err := scriviAtomico(r.fileDiEntita(a), b); err != nil {
		return err
	}
	foto, err := r.spostaFoto(da, a)
	if err == nil {
		err = os.Remove(r.fileDiEntita(da))
	}
	if err != nil {
		if rinomina {
			os.Remove(r.fileDiEntita(a))
		} else {
			scriviAtomico(r.fileDiEntita(a), vecchio)
		}
		return err
	}
	verbo := "unita a " + a
	if rinomina {
		verbo = "rinominata in " + a
	}
	return r.registraEntita(foto, fmt.Sprintf("entità %s: %s, %d Foto", da, verbo, len(foto)), u)
}

func sortedCopy(s []string) []string {
	c := slices.Clone(s)
	slices.Sort(c)
	return c
}

// azioneEntita risponde a POST /admin/entita/<slug> con azione=unisci|rinomina.
func (r *redazione) azioneEntita(w http.ResponseWriter, req *http.Request, slug string) bool {
	var err error
	dove := slug
	switch req.PostFormValue("azione") {
	case "collega":
		a := req.PostFormValue("con")
		err, dove = r.collega(slug, a, utenteDi(req)), a
	case "unisci":
		tolta := req.PostFormValue("con")
		if tolta == slug || !slugValido(tolta) {
			err = errors.New("scegli un'altra Entità della Gallery")
		} else {
			err = r.sposta(tolta, slug, utenteDi(req), false)
		}
	case "rinomina":
		nuovo := strings.TrimSpace(req.PostFormValue("slug"))
		u, _ := r.entitaUnite()
		occupato := u != nil && (u.rimandi[nuovo] != "" || slices.ContainsFunc(u.idx, func(e entita) bool { return e.Slug == nuovo }))
		switch {
		case !slugValido(nuovo):
			err = fmt.Errorf("%q non è uno Slug (sezione/nome)", nuovo)
		case occupato:
			err = fmt.Errorf("%s è già usato", nuovo)
		default:
			err, dove = r.sposta(slug, nuovo, utenteDi(req), true), nuovo
		}
	default:
		return false
	}
	if err != nil {
		mostraPagina(w, req, "entita-errore", "Non fatto", err.Error())
		return true
	}
	rimanda(w, strings.Repeat("../", strings.Count(slug, "/"))+dove) // relativo a /admin/entita/<slug>
	return true
}

// propostaAlbum è un album da cui creare un'Entità, con i valori proposti e le sue Foto.
type propostaAlbum struct {
	Aid                                   int
	Titolo, Nome, Sezione, Stato, Regione string
	Foto                                  []miniaturaBackend
}

// sezioneDaCategoria propone la sezione dalla categoria radice di Coppermine.
func sezioneDaCategoria(radice string) string {
	r := strings.ToLower(radice)
	for prefisso, s := range map[string]string{"dighe": "dighe", "centrali": "centrali", "opere": "opere", "meeting": "eventi"} {
		if strings.HasPrefix(r, prefisso) {
			return s
		}
	}
	return ""
}

// percorsoAlbum è il percorso delle categorie di Coppermine sopra l'album, dalla radice.
func percorsoAlbum(cpg albumCoppermine, aid int) []string {
	var p []string
	cid := cpg.Album[aid].Categoria
	for cid != 0 && len(p) < 10 {
		c, ok := cpg.Categorie[cid]
		if !ok {
			break
		}
		p = append([]string{c.Nome}, p...)
		cid = c.Parent
	}
	return p
}

// proposteAlbum prepara l'anteprima di «Crea dall'album» per gli album aids.
func (r *redazione) proposteAlbum(aids []int) ([]propostaAlbum, error) {
	var cpg albumCoppermine
	_, idx, err := leggiStrati(r.contenuti, r.indice, nuovoLivello(r.contenuti, ""), &cpg)
	if err != nil {
		return nil, err
	}
	// Stato e regione si riconoscono se sono scritti come nell'Indice delle Entità.
	nomi := map[string]string{}
	for _, e := range idx {
		for _, x := range []string{e.Geolocation.Stato, e.Geolocation.Regione} {
			if x != "" {
				nomi[normLuogo(x)] = x
			}
		}
	}
	var out []propostaAlbum
	for _, aid := range aids {
		a, ok := cpg.Album[aid]
		if !ok {
			continue
		}
		p := percorsoAlbum(cpg, aid)
		pr := propostaAlbum{Aid: aid, Titolo: a.Title, Nome: a.Title}
		if len(p) > 0 {
			pr.Sezione = sezioneDaCategoria(p[0])
		}
		stato, regione := luogo(append(p, a.Title))
		pr.Stato, pr.Regione = nomi[stato], nomi[regione]
		for _, x := range r.indiceCorrente().Foto {
			if x.Aid == aid {
				pr.Foto = append(pr.Foto, miniaturaBackend{Pid: x.Pid, Titolo: x.Titolo, Mini: x.Mini, Link: "foto/" + x.Pid})
			}
		}
		out = append(out, pr)
	}
	return out, nil
}

// daAlbum risponde a /admin/entita/da-album?a=…: in GET l'anteprima, in POST la creazione.
func (r *redazione) daAlbum(w http.ResponseWriter, req *http.Request) {
	req.ParseForm() // gli album arrivano nella query (GET) o nei campi nascosti del modulo (POST)
	q := req.Form
	var aids []int
	for _, a := range q["a"] {
		if n, err := strconv.Atoi(a); err == nil {
			aids = append(aids, n)
		}
	}
	if req.Method != http.MethodPost {
		p, err := r.proposteAlbum(aids)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		mostraPagina(w, req, "da-album", "Crea dall'album", struct {
			Album   []propostaAlbum
			Sezioni []string
			Query   string
		}{p, chiaviOrdinate(sezioniEntita), url.Values{"a": q["a"]}.Encode()})
		return
	}
	creati, err := r.creaDaAlbum(req, aids)
	if err != nil {
		mostraPagina(w, req, "entita-errore", "Non fatto", err.Error())
		return
	}
	if len(creati) == 1 {
		rimanda(w, creati[0])
		return
	}
	rimanda(w, "./?senza-pagina=1")
}

// creaDaAlbum crea un'Entità per album, con le Foto scelte, e toglie loro da-collegare.
func (r *redazione) creaDaAlbum(req *http.Request, aids []int) ([]string, error) {
	r.salvataggio.Lock()
	defer r.salvataggio.Unlock()
	u, err := r.entitaUnite()
	if err != nil {
		return nil, err
	}
	occupato := func(s string) bool {
		return u.rimandi[s] != "" || esiste(r.fileDiEntita(s)) || slices.ContainsFunc(u.idx, func(e entita) bool { return e.Slug == s })
	}
	var creati, descrizione []string
	var file []fileNuovo
	for _, aid := range aids {
		k := strconv.Itoa(aid)
		sezione, nome := req.PostFormValue("sezione."+k), strings.TrimSpace(req.PostFormValue("nome."+k))
		if _, ok := sezioniEntita[sezione]; !ok || nome == "" {
			return nil, fmt.Errorf("album %d: servono tipo e nome", aid)
		}
		slug := slugPer(sezione, nome, func(s string) bool { return occupato(s) || slices.Contains(creati, s) })
		f := &fileEntitaGallery{Title: nome}
		f.Geolocation.Stato, f.Geolocation.Regione = strings.TrimSpace(req.PostFormValue("stato."+k)), strings.TrimSpace(req.PostFormValue("regione."+k))
		b, err := yamlDi(f)
		if err != nil {
			return nil, err
		}
		if err := scriviAtomico(r.fileDiEntita(slug), b); err != nil {
			return nil, err
		}
		pids := leggiPids(strings.Join(req.PostForm["foto."+k], ","))
		if len(pids) > 0 {
			e, err := r.calcolaBlocco(pids, modificaBlocco{aggiungi: map[string][]string{"slug": {slug}}, togli: map[string][]string{"tags": {"da-collegare"}}})
			if err != nil {
				return nil, err
			}
			file = append(file, e.file...)
		}
		creati = append(creati, slug)
		descrizione = append(descrizione, fmt.Sprintf("%s dall'album %d, %d Foto", slug, aid, len(pids)))
	}
	if len(creati) == 0 {
		return nil, errors.New("nessun album")
	}
	return creati, r.registraEntita(file, "entità: "+strings.Join(descrizione, "; "), utenteDi(req))
}
