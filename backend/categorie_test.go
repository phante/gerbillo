package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// #73: una Foto tecnica/turbine/pelton sta nelle pagine dei tre livelli, con i titoli del
// vocabolario; nessuna pagina per una Categoria senza Foto; la Foto porta alle sue Categorie.
func TestVistaCategorie(t *testing.T) {
	dir, indice := contenutiProva(t)
	os.WriteFile(filepath.Join(dir, "arricchimento", "foto", "5.yaml"), []byte("categories: [tecnica/turbine/pelton]\n"), 0o644)
	dist := filepath.Join(dir, "dist")
	cb := configBuild{contenuti: dir, indice: indice, dist: dist, o: opzioniBuild{base: "/g/"},
		etichette: map[string]string{"tecnica/turbine/pelton": "turbina Pelton", "documenti": "documenti"}}
	if err := eseguiBuild(cb); err != nil {
		t.Fatal(err)
	}
	leggi := func(p string) string {
		b, err := os.ReadFile(filepath.Join(dist, p))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for p, titolo := range map[string]string{"categorie/tecnica/index.html": "tecnica", "categorie/tecnica/turbine/index.html": "turbine",
		"categorie/tecnica/turbine/pelton/index.html": "turbina Pelton"} {
		if b := leggi(p); !strings.Contains(b, `href="/g/f/5/"`) || !strings.Contains(b, "<title>"+titolo) {
			t.Errorf("%s: senza la Foto 5 o senza il titolo %q", p, titolo)
		}
	}
	if _, err := os.Stat(filepath.Join(dist, "categorie", "documenti")); err == nil {
		t.Error("pagina per una Categoria senza Foto")
	}
	if b := leggi("f/5/index.html"); !strings.Contains(b, `href="/g/categorie/tecnica/turbine/pelton/"`) || !strings.Contains(b, ">turbina Pelton</a>") {
		t.Error("la pagina della Foto non porta alla sua Categoria")
	}
	if b := leggi("index.html"); !strings.Contains(b, `href="/g/categorie/"`) || !strings.Contains(b, "Per categoria") {
		t.Error("home senza «Per categoria»")
	}
	if !strings.Contains(leggi("categorie/index.html"), `href="/g/categorie/tecnica/"`) {
		t.Error("/categorie/ senza tecnica")
	}
	if slugValido("categorie/pelton") {
		t.Error("un'Entità con sezione categorie")
	}
}
