package main

// Sincronizzazione delle Foto nuove da Coppermine (#133, ADR 0004, ADR 0021). Dall'Avvio allo
// Switch Coppermine resta un caricamento alternativo: il Backend, ogni GERBILLO_SINCRONIZZAZIONE
// (24h), confronta i pid di Coppermine con i contenuti. Gerbillo è la fonte: dei pid già presenti
// conta solo il file. I segni vanno in arricchimento come tag interni, e ogni giro con un
// cambiamento è un commit solo, seguito dal build con la coda del Backend.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	tagFileCambiato      = "file-cambiato"       // il file in albums/ non ha più l'impronta della voce coppermine
	tagToltaDaCoppermine = "tolta-da-coppermine" // il pid non c'è più in Coppermine: decide un Moderatore
)

// fonteCoppermine legge Coppermine: nei test è finta.
type fonteCoppermine interface {
	pid() ([]int, error)            // la query leggera: i pid delle Foto approvate
	dati() (*datiCoppermine, error) // tutto, solo quando ci sono pid nuovi
}

type fonteMySQL struct {
	my configMySQL
}

func (f fonteMySQL) apri(usa func(*sql.DB) error) error {
	db, chiudi, err := f.my.apri()
	if err != nil {
		return err
	}
	defer chiudi()
	return usa(db)
}

func (f fonteMySQL) pid() (out []int, err error) {
	err = f.apri(func(db *sql.DB) error {
		r, err := db.Query("SELECT pid FROM `" + f.my.dbGallery + "`.cpg1410_pictures WHERE approved = 'YES'")
		if err != nil {
			return err
		}
		defer r.Close()
		for r.Next() {
			var p int
			if err := r.Scan(&p); err != nil {
				return err
			}
			out = append(out, p)
		}
		return r.Err()
	})
	return out, err
}

func (f fonteMySQL) dati() (d *datiCoppermine, err error) {
	err = f.apri(func(db *sql.DB) error {
		d, err = leggiCoppermine(db, f.my.dbGallery, f.my.dbForum)
		return err
	})
	return d, err
}

type sincronizzazione struct {
	red      *redazione
	fonte    fonteCoppermine
	impronta func(percorso string) (string, error)
	// segnalati sono i segni già dati, tag → pid: un Moderatore che toglie il tag ha deciso,
	// e il giro dopo non lo rimette. Stanno nella cache (GERBILLO_CACHE): se si svuota, un segno
	// torna una volta.
	segnalati map[string]map[string]bool
	cache     string
}

// sincronizzazioneDaAmbiente è nil senza GERBILLO_MYSQL_USER: sul dev non c'è Coppermine.
func sincronizzazioneDaAmbiente(a *ambiente, red *redazione) (*sincronizzazione, time.Duration) {
	if os.Getenv("GERBILLO_MYSQL_USER") == "" || red == nil {
		return nil, 0
	}
	ogni, err := time.ParseDuration(envOr("GERBILLO_SINCRONIZZAZIONE", "24h"))
	if err != nil || ogni <= 0 {
		a.mancanti = append(a.mancanti, "GERBILLO_SINCRONIZZAZIONE (una durata come 24h)")
	}
	store := storeDaAmbiente()
	if store[storeCoppermine] == "" {
		a.serve("GERBILLO_STORE_COPPERMINE")
	}
	impronta, err := nuovaImpronta(store, "")
	if err != nil {
		a.mancanti = append(a.mancanti, err.Error())
	}
	s := &sincronizzazione{red: red, fonte: fonteMySQL{leggiConfigMySQL(a)}, impronta: impronta}
	if c := os.Getenv("GERBILLO_CACHE"); c != "" {
		s.cache = filepath.Join(c, "sincronizzazione.json")
	}
	return s.carica(), ogni
}

func (s *sincronizzazione) carica() *sincronizzazione {
	s.segnalati = map[string]map[string]bool{}
	if b, err := os.ReadFile(s.cache); err == nil {
		if err := json.Unmarshal(b, &s.segnalati); err != nil {
			log.Printf("sincronizzazione: %s: %v", s.cache, err)
		}
	}
	return s
}

func (s *sincronizzazione) gira(ogni time.Duration) {
	for {
		if esito, err := s.giro(); err != nil {
			log.Printf("sincronizzazione: %v", err)
		} else if esito != "" {
			log.Printf("sincronizzazione: %s", esito)
		}
		time.Sleep(ogni)
	}
}

// nostri sono i pid di Coppermine che hanno un YAML in importazione/foto/.
func (s *sincronizzazione) nostri() (map[int]bool, error) {
	file, err := filepath.Glob(filepath.Join(s.red.contenuti, "importazione", "foto", "*.yaml"))
	if err != nil {
		return nil, err
	}
	out := map[int]bool{}
	for _, f := range file {
		if n, err := strconv.Atoi(strings.TrimSuffix(filepath.Base(f), ".yaml")); err == nil {
			out[n] = true
		}
	}
	return out, nil
}

// giro fa una Sincronizzazione. La query completa di Coppermine parte solo con pid nuovi; le
// impronte dei file si controllano a ogni giro, perché un file cambiato non cambia i pid.
// esito è vuoto se non è cambiato nulla: niente commit né build.
func (s *sincronizzazione) giro() (string, error) {
	cp, err := s.fonte.pid()
	if err != nil {
		return "", err
	}
	nostri, err := s.nostri()
	if err != nil {
		return "", err
	}
	var nuovi, spariti []int
	inCp := map[int]bool{}
	for _, p := range cp {
		inCp[p] = true
		if !nostri[p] {
			nuovi = append(nuovi, p)
		}
	}
	for _, p := range slices.Sorted(maps.Keys(nostri)) {
		if !inCp[p] {
			spariti = append(spariti, p)
		}
	}
	r := s.red
	r.salvataggio.Lock()
	defer r.salvataggio.Unlock()
	var parti []string
	if len(nuovi) > 0 {
		n, err := s.scriviNuove(nuovi)
		if err != nil {
			return "", err
		}
		parti = append(parti, fmt.Sprintf("%d nuove", n))
	}
	segni := map[string][]string{} // tag → pid
	for _, p := range spariti {
		segni[tagToltaDaCoppermine] = append(segni[tagToltaDaCoppermine], strconv.Itoa(p))
	}
	segni[tagFileCambiato] = s.fileCambiati(cp, nostri)
	var file []fileNuovo
	for _, tag := range slices.Sorted(maps.Keys(segni)) {
		pids := slices.DeleteFunc(segni[tag], func(p string) bool { return s.segnalati[tag][p] })
		if len(pids) == 0 {
			continue
		}
		e, err := r.calcolaBlocco(pids, modificaBlocco{aggiungi: map[string][]string{"tags": {tag}}})
		if err != nil {
			return "", err
		}
		file = append(file, e.file...)
		if len(e.file) > 0 {
			parti = append(parti, fmt.Sprintf("%d %s", len(e.file), tag))
		}
		if s.segnalati[tag] == nil {
			s.segnalati[tag] = map[string]bool{}
		}
		for _, p := range pids {
			s.segnalati[tag][p] = true
		}
	}
	if len(parti) == 0 {
		return "", nil
	}
	for _, f := range file {
		if err := f.scrivi(r.contenuti); err != nil {
			return "", err
		}
	}
	msg := "sincronizzazione: " + strings.Join(parti, ", ") + "\n\nSincronizzazione da Coppermine (#133)."
	if err := registra(r.contenuti, ".", msg, "Sincronizzazione <sincronizzazione@gerbillo.invalid>"); err != nil {
		return "", err
	}
	if s.cache != "" {
		b, _ := json.Marshal(s.segnalati)
		if err := scriviAtomico(s.cache, b); err != nil {
			log.Printf("sincronizzazione: %v", err)
		}
	}
	r.richiediBuild()
	return strings.Join(parti, ", "), nil
}

// scriviNuove porta in importazione/ le Foto nuove, come l'Importazione: con la voce original,
// senza Entità (finiscono in «Da sistemare»), riservate se l'album non è pubblico.
func (s *sincronizzazione) scriviNuove(nuovi []int) (int, error) {
	d, err := s.fonte.dati()
	if err != nil {
		return 0, err
	}
	d.foto = slices.DeleteFunc(soloApprovate(d.foto), func(f rigaFoto) bool { return !slices.Contains(nuovi, f.pid) })
	foto, rap := converti(d, s.impronta)
	for _, x := range rap.senzaOriginale {
		log.Printf("sincronizzazione: senza Originale: %s", x)
	}
	dir := filepath.Join(s.red.contenuti, "importazione")
	for _, f := range foto {
		if err := scriviAtomico(filepath.Join(dir, "foto", nomeFoto(strconv.Itoa(f.pid))), f.file); err != nil {
			return 0, err
		}
	}
	b, err := yaml.Marshal(d.album) // album e categorie nuovi
	if err != nil {
		return 0, err
	}
	return len(foto), scriviAtomico(filepath.Join(dir, "album.yaml"), b)
}

// fileCambiati sono i pid presenti in Coppermine e in Gerbillo il cui file in albums/ non ha
// l'impronta della voce coppermine. La voce non si tocca.
func (s *sincronizzazione) fileCambiati(cp []int, nostri map[int]bool) []string {
	st, _, err := s.red.strati()
	if err != nil {
		log.Printf("sincronizzazione: %v", err)
		return nil
	}
	var out []string
	for _, p := range cp {
		if !nostri[p] {
			continue
		}
		pid := strconv.Itoa(p)
		f, err := st.importata(filepath.Join(s.red.contenuti, "importazione", fileFoto(pid)))
		if err != nil {
			continue
		}
		for _, v := range f.Original {
			if v.Store != storeCoppermine {
				continue
			}
			if h, err := s.impronta(v.Path); err == nil && h != v.Sha256 {
				out = append(out, pid)
			}
		}
	}
	return out
}
