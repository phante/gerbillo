package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type coppermineFinta struct {
	pids []int
	foto []rigaFoto
	t    *testing.T
	dir  string
}

func (c *coppermineFinta) pid() ([]int, error) { return c.pids, nil }
func (c *coppermineFinta) dati() (*datiCoppermine, error) {
	d := &datiCoppermine{foto: c.foto, exif: map[int]string{}, utenti: map[int]string{}, riservati: map[int]int{}}
	b, _ := os.ReadFile(filepath.Join(c.dir, "importazione", "album.yaml"))
	if err := yaml.Unmarshal(b, &d.album); err != nil {
		c.t.Fatal(err)
	}
	return d, nil
}

// sincronizzazioneProva: Coppermine ha le Foto 1-10 dei contenuti di prova, approvate.
func sincronizzazioneProva(t *testing.T) (*sincronizzazione, *coppermineFinta, *int) {
	r := redazioneProva(t)
	builds := 0
	r.build = func() error { builds++; return nil }
	f := &coppermineFinta{pids: []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}, t: t, dir: r.contenuti}
	impronta := func(p string) (string, error) {
		if p == "userpics/1/a.jpg" && os.Getenv("FILE_CAMBIATO_PROVA") == "1" {
			return "y", nil
		}
		return "x", nil
	}
	s := &sincronizzazione{red: r, fonte: f, impronta: impronta}
	return s.carica(), f, &builds
}

func quantiCommit(t *testing.T, s *sincronizzazione) int { return quantiCommitDi(t, s.red) }

// #133: un giro senza cambiamenti non fa commit né build.
func TestSincronizzaSenzaCambiamenti(t *testing.T) {
	s, _, builds := sincronizzazioneProva(t)
	prima := quantiCommit(t, s)
	if esito, err := s.giro(); err != nil || esito != "" {
		t.Fatalf("esito %q, %v", esito, err)
	}
	if quantiCommit(t, s) != prima || *builds != 0 {
		t.Errorf("commit %d → %d, build %d", prima, quantiCommit(t, s), *builds)
	}
}

// Una Foto nuova entra con la voce original, senza Entità: è «Da sistemare».
func TestSincronizzaFotoNuova(t *testing.T) {
	s, f, _ := sincronizzazioneProva(t)
	f.pids = append(f.pids, 11)
	f.foto = []rigaFoto{{pid: 11, aid: 30, approved: "YES", ctime: 1764324000, filepath: []byte("userpics/3/"), filename: []byte("n.jpg")}}
	esito, err := s.giro()
	if err != nil || esito != "1 nuove" {
		t.Fatalf("esito %q, %v", esito, err)
	}
	b, err := os.ReadFile(filepath.Join(s.red.contenuti, "importazione", "foto", "11.yaml"))
	if err != nil || !strings.Contains(string(b), "path: userpics/3/n.jpg") || !strings.Contains(string(b), "sha256: x") {
		t.Fatalf("11.yaml: %v\n%s", err, b)
	}
	if !strings.Contains(gitLog(t, s.red.contenuti, "%an|%s"), "Sincronizzazione|sincronizzazione: 1 nuove") {
		t.Errorf("commit: %s", gitLog(t, s.red.contenuti, "%an|%s"))
	}
	c, err := leggiContenuti(s.red.contenuti, s.red.indice, nuovoLivello(s.red.contenuti, ""))
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(c.foto, func(x *fotoPubblicata) bool { return x.Pid == "11" })
	if i < 0 || len(c.foto[i].Slug) != 0 || len(c.foto[i].Categories) != 0 {
		t.Errorf("Foto 11 pubblicata: %+v", c.foto)
	}
}

// Una Foto tolta da Coppermine resta pubblicata, con il segno; tolto il segno, non torna.
func TestSincronizzaFotoTolta(t *testing.T) {
	s, f, _ := sincronizzazioneProva(t)
	f.pids = slices.DeleteFunc(f.pids, func(p int) bool { return p == 5 })
	if esito, err := s.giro(); err != nil || esito != "1 tolta-da-coppermine" {
		t.Fatalf("esito %q, %v", esito, err)
	}
	pub, _, _, err := s.red.fotoDaModificare("5")
	if err != nil || !slices.Contains(pub.Tags, tagToltaDaCoppermine) {
		t.Fatalf("Foto 5: %+v, %v", pub, err)
	}
	os.WriteFile(filepath.Join(s.red.contenuti, "arricchimento", "foto", "5.yaml"), []byte("tags: []\n"), 0o644)
	if esito, _ := s.giro(); esito != "" {
		t.Errorf("il segno tolto torna: %q", esito)
	}
}

// Un file cambiato in albums/ porta la Foto in «Da sistemare» con il segno, senza toccare la voce.
func TestSincronizzaFileCambiato(t *testing.T) {
	t.Setenv("FILE_CAMBIATO_PROVA", "1")
	s, _, _ := sincronizzazioneProva(t)
	if esito, err := s.giro(); err != nil || esito != "1 file-cambiato" {
		t.Fatalf("esito %q, %v", esito, err)
	}
	pub, _, _, _ := s.red.fotoDaModificare("1")
	if !slices.Contains(pub.Tags, tagFileCambiato) || pub.Original[0].Sha256 != "x" {
		t.Errorf("Foto 1: tag %v, voce %+v", pub.Tags, pub.Original)
	}
}

// Con il dump di testdata in un MySQL vero (la CI lo carica prima: GERBILLO_TEST_MYSQL_ADDR) e
// l'Importazione dei dati di prova (prova/, scripts/anteprima-gallery.sh): una Foto che manca ai contenuti torna come Foto nuova.
func TestSincronizzaDump(t *testing.T) {
	addr := os.Getenv("GERBILLO_TEST_MYSQL_ADDR")
	if addr == "" {
		t.Skip("senza GERBILLO_TEST_MYSQL_ADDR")
	}
	dir := t.TempDir()
	if err := os.CopyFS(filepath.Join(dir, "importazione"), os.DirFS(filepath.Join("..", "prova", "contents", "importazione"))); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(dir, "arricchimento"), 0o755)
	if err := registra(dir, ".", "contenuti dai dati di prova", ""); err != nil {
		t.Fatal(err)
	}
	const tolta = "10025"
	if err := os.Remove(filepath.Join(dir, "importazione", "foto", tolta+".yaml")); err != nil {
		t.Fatal(err)
	}
	r := &redazione{contenuti: dir, build: func() error { return nil }}
	impronte, err := nuovaImpronta(storeOriginali{}, filepath.Join("..", "testdata", "impronte.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	s := (&sincronizzazione{red: r, impronta: impronte, fonte: fonteMySQL{configMySQL{utente: "gerbillo_ro", password: "gerbillo",
		indirizzo: addr, dbGallery: "progettodighe_it_gallery", dbForum: "progettodighe_it_forum"}}}).carica()
	esito, err := s.giro()
	if err != nil || !strings.HasPrefix(esito, "1 nuove") {
		t.Fatalf("esito %q, %v", esito, err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "importazione", "foto", tolta+".yaml"))
	if err != nil || !strings.Contains(string(b), "store: coppermine") || !strings.Contains(string(b), "id: forum:") {
		t.Errorf("%s.yaml: %v\n%s", tolta, err, b)
	}
}
