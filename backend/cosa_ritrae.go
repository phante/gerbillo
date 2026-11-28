package main

// «Cosa ritrae?» nella scheda della Foto (#63, ADR 0018): al posto dello Slug si sceglie cosa
// ritrae la Foto, cercando per nome fra le Entità delle due fonti. Ogni voce mostra nome, tipo e
// luogo; con un Punto geografico si propongono le Entità vicine; «Non è nell'elenco» ne crea una.

import (
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

const raggioVicine = 5.0 // km

// tipoDi è il tipo di un'Entità, dalla sua sezione.
func tipoDi(slug string) string {
	sezione, _, _ := strings.Cut(slug, "/")
	if t, ok := sezioniEntita[sezione]; ok {
		return strings.ToLower(t)
	}
	return sezione
}

// luogoDi è il comune o la provincia, altrimenti la regione o lo stato.
func luogoDi(e *entita) string {
	g := e.Geolocation
	for _, x := range []string{g.Provincia, g.Regione, g.Stato} {
		if x != "" {
			return x
		}
	}
	return ""
}

// distanzaKm è la distanza sulla sfera fra due punti, in km.
func distanzaKm(lat1, lon1, lat2, lon2 float64) float64 {
	const r = 6371.0
	rad := math.Pi / 180
	dLat, dLon := (lat2-lat1)*rad, (lon2-lon1)*rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * r * math.Asin(math.Sqrt(a))
}

// propostaEntita è un'Entità da aggiungere con un tocco, con il JSON per Tom Select.
type propostaEntita struct {
	Testo, Distanza, Dati string
}

func (v *vociNote) proposta(e *entita, km float64) propostaEntita {
	d, _ := json.Marshal(suggerimento{Value: e.Slug, Text: v.testoSlug(e.Slug)})
	p := propostaEntita{Testo: v.testoSlug(e.Slug), Dati: string(d)}
	if km >= 0 {
		p.Distanza = strings.Replace(strconv.FormatFloat(km, 'f', 1, 64), ".", ",", 1) + " km"
	}
	return p
}

// vicine sono le Entità entro 5 km dal punto: la più vicina, e fino a tre se le distanze sono
// simili (non più del doppio della prima). Escluse quelle già scelte.
func (v *vociNote) vicine(lat, lon float64, scelte []string) []propostaEntita {
	type c struct {
		e  *entita
		km float64
	}
	var tutte []c
	for i := range v.entita {
		e := &v.entita[i]
		if p := e.Geolocation.Coords; p != nil && !slices.Contains(scelte, e.Slug) {
			if km := distanzaKm(lat, lon, p.Latitudine, p.Longitudine); km <= raggioVicine {
				tutte = append(tutte, c{e, km})
			}
		}
	}
	slices.SortFunc(tutte, func(a, b c) int { return int(math.Copysign(1, a.km-b.km)) })
	var out []propostaEntita
	for i, x := range tutte {
		if i == 3 || (i > 0 && x.km > 2*math.Max(tutte[0].km, 0.2)) {
			break
		}
		out = append(out, v.proposta(x.e, x.km))
	}
	return out
}

// simili risponde a /admin/entita/simili?nome=…&punto=…: le Entità con un nome simile o vicine al
// punto, da proporre prima di crearne una nuova con «Non è nell'elenco».
func (r *redazione) simili(w http.ResponseWriter, req *http.Request) {
	v := r.vociNote()
	nome := normNome(req.URL.Query().Get("nome"))
	lat, lon, errPunto := interpretaPunto(req.URL.Query().Get("punto"))
	var out []propostaEntita
	for i := range v.entita {
		e := &v.entita[i]
		km := -1.0
		if p := e.Geolocation.Coords; p != nil && errPunto == nil {
			km = distanzaKm(lat, lon, p.Latitudine, p.Longitudine)
		}
		if (len(nome) >= 3 && strings.Contains(normNome(e.Title), nome)) || (km >= 0 && km <= raggioVicine) {
			out = append(out, v.proposta(e, km))
		}
		if len(out) == 8 {
			break
		}
	}
	mostraFrammento(w, "simili", out)
}

// entitaCreataJSON è la risposta a «Crea e collega»: l'opzione da mettere fra i chip.
func entitaCreataJSON(w http.ResponseWriter, v *vociNote, slug, nome string) {
	w.Header().Set("Content-Type", "application/json")
	testo := nome + " · " + tipoDi(slug)
	if v != nil {
		testo = v.testoSlug(slug)
	}
	json.NewEncoder(w).Encode(suggerimento{Value: slug, Text: testo})
}
