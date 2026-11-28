package main

import (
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
	svuota(t, "GERBILLO_CONTENUTI", "GERBILLO_DIST", "GERBILLO_INDICE", "GERBILLO_STORE_COPPERMINE", "GERBILLO_VARIANTI",
		"GERBILLO_URL", "GERBILLO_BRIDGE", "GERBILLO_FORUM_COOKIE", "GERBILLO_SEME", "GERBILLO_DIST_MODIFICHE", "GERBILLO_REDAZIONE")
	serve := func([]string) error { _, err := leggiConfigServe(); return err }
	for _, c := range []struct {
		nome   string
		cmd    func([]string) error
		prima  func()
		attese []string
	}{
		{"build", build, nil, []string{"GERBILLO_CONTENUTI", "GERBILLO_DIST", "GERBILLO_INDICE"}},
		{"varianti", generaVarianti, nil, []string{"GERBILLO_CONTENUTI", "GERBILLO_STORE_COPPERMINE", "GERBILLO_VARIANTI"}},
		{"serve", serve, nil, []string{"GERBILLO_DIST", "GERBILLO_URL"}},
		{"serve col bridge", serve, func() { t.Setenv("GERBILLO_BRIDGE", "http://127.0.0.1/") }, []string{"GERBILLO_FORUM_COOKIE"}},
		{"serve col seme", serve, func() { t.Setenv("GERBILLO_SEME", "/seme") }, []string{"GERBILLO_CONTENUTI", "GERBILLO_DIST_MODIFICHE", "GERBILLO_REDAZIONE"}},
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
