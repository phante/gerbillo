package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// conConfig imposta GERBILLO_DATA e le chiavi per il solo test.
func conConfig(t *testing.T, d string, kv map[string]string) {
	t.Helper()
	vd, vc := dati, cfg
	t.Cleanup(func() { dati, cfg = vd, vc })
	dati, cfg = d, map[string]string{}
	for k, v := range kv {
		cfg[k] = v
	}
}

// scriviConfig scrive i due file di config/ in d e li carica.
func scriviConfig(t *testing.T, d, config, segreti string, permessi os.FileMode) error {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(d, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, fileConfig), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	if segreti != "" {
		if err := os.WriteFile(filepath.Join(d, fileSegreti), []byte(segreti), permessi); err != nil {
			t.Fatal(err)
		}
	}
	conConfig(t, "", nil)
	t.Setenv("GERBILLO_DATA", d)
	return caricaConfig()
}

// ADR 0028: le chiavi annidate si appiattiscono, i segreti stanno solo in secrets.yaml (0600) e
// una chiave sconosciuta ferma l'avvio.
func TestCaricaConfig(t *testing.T) {
	d := t.TempDir()
	conf := "url: https://dev/\nsmtp:\n  host: mail\n  port: 587\nstores:\n  s3:\n    bucket: b\n"
	if err := scriviConfig(t, d, conf, "smtp:\n  password: pw\n", 0o600); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"url": "https://dev/", "smtp.host": "mail", "smtp.port": "587",
		"stores.s3.bucket": "b", "smtp.password": "pw"} {
		if cfg[k] != v {
			t.Errorf("%s = %q, voglio %q", k, cfg[k], v)
		}
	}
	if dati != d {
		t.Errorf("dati = %q", dati)
	}
	for _, c := range []struct{ nome, conf, segreti, atteso string }{
		{"sconosciuta", "urll: x\n", "", `chiave sconosciuta "urll"`},
		{"segreto fuori posto", "smtp:\n  password: pw\n", "", `"smtp.password" è un segreto`},
		{"non segreto nei segreti", "", "url: x\n", `"url" non è un segreto`},
		{"lista", "url: [a, b]\n", "", "lista"},
	} {
		err := scriviConfig(t, t.TempDir(), c.conf, c.segreti, 0o600)
		if err == nil || !strings.Contains(err.Error(), c.atteso) {
			t.Errorf("%s: %v, voglio %q", c.nome, err, c.atteso)
		}
	}
	if err := scriviConfig(t, t.TempDir(), "", "smtp:\n  password: pw\n", 0o644); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Errorf("secrets.yaml leggibile da tutti: %v", err)
	}
	if err := scriviConfig(t, t.TempDir(), "", "", 0); err != nil {
		t.Errorf("senza secrets.yaml: %v", err)
	}
}

// Un comando a cui manca una chiave obbligatoria, o GERBILLO_DATA, si ferma e la nomina.
func TestConfigMancante(t *testing.T) {
	serve := func([]string) error { _, err := leggiConfigServe(); return err }
	for _, c := range []struct {
		nome   string
		dati   string
		kv     map[string]string
		cmd    func([]string) error
		attese []string
	}{
		{"build", "", nil, build, []string{"GERBILLO_DATA"}},
		{"varianti", t.TempDir(), nil, generaVarianti, []string{"stores.coppermine"}},
		{"serve", "", nil, serve, []string{"GERBILLO_DATA", "url"}},
		{"serve col bridge", t.TempDir(), map[string]string{"bridge": "http://127.0.0.1/"}, serve, []string{"forum_cookie"}},
	} {
		conConfig(t, c.dati, c.kv)
		err := c.cmd(nil)
		if err == nil {
			t.Errorf("%s senza configurazione riuscito", c.nome)
			continue
		}
		for _, n := range c.attese {
			if !strings.Contains(err.Error(), n) {
				t.Errorf("%s: %q non nomina %s", c.nome, err, n)
			}
		}
	}
}

// config.esempio/ elenca tutte le chiavi, ognuna nel suo file: chi configura un'istanza non ne
// cerca una nel codice.
func TestConfigEsempio(t *testing.T) {
	trovate := map[string]bool{}
	for _, f := range []struct {
		nome    string
		segreti bool
	}{{"gerbillo.yaml", false}, {"secrets.yaml", true}} {
		b, err := os.ReadFile(filepath.Join("..", "config.esempio", f.nome))
		if err != nil {
			t.Fatal(err)
		}
		// Anche le chiavi commentate: sono quelle con un default.
		var m map[string]any
		testo := regexp.MustCompile(`(?m)^(\s*)# ([a-z_]+: )`).ReplaceAllString(string(b), "$1$2")
		if err := yaml.Unmarshal([]byte(testo), &m); err != nil {
			t.Fatalf("%s: %v", f.nome, err)
		}
		piatte := map[string]string{}
		if err := appiattisci("", m, piatte); err != nil {
			t.Fatal(err)
		}
		for k := range piatte {
			if segreto, ok := chiaviConfig[k]; !ok || segreto != f.segreti {
				t.Errorf("%s: %q fuori posto o sconosciuta", f.nome, k)
			}
			trovate[k] = true
		}
	}
	for k := range chiaviConfig {
		if !trovate[k] {
			t.Errorf("config.esempio/ senza %q", k)
		}
	}
}

// La configurazione di dev (server/gerbillo-dev.yaml) è valida: un errore lì ferma l'anteprima.
func TestConfigDev(t *testing.T) {
	conConfig(t, "", nil)
	if err := leggiFileConfig(filepath.Join("..", "server", "gerbillo-dev.yaml"), false); err != nil {
		t.Fatal(err)
	}
	if cfg["telegram.chat_id"] != "21449581" || cfg["banner"] != "{version}" {
		t.Errorf("cfg %v", cfg)
	}
}
