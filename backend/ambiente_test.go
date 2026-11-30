package main

import (
	"os"
	"strings"
	"testing"
)

// svuota toglie le variabili GERBILLO_* che un comando legge, per il solo test.
func svuota(t *testing.T, nomi ...string) {
	for _, n := range nomi {
		t.Setenv(n, "")
	}
}

// #131: un comando a cui manca una variabile obbligatoria si ferma e la nomina.
func TestVariabiliMancanti(t *testing.T) {
	svuota(t, "GERBILLO_CONTENTS", "GERBILLO_DIST", "GERBILLO_INDEX", "GERBILLO_STORE_COPPERMINE", "GERBILLO_VARIANTS",
		"GERBILLO_URL", "GERBILLO_BRIDGE", "GERBILLO_FORUM_COOKIE", "GERBILLO_SEED", "GERBILLO_DIST_EDITS", "GERBILLO_EDITORIAL_INDEX", "GERBILLO_STORE_GERBILLO")
	serve := func([]string) error { _, err := leggiConfigServe(); return err }
	for _, c := range []struct {
		nome   string
		cmd    func([]string) error
		prima  func()
		attese []string
	}{
		{"build", build, nil, []string{"GERBILLO_CONTENTS", "GERBILLO_DIST", "GERBILLO_INDEX"}},
		{"varianti", generaVarianti, nil, []string{"GERBILLO_CONTENTS", "GERBILLO_STORE_COPPERMINE", "GERBILLO_VARIANTS"}},
		{"serve", serve, nil, []string{"GERBILLO_DIST", "GERBILLO_URL"}},
		{"serve col bridge", serve, func() { t.Setenv("GERBILLO_BRIDGE", "http://127.0.0.1/") }, []string{"GERBILLO_FORUM_COOKIE"}},
		{"serve col seme", serve, func() { t.Setenv("GERBILLO_SEED", "/seme") }, []string{"GERBILLO_CONTENTS", "GERBILLO_DIST_EDITS", "GERBILLO_EDITORIAL_INDEX", "GERBILLO_STORE_GERBILLO"}},
	} {
		if c.prima != nil {
			c.prima()
		}
		err := c.cmd(nil)
		if err == nil {
			t.Errorf("%s senza ambiente riuscito", c.nome)
			continue
		}
		for _, n := range c.attese {
			if !strings.Contains(err.Error(), n) {
				t.Errorf("%s: %q non nomina %s", c.nome, err, n)
			}
		}
	}
}

// #175: un nome vecchio vale ancora, e vince sul nuovo, che può essere il default del Dockerfile.
func TestNomiVecchi(t *testing.T) {
	t.Setenv("GERBILLO_SEME", "/vecchio")
	t.Setenv("GERBILLO_SEED", "")
	os.Unsetenv("GERBILLO_SEED")
	t.Setenv("GERBILLO_CONTENUTI", "/vecchio")
	t.Setenv("GERBILLO_CONTENTS", "/nuovo")
	adottaNomiVecchi()
	if v := os.Getenv("GERBILLO_SEED"); v != "/vecchio" {
		t.Errorf("GERBILLO_SEED = %q", v)
	}
	if v := os.Getenv("GERBILLO_CONTENTS"); v != "/vecchio" {
		t.Errorf("GERBILLO_CONTENTS = %q", v)
	}
	if _, ok := os.LookupEnv("GERBILLO_SEME"); ok {
		t.Error("il nome vecchio resta nell'ambiente dei figli")
	}
}
