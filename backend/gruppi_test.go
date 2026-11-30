package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// gruppiProva è testdata/config/groups.yaml, che replica ADR 0016.
func gruppiProva(t *testing.T) gruppiUtenti {
	t.Helper()
	g, err := leggiGruppi(filepath.Join("..", "testdata", "config", "groups.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// #140: i Permessi di ogni gruppo di ADR 0016, dai group_id di phpBB.
func TestPermessiDeiGruppi(t *testing.T) {
	g := gruppiProva(t)
	for _, c := range []struct {
		nome     string
		forum    []int
		permessi []string
	}{
		{"nuovo utente, con la coda", []int{2, 7}, []string{permessoUpload}},
		{"Gallery unlimited, senza coda sulle proprie Foto", []int{2, 8}, []string{permessoUpload, permessoUploadUnmoderated}},
		{"moderatore", []int{2, 4}, []string{permessoUpload, permessoModerate}},
		{"admin", []int{2, 5}, []string{permessoUpload, permessoModerate, permessoAdmin}},
		{"bot, senza Gruppi", []int{6}, nil},
	} {
		u := nuovoUtente("forum:1", "x", g.diForum(c.forum))
		p := slices.Sorted(slices.Values(u.Permessi))
		if !slices.Equal(p, slices.Sorted(slices.Values(c.permessi))) {
			t.Errorf("%s: %v", c.nome, p)
		}
	}
	// Il link via mail prende il Gruppo di default, con la coda.
	if u := nuovoUtente("mail:x", "x", g.predefinito()); !slices.Equal(u.Permessi, []string{permessoUpload}) {
		t.Errorf("default: %v", u.Permessi)
	}
}

// #140: un groups.yaml sbagliato ferma l'avvio, e verifica-gruppi lo riporta con lo stesso messaggio.
func TestGruppiSbagliati(t *testing.T) {
	for _, c := range []struct{ yaml, atteso string }{
		{"- {id: 1, name: A, permissions: [volare], default: true}", `Permesso sconosciuto "volare"`},
		{"- {id: 1, name: A, forum_groups: [2], default: true}\n- {id: 2, name: B, forum_groups: [2]}", "group_id 2 di phpBB mappato due volte"},
		{"- {id: 1, name: A}", "manca il Gruppo di default"},
		{"- {id: 1, name: A, default: true}\n- {id: 2, name: B, default: true}", "più di un Gruppo di default"},
		{"- {id: 1, name: A, default: true}\n- {id: 1, name: B}", "id ripetuto"},
	} {
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, "config"), 0o755)
		os.WriteFile(filepath.Join(dir, "config", "groups.yaml"), []byte(c.yaml), 0o644)
		conConfig(t, dir, nil)
		var a configurazione
		_, avvio := gruppiDaConfig(&a)
		verifica := verificaGruppi([]string{filepath.Join(dir, "config", "groups.yaml")})
		if avvio == nil || verifica == nil || !strings.Contains(avvio.Error(), c.atteso) || avvio.Error() != verifica.Error() {
			t.Errorf("%s: avvio %v, verifica %v", c.atteso, avvio, verifica)
		}
	}
	if err := verificaGruppi([]string{filepath.Join("..", "testdata", "config", "groups.yaml")}); err != nil {
		t.Errorf("groups.yaml di test: %v", err)
	}
}

// Nel codice nessun nome di gruppo phpBB: stanno solo nella corrispondenza di groups.yaml.
func TestNessunNomeDiGruppoPhpBB(t *testing.T) {
	file, _ := filepath.Glob("*.go")
	for _, p := range file {
		if strings.HasSuffix(p, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(p)
		for _, n := range []string{`"ADMINISTRATORS"`, `"GLOBAL_MODERATORS"`, `"NEWLY_REGISTERED"`, `"REGISTERED"`, `"Gallery unlimited"`} {
			if strings.Contains(string(b), n) {
				t.Errorf("%s contiene %s", p, n)
			}
		}
	}
}
