//go:build migrazione

package main

// Rapporto sulla Mappatura degli album, solo per il comando importa (#38, #132).

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
)

func perc(a, b int) float64 {
	if b == 0 {
		return 0
	}
	return 100 * float64(a) / float64(b)
}

func (r *rapportoMappature) totale() (t contoRadice) {
	for _, c := range r.radici {
		t.album += c.album
		t.foto += c.foto
		t.autoAlbum += c.autoAlbum
		t.autoFoto += c.autoFoto
		t.eredAlbum += c.eredAlbum
		t.eredFoto += c.eredFoto
		t.manAlbum += c.manAlbum
		t.manFoto += c.manFoto
		t.ambAlbum += c.ambAlbum
		t.ambFoto += c.ambFoto
		t.faAlbum += c.faAlbum
		t.faFoto += c.faFoto
	}
	t.nome = "totale"
	return
}

func (r *rapportoMappature) markdown() []byte {
	var b bytes.Buffer
	p := func(f string, a ...any) { fmt.Fprintf(&b, f, a...) }
	p("## Mappature\n\nUna riga per radice di Coppermine. Gli abbinati in automatico comprendono gli ereditati da una categoria abbinata in automatico.\n\n")
	p("| Radice | Album | Foto | Automatici | Ereditati | Manuali | Ambigui | Da fare |\n|---|---:|---:|---:|---:|---:|---:|---:|\n")
	riga := func(c contoRadice) {
		p("| %s | %d | %d | %d (%.1f%%), %d foto (%.1f%%) | %d | %d | %d | %d, %d foto |\n", c.nome, c.album, c.foto,
			c.autoAlbum, perc(c.autoAlbum, c.album), c.autoFoto, perc(c.autoFoto, c.foto),
			c.eredAlbum, c.manAlbum, c.ambAlbum, c.faAlbum, c.faFoto)
	}
	ids := make([]int, 0, len(r.radici))
	for id := range r.radici {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		riga(*r.radici[id])
	}
	riga(r.totale())
	p("\n### Tag interni\n\nFoto con un tag interno: allo Switch devono essere zero.\n\n")
	tags := make([]string, 0, len(r.interni))
	for t := range r.interni {
		tags = append(tags, t)
	}
	slices.Sort(tags)
	for _, t := range tags {
		p("- %s: %d\n", t, r.interni[t])
	}
	p("\n")
	if len(r.sconosciuti) > 0 {
		p("### Slug sconosciuti nelle righe manuali\n\n")
		for _, s := range r.sconosciuti {
			p("- %s\n", s)
		}
		p("\n")
	}
	p("### Ambigui\n\nPiù pagine con lo stesso nome nella stessa regione. Per sceglierne una, scrivi la riga in `arricchimento/mappature.yaml`.\n\n")
	for _, v := range r.ambigui {
		p("- %d (%d foto) %s → %s\n", v.aid, v.foto, v.percorso, strings.Join(v.candidati, ", "))
	}
	p("\n### Da fare\n\nIn ordine di Foto: i primi sono gli album principali. Dopo la freccia, i candidati da confermare.\n\n")
	for _, v := range r.daFare {
		p("- %d (%d foto) %s", v.aid, v.foto, v.percorso)
		if len(v.candidati) > 0 {
			p(" → %s", strings.Join(v.candidati, ", "))
		}
		p("\n")
	}
	return b.Bytes()
}
