//go:build migrazione

package main

// Comando importa: l'Importazione di massa da Coppermine → YAML (G1, #9). Ogni esecuzione
// rigenera da zero importazione/foto/<pid>.yaml e importazione/anomalie.md nel Repository dei
// contenuti e ne fa un commit locale (ADR 0004, 0009). Con -indice il rapporto comprende la
// Mappatura degli album, con gli album da fare e quelli ambigui (#38). È codice di Migrazione:
// esiste solo con -tags migrazione (ADR 0020, #132). Il lettore di Coppermine sta in importa.go.

import (
	"bytes"
	"cmp"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/go-sql-driver/mysql"
	"gopkg.in/yaml.v3"
)

func init() { comandi["importa"] = importa }

func importa(args []string) error {
	fs := flag.NewFlagSet("importa", flag.ExitOnError)
	conf := fs.String("config", "gerbillo.toml", "file di configurazione TOML")
	indice := fs.String("indice", "", "Indice delle Entità (JSON), per il rapporto sulla Mappatura")
	arr := fs.String("arricchimento", "", "cartella sovrapposta al Livello di arricchimento (anteprima: testdata/arricchimento)")
	pVoc := fs.String("vocabolario", "", "vocabolario controllato (dati/vocabolario.yaml): rifiuta le categories che non conosce")
	fs.Parse(args)
	var c configImporta
	c.MySQL.Socket = "/var/run/mysqld/mysqld.sock"
	c.MySQL.DBGallery, c.MySQL.DBForum = "progettodighe_it_gallery", "progettodighe_it_forum"
	if _, err := toml.DecodeFile(*conf, &c); err != nil {
		return err
	}
	if c.Contenuti == "" {
		return errors.New("contenuti mancante nella configurazione")
	}
	liv := nuovoLivello(c.Contenuti, *arr)
	var manuali fileMappature
	if err := liv.leggi("mappature.yaml", &manuali); err != nil {
		return err
	}
	if *pVoc != "" {
		voc, err := leggiVocabolario(*pVoc)
		if err != nil {
			return err
		}
		if fuori := fuoriVocabolario(manuali, voc); len(fuori) > 0 {
			return fmt.Errorf("categories fuori dal vocabolario in mappature.yaml:\n%s", strings.Join(fuori, "\n"))
		}
	}
	unite, err := leggiEntita(c.Contenuti, *indice, liv)
	if err != nil {
		return err
	}
	idx := unite.idx
	sock := c.MySQL.Socket
	if c.SSH.Host != "" {
		locale, chiudi, err := tunnel(c.SSH.Host, sock)
		if err != nil {
			return err
		}
		defer chiudi()
		sock = locale
	}
	cfg := mysql.NewConfig()
	cfg.User, cfg.Passwd, cfg.Net, cfg.Addr = c.MySQL.Utente, c.MySQL.Password, "unix", sock
	if c.MySQL.Indirizzo != "" {
		cfg.Net, cfg.Addr = "tcp", c.MySQL.Indirizzo
	}
	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		return err
	}
	defer db.Close()
	righe, err := leggiCoppermine(db, c.MySQL.DBGallery, c.MySQL.DBForum)
	if err != nil {
		return err
	}
	foto, rap := converti(righe)
	if rap.alias, err = leggiAlias(liv); err != nil {
		return err
	}
	if idx != nil {
		_, rap.mappature = mappature(righe.album, idx, manuali)
	}
	decisioni, err := leggiRiservati(liv, righe.album)
	if err != nil {
		return err
	}
	rap.senzaDecisione = senzaDecisione(righe, decisioni)
	if err := scrivi(c.Contenuti, foto, rap); err != nil {
		return err
	}
	b, err := yaml.Marshal(righe.album)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(c.Contenuti, "importazione", "album.yaml"), b, 0o644); err != nil {
		return err
	}
	if len(foto) != len(righe.foto) {
		return fmt.Errorf("gate: %d YAML per %d righe", len(foto), len(righe.foto))
	}
	fmt.Printf("importate %d foto: %d scritte, %d sparite, %d non decodificate, %d mojibake\n",
		len(foto), rap.scritte, len(rap.spariti), len(rap.nonDecodificati), len(rap.mojibake))
	if m := rap.mappature; m != nil {
		t := m.totale()
		fmt.Printf("album: %d, abbinati in automatico %.1f%% (foto %.1f%%), da collegare %d (foto %d)\n",
			t.album, perc(t.autoAlbum, t.album), perc(t.autoFoto, t.foto), t.faAlbum+t.ambAlbum, m.interni[daCollegare])
	}
	return registra(c.Contenuti, "importazione", fmt.Sprintf("importazione: %d foto, %d scritte, %d sparite", rap.totale, rap.scritte, len(rap.spariti)), "")
}

// scrivi riscrive solo i YAML cambiati e toglie quelli delle Foto sparite.
func scrivi(dir string, foto []fotoYAML, rap *rapporto) error {
	cart := filepath.Join(dir, "importazione", "foto")
	if err := os.MkdirAll(cart, 0o755); err != nil {
		return err
	}
	presenti := map[string]bool{}
	for _, f := range foto {
		presenti[nomeFoto(f.pid)] = true
	}
	voci, err := os.ReadDir(cart)
	if err != nil {
		return err
	}
	esistenti, sparirebbero := 0, 0
	for _, v := range voci {
		if strings.HasSuffix(v.Name(), ".yaml") {
			esistenti++
			if !presenti[v.Name()] {
				sparirebbero++
			}
		}
	}
	// Un dump vuoto o tagliato toglierebbe le Foto: ci si ferma prima di scrivere.
	if len(foto) == 0 || sparirebbero > max(10, esistenti/100) {
		return fmt.Errorf("importazione fermata: %d Foto nel dump, ne sparirebbero %d su %d. Se è giusto, togli a mano i YAML in %s", len(foto), sparirebbero, esistenti, cart)
	}
	for _, f := range foto {
		p := filepath.Join(cart, nomeFoto(f.pid))
		if vecchio, err := os.ReadFile(p); err == nil && bytes.Equal(vecchio, f.file) {
			continue
		}
		if err := os.WriteFile(p, f.file, 0o644); err != nil {
			return err
		}
		rap.scritte++
	}
	for _, v := range voci {
		if presenti[v.Name()] || !strings.HasSuffix(v.Name(), ".yaml") {
			continue
		}
		if pid, err := strconv.Atoi(strings.TrimSuffix(v.Name(), ".yaml")); err == nil {
			rap.spariti = append(rap.spariti, pid)
		}
		if err := os.Remove(filepath.Join(cart, v.Name())); err != nil {
			return err
		}
	}
	slices.Sort(rap.spariti)
	return os.WriteFile(filepath.Join(dir, "importazione", "anomalie.md"), rap.markdown(), 0o644)
}

// markdown non contiene date né altro che cambi da solo: il diff mostra solo i cambiamenti.
func (r *rapporto) markdown() []byte {
	var b bytes.Buffer
	p := func(f string, a ...any) { fmt.Fprintf(&b, f, a...) }
	elenco := func(v []string) {
		for _, s := range v {
			p("- %s\n", s)
		}
	}
	p("# Anomalie dell'Importazione\n\nFoto importate: %d.\n\n## Formato\n\n", r.totale)
	for _, f := range []formato{formatoImmagine, formatoPDF, formatoAltro} {
		p("- %s: %d\n", f, r.formati[f])
	}
	p("\nFoto `altro` (pid, file): %d.\n\n", len(r.altro))
	elenco(r.altro)
	p("\n## Encoding\n\nFoto con campi decodificati in cp1252: %d.\n\n", len(r.cp1252))
	if len(r.cp1252) > 0 {
		p("%s\n", unisci(r.cp1252))
	}
	p("\nCampi non decodificabili (pid, campo): %d.\n\n", len(r.nonDecodificati))
	elenco(r.nonDecodificati)
	p("\nCampi con sequenze `Ã`, `Â`, `â€` dopo la decodifica (pid, campo): %d.\n\n", len(r.mojibake))
	elenco(r.mojibake)
	n := 0
	for _, c := range r.cancellati {
		n += c
	}
	p("\n## Contributore\n\nFoto senza Contributore risolto: %d.\n\n- ospiti (owner_id 0 e 1): %d\n- utenti cancellati dal forum: %d\n\n",
		r.ospiti+n, r.ospiti, n)
	ids := make([]int, 0, len(r.cancellati))
	for id := range r.cancellati {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	if len(ids) > 0 {
		p("| owner_id | Foto |\n|---:|---:|\n")
		for _, id := range ids {
			p("| %d | %d |\n", id, r.cancellati[id])
		}
		p("\n")
	}
	p("## Autore\n\nFoto senza Autore (`user1` vuoto): %d.\n\n", r.senzaAutore)
	// Elenco per scrivere a mano arricchimento/autori.yaml (#19): i valori con alias sono segnati.
	valori := make([]string, 0, len(r.autori))
	coperti := 0
	for v := range r.autori {
		valori = append(valori, v)
		if _, ok := r.alias[v]; ok {
			coperti++
		}
	}
	slices.SortFunc(valori, func(a, b string) int {
		return cmp.Or(r.autori[b]-r.autori[a], strings.Compare(a, b))
	})
	p("Valori distinti di `user1`: %d, di cui %d con alias in `arricchimento/autori.yaml`.\n\n", len(valori), coperti)
	if len(valori) > 0 {
		p("| Autore | Foto | Alias |\n|---|---:|---|\n")
		for _, v := range valori {
			a := ""
			if x, ok := r.alias[v]; ok {
				a = "→ " + strings.Join(x, ", ")
				if len(x) == 0 {
					a = "scartato"
				}
			}
			p("| %s | %d | %s |\n", cella(v), r.autori[v], cella(a))
		}
		p("\n")
	}
	p("## Datazione\n\nFoto con Datazione dall'EXIF: %d. Senza Datazione, con `user3` mostrato come testo: %d. Senza nessuna delle due: %d. Candidate, con la Datazione da `user3`: sotto.\n\n",
		r.datazioneExif, r.soloUser3, r.senzaData)
	p("EXIF senza una data valida, scartati (pid, valore): %d.\n\n", len(r.exifScartati))
	elenco(r.exifScartati)
	if len(r.exifScartati) > 0 {
		p("\n")
	}
	p("### Datazione da user3\n\nFoto candidate (#39): senza EXIF con `user3` più di un anno prima del caricamento (storiche) ")
	p("e con l'EXIF più di un anno dopo `user3` (scansioni). Per queste la Datazione viene da `user3`.\n\n")
	p("| Tipo | giorno | mese | anno | decennio | intervallo | incerto | residui |\n|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, t := range []string{candStorica, candScansione} {
		c := r.candidate[t]
		p("| %s | %d | %d | %d | %d | %d | %d | %d |\n", t, c[precGiorno], c[precMese], c[precAnno], c[precDecennio], c[precIntervallo], c[precIncerto], c["residui"])
	}
	p("\nResidui, da sistemare a mano in `arricchimento/foto/<pid>.yaml` con `datazione:`: %d.\n\n", len(r.residui))
	if len(r.residui) > 0 {
		p("| pid | user3 | EXIF | Caricata |\n|---:|---|---|---|\n%s\n\n", strings.Join(r.residui, "\n"))
	}
	p("Scansioni da controllare: %d.\n\n", len(r.scansioni))
	if len(r.scansioni) > 0 {
		p("| pid | user3 | EXIF | Caricata | Datazione |\n|---:|---|---|---|---|\n%s\n\n", strings.Join(r.scansioni, "\n"))
	}
	p("## Riservate\n\nFoto in album non pubblici di Coppermine, con `riservata: true` e fuori dalla Gallery pubblica: %d.\n\n", r.riservate)
	p("Album riservati senza decisione in `arricchimento/riservati.yaml` (`pubblica` o `cancella`): %d.\n\n", len(r.senzaDecisione))
	if len(r.senzaDecisione) > 0 {
		p("| aid | Album | Visibilità | Proprietario | Foto |\n|---:|---|---|---|---:|\n%s\n\n", strings.Join(r.senzaDecisione, "\n"))
	}
	p("## Spariti\n\nYAML spariti rispetto all'Importazione precedente: %d.\n", len(r.spariti))
	if len(r.spariti) > 0 {
		p("\n%s\n", unisci(r.spariti))
	}
	if r.mappature != nil {
		p("\n")
		b.Write(r.mappature.markdown())
	}
	return b.Bytes()
}

// senzaDecisione elenca gli album riservati senza riga in riservati.yaml, con proprietario
// e numero di Foto: sono quelli da decidere in chat sui provini (#35).
func senzaDecisione(d *datiCoppermine, decisioni map[int]string) []string {
	var righe []string
	for _, aid := range chiaviOrdinate(d.riservati) {
		if decisioni[aid] != "" {
			continue
		}
		a, vis := d.album.Album[aid], d.riservati[aid]
		// Il proprietario è nella visibility (10000 + user_id) o nella categoria degli album personali.
		chi := "—"
		if id := max(vis, a.Categoria) - cidPersonali; id > 0 {
			chi = fmt.Sprintf("%d %s", id, d.utenti[id])
		}
		var v string
		switch {
		case vis >= cidPersonali:
			v = "solo il proprietario"
		case vis == 2:
			v = "utenti registrati"
		case vis == 102:
			v = "amministratori"
		default:
			v = fmt.Sprintf("gruppo %d", vis)
		}
		righe = append(righe, fmt.Sprintf("| %d | %s | %s | %s | %d |", aid, cella(a.Title), v, cella(strings.TrimSpace(chi)), a.Foto))
	}
	return righe
}

func unisci(v []int) string {
	s := make([]string, len(v))
	for i, n := range v {
		s[i] = strconv.Itoa(n)
	}
	return strings.Join(s, ", ")
}
