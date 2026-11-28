package main

// «Collega» un'Entità della Gallery a una pagina del sito (#72, ADR 0018). Serve solo quando il
// sito pubblica la pagina con uno Slug diverso: con lo stesso Slug il collegamento è automatico, e
// il file in entita/ diventa superfluo (si toglie da qui).

import (
	"errors"
	"fmt"
	"os"
	"slices"
)

// proposteSito sono le pagine del sito con un nome simile a e (trova di abbina.go): entro 5 km se
// tutte e due hanno un Punto, altrimenti solo se il nome è certo.
func proposteSito(e entita, idx []entita) []rigaEntita {
	var sito []entita
	for _, x := range idx {
		if !x.Draft {
			sito = append(sito, x)
		}
	}
	slugs, certo := trova(e.Title, nil, chiaviEntita(sito))
	var out []rigaEntita
	for _, s := range slugs {
		i := slices.IndexFunc(sito, func(x entita) bool { return x.Slug == s })
		if i < 0 {
			continue
		}
		p, q := e.Geolocation.Coords, sito[i].Geolocation.Coords
		switch {
		case p != nil && q != nil:
			if distanzaKm(p.Latitudine, p.Longitudine, q.Latitudine, q.Longitudine) > raggioVicine {
				continue
			}
		case !certo:
			continue
		}
		out = append(out, rigaEntita{Slug: s, Nome: sito[i].Title, Aree: areeDi(sito[i])})
	}
	return out
}

// collega porta l'Entità della Gallery da sulla pagina del sito a: le Foto prendono lo Slug del
// sito con un commit solo, e quello vecchio diventa un Alias, nel file entita/<a>.yaml.
func (r *redazione) collega(da, a string, u *utente) error {
	un, err := r.entitaUnite()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(un.idx, func(e entita) bool { return e.Slug == a && !e.Draft }) {
		return fmt.Errorf("%s non è una pagina del sito", a)
	}
	return r.sposta(da, a, u, !esiste(r.fileDiEntita(a)))
}

// superflui sono i file entita/ di Entità che il sito ha con lo stesso Slug e senza Alias: il
// build li segnala, e si possono togliere.
func (r *redazione) superflui(idx []entita) []string {
	var out []string
	for _, e := range idx {
		if e.Draft || !esiste(r.fileDiEntita(e.Slug)) {
			continue
		}
		if f, err := r.leggiFileEntita(e.Slug); err == nil && len(f.Aliases) == 0 {
			out = append(out, e.Slug)
		}
	}
	return out
}

// togliSuperfluo cancella entita/<slug>.yaml con un commit, se è davvero superfluo.
func (r *redazione) togliSuperfluo(slug string, u *utente) error {
	r.salvataggio.Lock()
	defer r.salvataggio.Unlock()
	un, err := r.entitaUnite()
	if err != nil {
		return err
	}
	if !slices.Contains(r.superflui(un.idx), slug) {
		return errors.New(slug + ": il file non è superfluo")
	}
	if err := os.Remove(r.fileDiEntita(slug)); err != nil {
		return err
	}
	return r.registraEntita(nil, "entità "+slug+": tolto il file, il sito ha la pagina", u)
}
