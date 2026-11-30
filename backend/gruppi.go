package main

// Permessi e Gruppi (ADR 0022, #140). I Permessi sono fissi nel codice, e le pagine controllano
// solo quelli. I Gruppi sono dati: stanno in groups.yaml, nella cartella GERBILLO_USERS, con la
// corrispondenza dai group_id di phpBB (per id, perché un gruppo del forum si può rinominare) e
// il Gruppo di default per i fornitori senza gruppi propri. Un file sbagliato ferma l'avvio;
// gerbillo verifica-gruppi applica gli stessi controlli prima del deploy.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	permessoUpload            = "upload"             // caricare Foto e proporre Correzioni, con la coda
	permessoUploadUnmoderated = "upload_unmoderated" // senza coda sulle proprie Foto
	permessoModerate          = "moderate"           // approvare, rifiutare e organizzare
	permessoAdmin             = "admin"              // le azioni sull'intera Gallery
)

var permessiNoti = []string{permessoUpload, permessoUploadUnmoderated, permessoModerate, permessoAdmin}

type gruppoUtenti struct {
	ID          int      `yaml:"id"`
	Name        string   `yaml:"name"`
	Permissions []string `yaml:"permissions"`
	ForumGroups []int    `yaml:"forum_groups"` // group_id di phpBB
	Default     bool     `yaml:"default"`
}

type gruppiUtenti []gruppoUtenti

// leggiGruppi legge e controlla groups.yaml. Gli errori sono uno per riga.
func leggiGruppi(p string) (gruppiUtenti, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var g gruppiUtenti
	if err := yaml.Unmarshal(b, &g); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	if errs := g.controlla(); len(errs) > 0 {
		return nil, fmt.Errorf("%s:\n%s", p, strings.Join(errs, "\n"))
	}
	return g, nil
}

// gruppiDaAmbiente legge groups.yaml dalla cartella GERBILLO_USERS.
func gruppiDaAmbiente(a *ambiente) (gruppiUtenti, error) {
	dir := a.serve("GERBILLO_USERS")
	if dir == "" {
		return nil, nil // lo nomina a.errore()
	}
	return leggiGruppi(filepath.Join(dir, "groups.yaml"))
}

func (g gruppiUtenti) controlla() []string {
	var errs []string
	ids, forum := map[int]bool{}, map[int]int{}
	predefiniti := 0
	if len(g) == 0 {
		errs = append(errs, "nessun Gruppo")
	}
	for _, x := range g {
		if ids[x.ID] {
			errs = append(errs, fmt.Sprintf("Gruppo %d: id ripetuto", x.ID))
		}
		ids[x.ID] = true
		if strings.TrimSpace(x.Name) == "" {
			errs = append(errs, fmt.Sprintf("Gruppo %d: name vuoto", x.ID))
		}
		for _, p := range x.Permissions {
			if !slices.Contains(permessiNoti, p) {
				errs = append(errs, fmt.Sprintf("Gruppo %d: Permesso sconosciuto %q (noti: %s)", x.ID, p, strings.Join(permessiNoti, ", ")))
			}
		}
		for _, f := range x.ForumGroups {
			if altro, ok := forum[f]; ok {
				errs = append(errs, fmt.Sprintf("group_id %d di phpBB mappato due volte: Gruppi %d e %d", f, altro, x.ID))
			}
			forum[f] = x.ID
		}
		if x.Default {
			predefiniti++
		}
	}
	switch {
	case predefiniti == 0:
		errs = append(errs, "manca il Gruppo di default (default: true)")
	case predefiniti > 1:
		errs = append(errs, "più di un Gruppo di default")
	}
	return errs
}

// diForum sono i Gruppi che corrispondono ai group_id di phpBB di un utente.
func (g gruppiUtenti) diForum(groupIDs []int) []gruppoUtenti {
	var out []gruppoUtenti
	for _, x := range g {
		if slices.ContainsFunc(x.ForumGroups, func(f int) bool { return slices.Contains(groupIDs, f) }) {
			out = append(out, x)
		}
	}
	return out
}

// forumCon sono i group_id di phpBB dei Gruppi con il Permesso p.
func (g gruppiUtenti) forumCon(p string) []int {
	var out []int
	for _, x := range g {
		if slices.Contains(x.Permissions, p) {
			out = append(out, x.ForumGroups...)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// predefinito è il Gruppo dei fornitori senza gruppi propri, come il link via mail.
func (g gruppiUtenti) predefinito() []gruppoUtenti {
	i := slices.IndexFunc(g, func(x gruppoUtenti) bool { return x.Default })
	if i < 0 {
		return nil
	}
	return g[i : i+1]
}

// nuovoUtente è l'utente con i suoi Gruppi: i Permessi sono l'unione dei loro.
func nuovoUtente(id, nome string, gs []gruppoUtenti) *utente {
	u := &utente{ID: id, Nome: nome}
	for _, x := range gs {
		u.Gruppi = append(u.Gruppi, x.Name)
		for _, p := range x.Permissions {
			if !slices.Contains(u.Permessi, p) {
				u.Permessi = append(u.Permessi, p)
			}
		}
	}
	return u
}

// verificaGruppi è gerbillo verifica-gruppi <file>: gli stessi controlli dell'avvio, senza
// bridge né altra configurazione. Gli errori escono uno per riga, con codice diverso da zero.
func verificaGruppi(args []string) error {
	if len(args) != 1 {
		return errors.New("uso: gerbillo verifica-gruppi <groups.yaml>")
	}
	_, err := leggiGruppi(args[0])
	return err
}
