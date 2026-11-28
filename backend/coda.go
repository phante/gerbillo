package main

// «Da sistemare» una Foto alla volta (#128): dalla griglia filtrata si apre la prima Foto del
// filtro; Salva e Salta portano alla successiva dello stesso filtro, nello stesso ordine
// dell'elenco. Il filtro viaggia nell'URL della scheda con coda=1, e con visti i pid già passati:
// l'indice si aggiorna a fine build, e una Foto appena salvata può restare nel filtro intanto.

import (
	"net/url"
	"slices"
)

type codaFoto struct {
	N, M   int    // la Foto è la N-esima di M
	Salta  string // URL della successiva, o dell'elenco a fine coda
	Elenco string
}

// valoriCoda sono i parametri dell'URL di una scheda nella coda: il filtro, coda=1 e visti.
func valoriCoda(f filtro, visti []string) url.Values {
	v := f.valoriURL()
	v.Set("coda", "1")
	if len(visti) > 0 {
		v.Set("visti", scriviPids(visti))
	}
	return v
}

// prossimaInCoda è il primo pid del filtro, in ordine di elenco, che non è fra i visti.
func (r *redazione) prossimaInCoda(f filtro, visti []string) string {
	for _, x := range f.applica(r.indiceCorrente()) {
		if !slices.Contains(visti, x.Pid) {
			return x.Pid
		}
	}
	return ""
}

// dopoInCoda è l'URL dopo pid: la successiva della coda, o l'elenco con l'esito a fine coda.
func (r *redazione) dopoInCoda(pid string, f filtro, visti []string) string {
	if !slices.Contains(visti, pid) {
		visti = append(slices.Clone(visti), pid)
	}
	if p := r.prossimaInCoda(f, visti); p != "" {
		return "foto/" + p + "?" + valoriCoda(f, visti).Encode()
	}
	v := f.valoriURL()
	v.Set("coda", "finita")
	return "foto/?" + v.Encode()
}

// codaDi è la posizione di pid nella coda, con i link Salta ed Elenco.
func (r *redazione) codaDi(pid string, f filtro, visti []string) *codaFoto {
	resto := 0
	for _, x := range f.applica(r.indiceCorrente()) {
		if x.Pid != pid && !slices.Contains(visti, x.Pid) {
			resto++
		}
	}
	n := len(visti) + 1
	if slices.Contains(visti, pid) {
		n = len(visti)
	}
	return &codaFoto{N: n, M: n + resto, Salta: r.dopoInCoda(pid, f, visti), Elenco: "foto/" + f.query()}
}

// primaDellaCoda è il link «Una alla volta» dell'elenco: "" se il filtro è vuoto.
func (r *redazione) primaDellaCoda(f filtro) string {
	if p := r.prossimaInCoda(f, nil); p != "" {
		return "foto/" + p + "?" + valoriCoda(f, nil).Encode()
	}
	return ""
}
