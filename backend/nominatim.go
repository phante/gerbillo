package main

// Aree amministrative dal Punto geografico con Nominatim (ADR 0018, #62): un aiuto a compilare,
// non la fonte. Solo dal server, con una coda di al massimo una richiesta al secondo e uno
// User-Agent con il contatto, come chiede la policy d'uso. I nomi sono quelli italiani di
// Nominatim (country, state, county), senza i prefissi come «Provincia di» se ci sono (#60).

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const userAgentNominatim = "Gerbillo/1 (gallery di progettodighe.it; info@progettodighe.it)"

var prefissiAree = []string{"Provincia autonoma di ", "Provincia di ", "Città metropolitana di ", "Libero consorzio comunale di ",
	"Comune di ", "Regione "}

type aree struct {
	Stato, Regione, Provincia string
}

type nominatim struct {
	base   string // GERBILLO_NOMINATIM, di default il servizio pubblico
	client *http.Client
	mu     sync.Mutex
	ultima time.Time
}

func nominatimDaAmbiente() *nominatim {
	return &nominatim{base: strings.TrimSuffix(envOr("GERBILLO_NOMINATIM", "https://nominatim.openstreetmap.org"), "/"),
		client: &http.Client{Timeout: 10 * time.Second}}
}

func senzaPrefisso(s string) string {
	for _, p := range prefissiAree {
		if r, ok := strings.CutPrefix(s, p); ok {
			return r
		}
	}
	return s
}

// aree chiede a Nominatim stato, regione e provincia del punto. Una richiesta alla volta, a
// distanza di almeno un secondo dalla precedente.
func (n *nominatim) aree(lat, lon float64) (aree, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if d := time.Second - time.Since(n.ultima); d > 0 {
		time.Sleep(d)
	}
	defer func() { n.ultima = time.Now() }()
	q := url.Values{"format": {"jsonv2"}, "lat": {strconv.FormatFloat(lat, 'f', 6, 64)}, "lon": {strconv.FormatFloat(lon, 'f', 6, 64)},
		"zoom": {"10"}, "accept-language": {"it"}}
	req, err := http.NewRequest(http.MethodGet, n.base+"/reverse?"+q.Encode(), nil)
	if err != nil {
		return aree{}, err
	}
	req.Header.Set("User-Agent", userAgentNominatim)
	r, err := n.client.Do(req)
	if err != nil {
		return aree{}, err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return aree{}, fmt.Errorf("Nominatim: HTTP %d", r.StatusCode)
	}
	var v struct {
		Address struct{ Country, State, County string }
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<16)).Decode(&v); err != nil {
		return aree{}, err
	}
	return aree{senzaPrefisso(v.Address.Country), senzaPrefisso(v.Address.State), senzaPrefisso(v.Address.County)}, nil
}
