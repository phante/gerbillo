package main

// Correzioni in coda (#45, ADR 0016): chi ha una sessione propone valori nuovi per i campi di una
// Foto pubblicata. Moderatori su tutte le Foto e upload_unmoderated sulle proprie salvano subito;
// gli altri passano dalla coda. Una Correzione è un YAML in GERBILLO_STATE/correzioni/, fuori dal
// Repository dei contenuti: solo l'approvazione ci finisce, con un commit che ha per autore chi
// propone, per committer il Moderatore e l'id della Correzione in un trailer.

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// campiCorrezione sono i campi che una Correzione può toccare (ADR 0016).
var campiCorrezione = []string{"title", "description", "alt", "slug", "categories", "tags", "datazione", "authors", "fonte", "geolocation.coords"}

var motiviRifiuto = []string{"non verificabile", "spam", "doppione"}

const (
	statoAperta    = "aperta"
	statoApprovata = "approvata"
	statoRifiutata = "rifiutata"
)

type campoCorrezione struct {
	Da string `yaml:"da"` // il valore pubblicato quando è stata proposta
	A  string `yaml:"a"`  // il valore proposto
}

type correzione struct {
	ID         string                     `yaml:"id"`
	Pid        string                     `yaml:"pid"`
	Autore     struct{ ID, Nome string }  `yaml:"autore"`
	Stato      string                     `yaml:"stato"`
	Creata     time.Time                  `yaml:"creata"`
	Campi      map[string]campoCorrezione `yaml:"campi"`
	Nota       string                     `yaml:"nota,omitempty"`
	Chiusa     time.Time                  `yaml:"chiusa,omitempty"`
	Moderatore string                     `yaml:"moderatore,omitempty"`
	Approvati  []string                   `yaml:"approvati,omitempty"`
	Motivo     string                     `yaml:"motivo,omitempty"`
}

type archivioCorrezioni struct {
	dir string // GERBILLO_STATE/correzioni
	mu  sync.Mutex
}

func (a *archivioCorrezioni) scrivi(c *correzione) error {
	b, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	return scriviAtomico(filepath.Join(a.dir, c.ID+".yaml"), b)
}

func (a *archivioCorrezioni) leggi(id string) (*correzione, error) {
	if !pidValido(id) || len(id) != 26 { // l'id è un ULID: diventa un nome di file
		return nil, os.ErrNotExist
	}
	b, err := os.ReadFile(filepath.Join(a.dir, id+".yaml"))
	if err != nil {
		return nil, err
	}
	c := &correzione{}
	return c, yaml.Unmarshal(b, c)
}

func (a *archivioCorrezioni) tutte() ([]*correzione, error) {
	file, err := filepath.Glob(filepath.Join(a.dir, "*.yaml"))
	if err != nil {
		return nil, err
	}
	var out []*correzione
	for _, p := range file {
		c, err := a.leggi(strings.TrimSuffix(filepath.Base(p), ".yaml"))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		out = append(out, c)
	}
	slices.SortFunc(out, func(x, y *correzione) int { return x.Creata.Compare(y.Creata) })
	return out, nil
}

// saltaCoda dice se u modifica direttamente la Foto f, senza la coda.
func saltaCoda(u *utente, f *fotoPubblicata) bool {
	return u.Moderatore() || (u.ha(permessoUploadUnmoderated) && f.Contributore != nil && f.Contributore.ID == u.ID)
}

// valoriPubblicati sono i valori dei campi della Foto, come nel modulo.
func valoriPubblicati(f *fotoPubblicata) map[string]string {
	v := map[string]string{}
	for _, k := range campiEditoriali {
		v[k.chiave] = k.valore(f)
	}
	return v
}

func campoDi(chiave string) campoEditoriale {
	i := slices.IndexFunc(campiEditoriali, func(c campoEditoriale) bool { return c.chiave == chiave })
	return campiEditoriali[i]
}

// proponi registra la Correzione di u, o la applica subito se u salta la coda.
func (r *redazione) proponi(pid string, modulo map[string]string, nota string, u *utente) (diretta bool, err error) {
	pub, _, _, err := r.fotoDaModificare(pid)
	if err != nil {
		return false, err
	}
	attuali := valoriPubblicati(pub)
	campi := map[string]campoCorrezione{}
	for _, k := range campiCorrezione {
		if v, ok := modulo[k]; ok {
			if v = campoDi(k).normalizza(v); v != attuali[k] {
				campi[k] = campoCorrezione{Da: attuali[k], A: v}
			}
		}
	}
	if len(campi) == 0 {
		return false, errors.New("nessun campo cambiato")
	}
	if saltaCoda(u, pub) {
		nuovi := maps.Clone(attuali)
		for k, c := range campi {
			nuovi[k] = c.A
		}
		_, err := r.salva(pid, r.impronta(pid), nuovi, u)
		return true, err
	}
	// Antispam (#46): al massimo maxCorrezioniAperte aperte per utente.
	if n, err := r.aperteDi(u.ID); err != nil {
		return false, err
	} else if n >= maxCorrezioniAperte {
		return false, fmt.Errorf("hai già %d Correzioni aperte: aspetta che un Moderatore le guardi", n)
	}
	c := &correzione{ID: nuovoULID(time.Now()), Pid: pid, Stato: statoAperta, Creata: time.Now(), Campi: campi, Nota: strings.TrimSpace(nota)}
	c.Autore.ID, c.Autore.Nome = u.ID, u.Nome
	r.correzioni.mu.Lock()
	err = r.correzioni.scrivi(c)
	r.correzioni.mu.Unlock()
	if err == nil {
		r.controllaCoda()
	}
	return false, err
}

// approva applica i campi scelti, con i valori eventualmente ritoccati dal Moderatore.
func (r *redazione) approva(c *correzione, valori map[string]string, mod *utente) error {
	if len(valori) == 0 {
		return errors.New("scegli almeno un campo da approvare")
	}
	r.salvataggio.Lock()
	defer r.salvataggio.Unlock()
	st, idx, err := r.strati()
	if err != nil {
		return err
	}
	f, err := r.prepara(st, idx, c.Pid, func(att map[string]string) map[string]string {
		for k, v := range valori {
			att[k] = v
		}
		return att
	})
	if err != nil {
		return err
	}
	if len(f.cambiati) > 0 {
		autore := &utente{ID: c.Autore.ID, Nome: c.Autore.Nome}
		msg := fmt.Sprintf("foto %s: %s\n\nCorrezione approvata dal Backend (#45).\n\nCorrezione: %s", c.Pid, strings.Join(f.cambiati, ", "), c.ID)
		if err := r.scriviERegistraCome([]fileNuovo{f}, f.rel, msg, autoreCommit(autore), autoreCommit(mod)); err != nil {
			return err
		}
		r.richiediBuild()
	}
	c.Stato, c.Chiusa, c.Moderatore = statoApprovata, time.Now(), mod.Nome
	c.Approvati = slices.Sorted(maps.Keys(valori))
	r.correzioni.mu.Lock()
	defer r.correzioni.mu.Unlock()
	return r.correzioni.scrivi(c)
}

func (r *redazione) rifiuta(c *correzione, motivo string, mod *utente) error {
	c.Stato, c.Chiusa, c.Moderatore, c.Motivo = statoRifiutata, time.Now(), mod.Nome, strings.TrimSpace(motivo)
	r.correzioni.mu.Lock()
	defer r.correzioni.mu.Unlock()
	return r.correzioni.scrivi(c)
}

// campoInCoda è un campo di una Correzione nella coda, con il valore di adesso.
type campoInCoda struct {
	Chiave, Etichetta, Da, A, Ora string
	Cambiato                      bool // pubblicato e partenza diversi: qualcuno l'ha cambiato nel frattempo
}

type correzioneInCoda struct {
	*correzione
	Campi []campoInCoda
}

type fotoInCoda struct {
	Pid, Titolo, Mini string
	Correzioni        []correzioneInCoda
}

// coda sono le Correzioni aperte, raggruppate per Foto.
func (r *redazione) coda() ([]fotoInCoda, error) {
	tutte, err := r.correzioni.tutte()
	if err != nil {
		return nil, err
	}
	var out []fotoInCoda
	for _, c := range tutte {
		if c.Stato != statoAperta {
			continue
		}
		i := slices.IndexFunc(out, func(f fotoInCoda) bool { return f.Pid == c.Pid })
		if i < 0 {
			pub, _, _, err := r.fotoDaModificare(c.Pid)
			if err != nil {
				continue
			}
			out = append(out, fotoInCoda{Pid: c.Pid, Titolo: pub.Title, Mini: r.builderScheda().mini(pub)})
			i = len(out) - 1
		}
		pub, _, _, _ := r.fotoDaModificare(c.Pid)
		ora := valoriPubblicati(pub)
		ci := correzioneInCoda{correzione: c}
		for _, k := range campiCorrezione {
			if x, ok := c.Campi[k]; ok {
				ci.Campi = append(ci.Campi, campoInCoda{k, campoDi(k).etichetta, x.Da, x.A, ora[k], ora[k] != x.Da})
			}
		}
		out[i].Correzioni = append(out[i].Correzioni, ci)
	}
	return out, nil
}

// paginaCorrezioni risponde a /admin/correzioni/: la coda per i Moderatori, «nuova» per chi propone.
func (r *redazione) paginaCorrezioni(w http.ResponseWriter, req *http.Request) {
	u := utenteDi(req)
	resto := strings.Trim(strings.TrimPrefix(req.URL.Path, "/admin/correzioni"), "/")
	switch resto {
	case "nuova":
		r.nuovaCorrezione(w, req)
		return
	case "mie":
		r.mie(w, req)
		return
	}
	if !u.Moderatore() {
		nonModeratore(w, req, u)
		return
	}
	if resto != "" && req.Method == http.MethodPost {
		c, err := r.correzioni.leggi(resto)
		if err != nil || c.Stato != statoAperta {
			http.NotFound(w, req)
			return
		}
		if req.PostFormValue("azione") == "rifiuta-tutte" {
			_, err = r.rifiutaTutte(c.Autore.ID, strings.TrimSpace(req.PostFormValue("motivo")+" "+req.PostFormValue("motivo_libero")), u.Nome)
		} else if req.PostFormValue("azione") == "rifiuta" {
			err = r.rifiuta(c, strings.TrimSpace(req.PostFormValue("motivo")+" "+req.PostFormValue("motivo_libero")), u)
		} else {
			valori := map[string]string{}
			for _, k := range req.PostForm["approva"] {
				if _, ok := c.Campi[k]; ok {
					valori[k] = campoDi(k).normalizza(strings.Join(req.PostForm["valore."+k], "\n"))
				}
			}
			err = r.approva(c, valori, u)
		}
		if err != nil {
			mostraPagina(w, req, "entita-errore", "Non fatto", err.Error())
			return
		}
		rimanda(w, "../correzioni/")
		return
	}
	coda, err := r.coda()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	mostraPagina(w, req, "correzioni", "Correzioni in coda", struct {
		Foto   []fotoInCoda
		Motivi []string
	}{coda, motiviRifiuto})
}

// nuovaCorrezione è il modulo «Segnala una correzione», con il pid già compilato.
func (r *redazione) nuovaCorrezione(w http.ResponseWriter, req *http.Request) {
	u := utenteDi(req)
	pid := req.FormValue("pid")
	if !pidValido(pid) {
		http.NotFound(w, req)
		return
	}
	pub, _, _, err := r.fotoDaModificare(pid)
	if err != nil {
		http.NotFound(w, req)
		return
	}
	c := struct {
		Pid, Titolo, Mini, Esito, Errore string
		Diretta                          bool
		Voci                             []voceModulo
	}{Pid: pid, Titolo: r.builderScheda().titolo(pub), Mini: r.builderScheda().mini(pub), Diretta: saltaCoda(u, pub)}
	if req.Method == http.MethodPost {
		// Una lista senza voci non arriva nel corpo: vale vuota solo se il modulo è intero (#85).
		intero := req.PostFormValue("modulo_completo") == "1"
		modulo := map[string]string{}
		for _, k := range campiCorrezione {
			if _, ok := req.PostForm[k]; ok || (intero && campoDi(k).lista) {
				modulo[k] = strings.Join(req.PostForm[k], "\n")
			}
		}
		diretta, err := r.proponi(pid, modulo, req.PostFormValue("nota"), u)
		switch {
		case err != nil:
			c.Errore = "Non inviata: " + err.Error() + "."
		case diretta:
			c.Esito = "Salvato: la pagina della Foto cambia dopo il build."
		default:
			c.Esito = "Grazie: la Correzione è in coda, la guarda un Moderatore."
		}
		if pub, _, _, err = r.fotoDaModificare(pid); err != nil {
			http.NotFound(w, req)
			return
		}
	}
	for _, k := range campiCorrezione {
		ce := campoDi(k)
		v := voceModulo{Chiave: k, Etichetta: ce.etichetta, Valore: ce.valore(pub), Righe: ce.righe}
		if ce.lista && k != "categories" {
			v.Chip, v.Opzioni = k, r.opzioniChip(k, strings.Split(v.Valore, "\n"))
		}
		if k == "categories" && r.voc != nil {
			v.Gruppi = gruppiCategorie(r.voc, strings.Split(v.Valore, "\n"))
		}
		c.Voci = append(c.Voci, v)
	}
	mostraPagina(w, req, "correzione", "Segnala una correzione", c)
}
