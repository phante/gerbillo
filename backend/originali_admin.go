package main

// Pagina admin degli Originali (ADR 0021, #186): le Foto con la copia locale, filtrabili per
// numero di copie remote. L'admin ne sceglie alcune e fa «Cancella copia locale»: il sistema non
// decide quando una copia locale è sicura da togliere, mostra quante copie remote ci sono. Con 0
// copie remote si rifiuta, perché è l'unico Originale.

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// trailerOriginali segna i commit della copia locale cancellata: non si annullano, perché il
// file non c'è più (operazioni.go).
const trailerOriginali = "Originali: copia-locale"

// esitoCopieLocali dice cosa ha fatto «Cancella copia locale».
type esitoCopieLocali struct {
	Cancellate []string
	Rifiutate  []string // «<pid>: motivo»
}

// cancellaCopieLocali toglie la voce gerbillo dalle Foto pids, in un commit solo con autore u,
// poi cancella i file. Una Foto senza copie remote resta com'è.
func (r *redazione) cancellaCopieLocali(pids []string, u *utente) (esitoCopieLocali, error) {
	var e esitoCopieLocali
	r.salvataggio.Lock()
	defer r.salvataggio.Unlock()
	foto, err := r.fotoConCopiaLocale(r.copie.store)
	if err != nil {
		return e, err
	}
	var file []fileNuovo
	var togli []string
	for _, pid := range pids {
		i := slices.IndexFunc(foto, func(f fotoLocale) bool { return f.Pid == pid })
		switch {
		case i < 0:
			e.Rifiutate = append(e.Rifiutate, pid+": non ha la copia locale")
			continue
		case len(foto[i].Remote) == 0:
			e.Rifiutate = append(e.Rifiutate, pid+": nessuna copia remota, è l'unico Originale. Per toglierlo va eliminata la Foto (#183)")
			continue
		}
		f, err := r.cambiaVoci(foto[i].rel, func(voci []voceOriginale) []voceOriginale {
			return slices.DeleteFunc(voci, func(v voceOriginale) bool { return v.Store == storeGerbillo })
		})
		if err != nil {
			return esitoCopieLocali{}, err
		}
		f.pid = pid
		file = append(file, f)
		togli = append(togli, foto[i].Locale.Path)
		e.Cancellate = append(e.Cancellate, pid)
	}
	if len(file) == 0 {
		return e, nil
	}
	msg := fmt.Sprintf("originali: copia locale cancellata per %d Foto\n\n%s\n\n%s", len(file), strings.Join(e.Cancellate, ", "), trailerOriginali)
	// Più YAML, in arricchimento/ o in importazione/: il commit li prende tutti.
	if err := r.scriviERegistra(file, ".", msg, autoreCommit(u)); err != nil {
		return esitoCopieLocali{}, err
	}
	// Il file si cancella solo dopo il commit: un file rimasto senza voce non fa danni.
	for _, p := range togli {
		if err := os.Remove(filepath.Join(r.copie.store.radici[storeGerbillo], filepath.FromSlash(p))); err != nil {
			log.Printf("copia locale %s: voce tolta, file non cancellato: %v", p, err)
		}
	}
	return e, nil
}

// rigaOriginale è una Foto nella pagina degli Originali.
type rigaOriginale struct {
	Pid, Path, Peso string
	Remote          []string
}

// filtroCopie è una voce del filtro per numero di copie remote.
type filtroCopie struct {
	Valore, Testo string
	N             int
	Attivo        bool
}

type corpoOriginali struct {
	Foto   []rigaOriginale
	Filtri []filtroCopie
	Esito  *esitoCopieLocali
	Errore string
}

// paginaOriginali risponde a /admin/originali: l'elenco in GET, «Cancella copia locale» in POST.
// Solo per l'admin.
func (r *redazione) paginaOriginali(w http.ResponseWriter, req *http.Request) {
	u := utenteDi(req)
	if !u.Admin() {
		http.Error(w, "serve l'admin", http.StatusForbidden)
		return
	}
	var c corpoOriginali
	if req.Method == http.MethodPost {
		if err := req.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		e, err := r.cancellaCopieLocali(req.PostForm["pid"], u)
		if err != nil {
			c.Errore = "Non cancellate: " + err.Error()
		} else {
			c.Esito = &e
		}
	}
	foto, err := r.fotoConCopiaLocale(r.copie.store)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	scelto := req.URL.Query().Get("copie")
	conteggi := map[int]int{}
	for _, f := range foto {
		conteggi[len(f.Remote)]++
		if scelto != "" && scelto != strconv.Itoa(len(f.Remote)) {
			continue
		}
		c.Foto = append(c.Foto, rigaOriginale{Pid: f.Pid, Path: f.Locale.Path, Peso: peso(f.Byte), Remote: f.Remote})
	}
	c.Filtri = []filtroCopie{{Valore: "", Testo: "Tutte", N: len(foto), Attivo: scelto == ""}}
	for n := 0; n <= len(storiRemoti); n++ {
		testo := fmt.Sprintf("%d copie remote", n)
		if n == 1 {
			testo = "1 copia remota"
		}
		c.Filtri = append(c.Filtri, filtroCopie{Valore: strconv.Itoa(n), Testo: testo, N: conteggi[n], Attivo: scelto == strconv.Itoa(n)})
	}
	mostraPagina(w, req, "originali", "Originali", c)
}
