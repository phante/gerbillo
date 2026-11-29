package main

// Coda delle copie remote degli Originali (ADR 0021, #186). Non ha un file di coda: è ricavata
// dallo stato. Una Foto con la voce gerbillo e senza la voce di uno store remoto configurato
// aspetta la copia. Il copiatore ci passa ogni minuto: legge il file locale, controlla l'impronta,
// lo carica e, solo quando lo store conferma lo SHA-256, aggiunge la voce in fondo a original con
// un commit. Un tentativo fallito si ripete dopo 1, 5, 30 minuti, poi ogni ora. Uno store che non
// risponde non ferma niente: l'admin lo vede in una fascia del Backend e su Telegram.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// attese sono gli intervalli fra un tentativo fallito e il successivo; poi resta l'ultimo.
var attese = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, time.Hour}

// dopoRiepilogo è da quanto una Foto deve aspettare le copie per finire nel riepilogo del giorno.
const dopoRiepilogo = 24 * time.Hour

// fotoLocale è una Foto con la copia locale dell'Originale.
type fotoLocale struct {
	Pid    string
	Voci   []voceOriginale
	Locale voceOriginale
	Remote []string // gli store remoti che hanno la voce, nell'ordine di storiRemoti
	Byte   int64
	Dal    time.Time // quando è stata scritta la copia locale
	rel    string    // il YAML che ha il campo original, relativo al Repository dei contenuti
}

// manca è vero se la Foto non ha la voce dello store remoto nome.
func (f fotoLocale) manca(nome string) bool { return !slices.Contains(f.Remote, nome) }

// tentativo è l'ultimo tentativo fallito di copiare una Foto su uno store.
type tentativo struct {
	N        int
	Prossimo time.Time
	Errore   string
}

// statoRemoto è come sta andando uno store remoto: Dal è il primo fallimento, zero se va.
type statoRemoto struct {
	Dal    time.Time
	Errore string
}

// statoCopie è quello che il copiatore tiene nella cache dell'istanza: si può cancellare.
type statoCopie struct {
	Tentativi map[string]tentativo // "<pid> <store>"
	Riepilogo time.Time            // l'ultimo riepilogo Telegram
}

type copiatore struct {
	red    *redazione
	store  storeOriginali
	file   string // nella cache; "" senza GERBILLO_CACHE: lo stato vive solo in memoria
	ora    func() time.Time
	avvisa func(testo string)          // Telegram: guasti che cominciano e finiscono
	posta  func(oggetto, testo string) // mail all'admin: il riepilogo, che può aspettare (ADR 0023)

	mu     sync.Mutex
	stato  statoCopie
	remoti map[string]*statoRemoto
	attesa map[string]int // Foto senza la voce di ogni store remoto, dall'ultimo giro
}

func nuovoCopiatore(red *redazione, store storeOriginali, cache string) *copiatore {
	c := &copiatore{red: red, store: store, ora: time.Now, avvisa: avvisoTelegram, posta: postaNelLog,
		stato: statoCopie{Tentativi: map[string]tentativo{}}, remoti: map[string]*statoRemoto{}, attesa: map[string]int{}}
	if cache != "" {
		c.file = filepath.Join(cache, "copie.json")
		if b, err := os.ReadFile(c.file); err == nil {
			if err := json.Unmarshal(b, &c.stato); err != nil {
				log.Printf("copie: %s illeggibile, si riparte da capo: %v", c.file, err)
			}
		}
		if c.stato.Tentativi == nil {
			c.stato.Tentativi = map[string]tentativo{}
		}
	}
	for nome := range store.remoti {
		c.remoti[nome] = &statoRemoto{}
	}
	return c
}

// avvisoTelegram manda il messaggio all'admin. Senza Telegram configurato resta nel log.
func avvisoTelegram(testo string) {
	if _, err := telegram(testo); err != nil {
		log.Printf("avviso non mandato (%v): %s", err, testo)
	}
}

// controlla prova gli store per il messaggio di avvio. Uno store remoto che non risponde parte
// già come guasto: la fascia lo mostra e il primo tentativo fallito non manda un altro avviso.
func (c *copiatore) controlla() []rigaAvvio {
	var righe []rigaAvvio
	if fi, err := os.Stat(c.store.radici[storeGerbillo]); err != nil || !fi.IsDir() {
		righe = append(righe, rigaAvvio{false, "Store gerbillo: cartella " + html.EscapeString(c.store.radici[storeGerbillo]) + " non leggibile"})
	} else {
		righe = append(righe, rigaAvvio{true, "Store gerbillo"})
	}
	for _, p := range c.store.problemi {
		righe = append(righe, rigaAvvio{false, html.EscapeString(p)})
	}
	for _, nome := range storiRemoti {
		r := c.store.remoti[nome]
		if r == nil {
			continue
		}
		if err := r.prova(); err != nil {
			c.mu.Lock()
			*c.remoti[nome] = statoRemoto{Dal: c.ora(), Errore: err.Error()}
			c.mu.Unlock()
			righe = append(righe, rigaAvvio{false, fmt.Sprintf("Store %s non risponde: %s", nome, html.EscapeString(err.Error()))})
			continue
		}
		righe = append(righe, rigaAvvio{true, "Store " + nome})
	}
	return righe
}

// postaNelLog è la mail all'admin senza SMTP o senza GERBILLO_ADMIN_EMAIL.
func postaNelLog(oggetto, testo string) {
	log.Printf("mail all'admin non mandata, %s: %s", oggetto, testo)
}

// gira fa un giro subito, poi uno al minuto.
func (c *copiatore) gira() {
	for {
		c.giro()
		time.Sleep(time.Minute)
	}
}

// giro prova le copie che mancano e, una volta al giorno, manda il riepilogo.
func (c *copiatore) giro() {
	foto, err := c.red.fotoConCopiaLocale(c.store)
	if err != nil {
		log.Printf("copie: %v", err)
		return
	}
	attesa := map[string]int{}
	for _, f := range foto {
		for _, nome := range storiRemoti {
			if !f.manca(nome) {
				continue
			}
			attesa[nome]++
			if r := c.store.remoti[nome]; r != nil && c.daProvare(f.Pid, nome) {
				c.esito(f.Pid, nome, c.copia(f, r))
			}
		}
	}
	c.mu.Lock()
	c.attesa = attesa
	c.mu.Unlock()
	c.riepilogo(foto)
	c.salva()
}

func chiaveTentativo(pid, store string) string { return pid + " " + store }

func (c *copiatore) daProvare(pid, store string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	t, ok := c.stato.Tentativi[chiaveTentativo(pid, store)]
	return !ok || !c.ora().Before(t.Prossimo)
}

// copia porta la copia locale di f su r e aggiunge la voce.
func (c *copiatore) copia(f fotoLocale, r *storeRemoto) error {
	b, err := os.ReadFile(filepath.Join(c.store.radici[storeGerbillo], filepath.FromSlash(f.Locale.Path)))
	if err != nil {
		return err
	}
	// Una copia locale rovinata non si propaga: la verifica la segnalerà (#188).
	if impronta(b) != f.Locale.Sha256 {
		return errors.New("la copia locale non ha l'impronta della voce gerbillo")
	}
	if err := r.scrivi(f.Locale.Path, b); err != nil {
		return err
	}
	return c.red.aggiungiVoce(f.Pid, voceOriginale{Store: r.nome, Path: f.Locale.Path, Sha256: f.Locale.Sha256})
}

// esito registra un tentativo e avvisa quando uno store smette di rispondere o torna.
func (c *copiatore) esito(pid, store string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	k, s := chiaveTentativo(pid, store), c.remoti[store]
	if err == nil {
		delete(c.stato.Tentativi, k)
		if !s.Dal.IsZero() {
			c.avvisa(fmt.Sprintf("Originali: lo store %s risponde di nuovo.", store))
		}
		*s = statoRemoto{}
		return
	}
	log.Printf("copie: %s su %s: %v", pid, store, err)
	t := c.stato.Tentativi[k]
	t.Prossimo = c.ora().Add(attese[min(t.N, len(attese)-1)])
	t.N++
	t.Errore = err.Error()
	c.stato.Tentativi[k] = t
	if s.Dal.IsZero() {
		s.Dal = c.ora()
		c.avvisa(fmt.Sprintf("Originali: lo store %s non risponde: %s", store, html.EscapeString(err.Error())))
	}
	s.Errore = err.Error()
}

// riepilogo manda per mail, al più una volta al giorno, le Foto che aspettano le copie da più di
// 24 ore: chiede attenzione, non subito (ADR 0023).
func (c *copiatore) riepilogo(foto []fotoLocale) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ora().Sub(c.stato.Riepilogo) < 24*time.Hour {
		return
	}
	vecchie, mancanti := 0, map[string]int{}
	for _, f := range foto {
		if c.ora().Sub(f.Dal) < dopoRiepilogo || len(f.Remote) == len(storiRemoti) {
			continue
		}
		vecchie++
		for _, nome := range storiRemoti {
			if f.manca(nome) {
				mancanti[nome]++
			}
		}
	}
	c.stato.Riepilogo = c.ora()
	if vecchie == 0 {
		return
	}
	righe := []string{fmt.Sprintf("%d Foto senza tutte le copie remote da più di 24 ore.", vecchie)}
	for _, nome := range storiRemoti {
		if mancanti[nome] > 0 {
			righe = append(righe, fmt.Sprintf("%s: %d mancanti (%s)", nome, mancanti[nome], c.perche(nome)))
		}
	}
	c.posta("Originali senza tutte le copie remote", strings.Join(righe, "\n"))
}

// perche dice perché uno store non ha le copie. Va chiamata con c.mu.
func (c *copiatore) perche(nome string) string {
	s := c.remoti[nome]
	switch {
	case s == nil:
		return "non configurato"
	case !s.Dal.IsZero():
		return "non risponde: " + s.Errore
	}
	return "copie in corso"
}

func (c *copiatore) salva() {
	if c.file == "" {
		return
	}
	c.mu.Lock()
	b, err := json.Marshal(c.stato)
	c.mu.Unlock()
	if err == nil {
		err = scriviAtomico(c.file, b)
	}
	if err != nil {
		log.Printf("copie: stato non salvato: %v", err)
	}
}

// avvisi sono le righe della fascia per l'admin: store non configurati e store che non rispondono.
func (c *copiatore) avvisi() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := slices.Clone(c.store.problemi)
	for _, nome := range storiRemoti {
		s := c.remoti[nome]
		if s == nil || s.Dal.IsZero() {
			continue
		}
		out = append(out, fmt.Sprintf("Store %s non risponde da %s: %d Foto in attesa", nome, durata(c.ora().Sub(s.Dal)), c.attesa[nome]))
	}
	return out
}

// durata in parole, per la fascia: «5 minuti», «3 ore», «2 giorni».
func durata(d time.Duration) string {
	switch {
	case d < 2*time.Minute:
		return "1 minuto"
	case d < 2*time.Hour:
		return fmt.Sprintf("%d minuti", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d ore", int(d.Hours()))
	}
	return fmt.Sprintf("%d giorni", int(d.Hours()/24))
}

// fotoConCopiaLocale sono le Foto con la voce gerbillo, in ordine di pid. Legge solo i YAML
// in cui compare la parola gerbillo: sono pochi, e il copiatore passa ogni minuto.
func (r *redazione) fotoConCopiaLocale(store storeOriginali) ([]fotoLocale, error) {
	st, _, err := r.strati()
	if err != nil {
		return nil, err
	}
	file, err := filepath.Glob(filepath.Join(r.contenuti, "importazione", "foto", "*.yaml"))
	if err != nil {
		return nil, err
	}
	var out []fotoLocale
	for _, p := range file {
		pid := strings.TrimSuffix(filepath.Base(p), ".yaml")
		imp, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		arr, err := os.ReadFile(filepath.Join(r.contenuti, "arricchimento", fileFoto(pid)))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if !bytes.Contains(imp, []byte(storeGerbillo)) && !bytes.Contains(arr, []byte(storeGerbillo)) {
			continue
		}
		f, err := st.importata(p)
		if err != nil {
			return nil, err
		}
		if err := st.arricchisci(f); err != nil {
			return nil, err
		}
		i := slices.IndexFunc(f.Original, func(v voceOriginale) bool { return v.Store == storeGerbillo })
		if i < 0 {
			continue
		}
		fl := fotoLocale{Pid: f.Pid, Voci: f.Original, Locale: f.Original[i], rel: fileOriginal(pid, arr)}
		for _, nome := range storiRemoti {
			if slices.ContainsFunc(f.Original, func(v voceOriginale) bool { return v.Store == nome }) {
				fl.Remote = append(fl.Remote, nome)
			}
		}
		if fi, err := os.Stat(filepath.Join(store.radici[storeGerbillo], filepath.FromSlash(fl.Locale.Path))); err == nil {
			fl.Byte, fl.Dal = fi.Size(), fi.ModTime()
		}
		out = append(out, fl)
	}
	slices.SortFunc(out, func(a, b fotoLocale) int { return cmpPid(a.Pid, b.Pid) })
	return out, nil
}

// fileOriginal è il YAML che ha il campo original: arricchimento/foto/<pid>.yaml se lo ha
// (arr è il suo contenuto), altrimenti quello dell'Importazione.
func fileOriginal(pid string, arr []byte) string {
	var m map[string]any
	if yaml.Unmarshal(arr, &m) == nil {
		if _, ok := m["original"]; ok {
			return filepath.Join("arricchimento", fileFoto(pid))
		}
	}
	return filepath.Join("importazione", fileFoto(pid))
}

// cambiaVoci riscrive original nel YAML rel con quello che cambia ricava dalle voci attuali.
// Nessun cambiamento vuol dire nessun file da scrivere.
func (r *redazione) cambiaVoci(rel string, cambia func([]voceOriginale) []voceOriginale) (fileNuovo, error) {
	vecchio, err := os.ReadFile(filepath.Join(r.contenuti, rel))
	if err != nil {
		return fileNuovo{}, err
	}
	var y map[string]any
	if err := yaml.Unmarshal(vecchio, &y); err != nil {
		return fileNuovo{}, fmt.Errorf("%s: %w", rel, err)
	}
	var f struct{ Original []voceOriginale }
	if err := yaml.Unmarshal(vecchio, &f); err != nil {
		return fileNuovo{}, fmt.Errorf("%s: %w", rel, err)
	}
	voci := cambia(slices.Clone(f.Original))
	if slices.Equal(voci, f.Original) {
		return fileNuovo{rel: rel}, nil
	}
	lista := make([]map[string]string, len(voci))
	for i, v := range voci {
		lista[i] = map[string]string{"store": v.Store, "path": v.Path, "sha256": v.Sha256}
	}
	y["original"] = lista
	nuovo, err := yaml.Marshal(y)
	if err != nil {
		return fileNuovo{}, err
	}
	return fileNuovo{rel: rel, vecchio: vecchio, nuovo: nuovo}, nil
}

// aggiungiVoce mette v in fondo a original di pid, con un commit di gerbillo.
func (r *redazione) aggiungiVoce(pid string, v voceOriginale) error {
	r.salvataggio.Lock()
	defer r.salvataggio.Unlock()
	arr, err := os.ReadFile(filepath.Join(r.contenuti, "arricchimento", fileFoto(pid)))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := r.cambiaVoci(fileOriginal(pid, arr), func(voci []voceOriginale) []voceOriginale {
		if slices.ContainsFunc(voci, func(x voceOriginale) bool { return x.Store == v.Store }) {
			return voci
		}
		return append(voci, v)
	})
	if err != nil || f.nuovo == nil {
		return err
	}
	msg := fmt.Sprintf("foto %s: copia dell'Originale su %s\n\nCopia confermata dallo store (#186).", pid, v.Store)
	return r.scriviERegistra([]fileNuovo{f}, f.rel, msg, "")
}
