//go:build migrazione

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestSenzaDecisione(t *testing.T) {
	d := &datiCoppermine{
		riservati: map[int]int{390: 102, 959: 12196, 603: 2},
		utenti:    map[int]string{2196: "proprietario"},
		album: albumCoppermine{Album: map[int]albumYAML{
			390: {16, 31, "Album A"}, 959: {12196, 367, "Album B"}, 603: {6, 17, "Album C"},
		}},
	}
	righe := senzaDecisione(d, map[int]string{603: pubblicaAlbum})
	atteso := []string{
		"| 390 | Album A | amministratori | — | 31 |",
		"| 959 | Album B | solo il proprietario | 2196 proprietario | 367 |",
	}
	if !slices.Equal(righe, atteso) {
		t.Errorf("%q", righe)
	}
}

func TestScrivi(t *testing.T) {
	dir := t.TempDir()
	cart := filepath.Join(dir, "importazione", "foto")
	os.MkdirAll(cart, 0o755)
	os.WriteFile(filepath.Join(cart, "1.yaml"), []byte("pid: 1\n"), 0o644)
	os.WriteFile(filepath.Join(cart, "7.yaml"), []byte("pid: 7\n"), 0o644)
	rap := &rapporto{formati: map[formato]int{}, cancellati: map[int]int{},
		autori: map[string]int{"Mario Rossi": 3, "Rossi M.": 1, "-": 1, "A | B": 1},
		alias:  aliasAutori{"-": {}, "Rossi M.": {"Mario Rossi"}}}
	rap.mappature = &rapportoMappature{radici: map[int]*contoRadice{}, interni: map[string]int{daCollegare: 5},
		daFare: []voceRapporto{{aid: 21, foto: 5, percorso: "Dighe - Dams / Sconosciuta"}}}
	// Un dump vuoto, o che ne toglierebbe troppe, si ferma senza toccare niente (#93).
	if err := scrivi(dir, nil, rap); err == nil {
		t.Error("Importazione vuota accettata")
	}
	for i := 100; i < 111; i++ {
		os.WriteFile(filepath.Join(cart, strconv.Itoa(i)+".yaml"), []byte("x\n"), 0o644)
	}
	foto := []fotoYAML{{1, []byte("pid: 1\n")}, {2, []byte("pid: 2\n")}}
	if err := scrivi(dir, foto, rap); err == nil || !esiste(filepath.Join(cart, "100.yaml")) {
		t.Errorf("13 Foto, ne sparirebbero 12: %v", err)
	}
	for i := 100; i < 111; i++ {
		os.Remove(filepath.Join(cart, strconv.Itoa(i)+".yaml"))
	}
	if err := scrivi(dir, foto, rap); err != nil {
		t.Fatal(err)
	}
	if rap.scritte != 1 || len(rap.spariti) != 1 || rap.spariti[0] != 7 {
		t.Errorf("scritte %d, spariti %v", rap.scritte, rap.spariti)
	}
	if _, err := os.Stat(filepath.Join(cart, "7.yaml")); !os.IsNotExist(err) {
		t.Error("7.yaml non rimosso")
	}
	md, err := os.ReadFile(filepath.Join(dir, "importazione", "anomalie.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{
		"Valori distinti di `user1`: 4, di cui 2 con alias",
		"| Mario Rossi | 3 |  |\n| - | 1 | scartato |\n| A \\| B | 1 |  |\n| Rossi M. | 1 | → Mario Rossi |",
		"## Mappature", "- da-collegare: 5", "- 21 (5 foto) Dighe - Dams / Sconosciuta",
	} {
		if !strings.Contains(string(md), r) {
			t.Errorf("anomalie.md senza %q:\n%s", r, md)
		}
	}
}

// #131: importa senza ambiente nomina contenuti, utenza MySQL e socket o indirizzo.
func TestImportaVariabiliMancanti(t *testing.T) {
	svuota(t, "GERBILLO_CONTENUTI", "GERBILLO_MYSQL_USER", "GERBILLO_MYSQL_PASSWORD", "GERBILLO_MYSQL_SOCKET", "GERBILLO_MYSQL_ADDR")
	err := importa(nil)
	for _, n := range []string{"GERBILLO_CONTENUTI", "GERBILLO_MYSQL_USER", "GERBILLO_MYSQL_PASSWORD", "GERBILLO_MYSQL_SOCKET o GERBILLO_MYSQL_ADDR"} {
		if err == nil || !strings.Contains(err.Error(), n) {
			t.Errorf("errore %v senza %s", err, n)
		}
	}
}
