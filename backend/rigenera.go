package main

// «Rigenera le Varianti» nella scheda della Foto (#138): rigenera subito le Varianti di una
// Foto, sovrascrivendo i file, con la stessa lettura dell'Originale (leggiOriginale, ADR 0021)
// e la stessa scrittura (scriviVarianti) del comando varianti.

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var (
	errRiprova   = errors.New("un'altra rigenerazione è in corso: riprova fra poco")
	errRiservata = errors.New("la Foto non è pubblica: non ha Varianti")
)

// rigeneratore rigenera una Foto alla volta in tutto il processo: una rigenerazione usa circa
// 205 MiB, con un container da 384 MiB (#11).
type rigeneratore struct {
	store    storeOriginali
	varianti string // GERBILLO_VARIANTS: la cartella servita come /gallery/f/
	lock     sync.Mutex
	client   *http.Client
}

func nuovoRigeneratore(store storeOriginali, varianti string) *rigeneratore {
	if varianti == "" || len(store.radici)+len(store.remoti) == 0 {
		return nil // senza Varianti o senza store il pulsante non c'è
	}
	return &rigeneratore{store: store, varianti: varianti, client: &http.Client{Timeout: time.Minute}}
}

// rigenera le Varianti di f. Restituisce l'esito da mostrare; le voci scartate lo accompagnano.
func (g *rigeneratore) rigenera(f *fotoPubblicata, pubblica bool) (string, error) {
	if !pubblica {
		return "", errRiservata
	}
	if !g.lock.TryLock() {
		return "", errRiprova
	}
	defer g.lock.Unlock()
	var scartate []string
	segnala := func(_ fotoOriginale, m string) { scartate = append(scartate, m) }
	fo := fotoOriginale{f.Pid, f.Formato, f.Original}
	dir := filepath.Join(g.varianti, f.Pid)
	b, err := leggiOriginale(g.client, g.store, fo, segnala)
	if err != nil {
		return "", err
	}
	var esito string
	switch f.Formato {
	case formatoImmagine:
		if _, err := scriviVarianti(dir, b); err != nil {
			return "", err
		}
		esito = "Varianti rigenerate."
	case formatoPDF:
		if err := scriviAtomico(filepath.Join(dir, nomeDocumento(f.Formato)), b); err != nil {
			return "", err
		}
		esito = "Variante documento rigenerata."
	default:
		return "", fmt.Errorf("il Formato %s non ha Varianti", f.Formato)
	}
	if len(scartate) > 0 {
		esito += " Voci scartate: " + strings.Join(scartate, "; ") + "."
	}
	return esito, nil
}

// rigeneraVarianti risponde a POST /admin/foto/<pid>/varianti.
func (r *redazione) rigeneraVarianti(w http.ResponseWriter, req *http.Request, pid string) {
	if req.Method != http.MethodPost || r.rigenera == nil {
		http.NotFound(w, req)
		return
	}
	st, _, err := r.strati()
	var f *fotoPubblicata
	pubblica := false
	if err == nil {
		f, pubblica, err = st.foto(filepath.Join(r.contenuti, "importazione", fileFoto(pid)))
	}
	if err != nil {
		http.NotFound(w, req)
		return
	}
	c := esitoVarianti{Pid: pid}
	esito, err := r.rigenera.rigenera(f, pubblica)
	switch {
	case errors.Is(err, errRiservata):
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	case errors.Is(err, errRiprova):
		w.WriteHeader(http.StatusConflict)
		c.Errore = err.Error()
	case err != nil:
		c.Errore = "Varianti non rigenerate: " + err.Error()
	default:
		c.Esito = esito
	}
	mostraFrammento(w, "varianti", c)
}

type esitoVarianti struct {
	Pid, Esito, Errore string
}
