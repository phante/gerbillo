package main

// Configurazione dall'ambiente (ADR 0020, #131): variabili GERBILLO_*. Una variabile
// obbligatoria che manca ferma il comando all'avvio, con un errore che la nomina. Default solo
// per i valori innocui, mai per percorsi e segreti. Le variabili sono elencate in .env.esempio.

import (
	"fmt"
	"log"
	"maps"
	"os"
	"slices"
	"strings"
)

// ambiente legge le variabili e raccoglie le obbligatorie che mancano, per nominarle tutte insieme.
type ambiente struct{ mancanti []string }

// serve è una variabile obbligatoria.
func (a *ambiente) serve(nome string) string {
	v := os.Getenv(nome)
	if v == "" && !slices.Contains(a.mancanti, nome) {
		a.mancanti = append(a.mancanti, nome)
	}
	return v
}

// errore nomina le variabili obbligatorie che mancano; nil se ci sono tutte.
func (a *ambiente) errore() error {
	if len(a.mancanti) == 0 {
		return nil
	}
	return fmt.Errorf("variabili d'ambiente mancanti: %s (vedi .env.esempio)", strings.Join(a.mancanti, ", "))
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

// nomiVecchi sono i nomi in italiano di prima di #175. Si accettano ancora, con un avviso nel log,
// finché la configurazione dei server non è aggiornata.
// shortcut: da togliere quando produzione e anteprima usano solo i nomi nuovi.
var nomiVecchi = map[string]string{
	"GERBILLO_CONTENUTI":          "GERBILLO_CONTENTS",
	"GERBILLO_INDICE":             "GERBILLO_INDEX",
	"GERBILLO_IMPRONTE":           "GERBILLO_CHECKSUMS",
	"GERBILLO_SEME":               "GERBILLO_SEED",
	"GERBILLO_VARIANTI":           "GERBILLO_VARIANTS",
	"GERBILLO_VOCABOLARIO":        "GERBILLO_VOCABULARY",
	"GERBILLO_ARRICCHIMENTO":      "GERBILLO_ENRICHMENT",
	"GERBILLO_DIST_MODIFICHE":     "GERBILLO_DIST_EDITS",
	"GERBILLO_REDAZIONE":          "GERBILLO_EDITORIAL_INDEX",
	"GERBILLO_STATO_HOST":         "GERBILLO_HOST_STATUS",
	"GERBILLO_STRISCIA":           "GERBILLO_BANNER",
	"GERBILLO_SINCRONIZZAZIONE":   "GERBILLO_SYNC_EVERY",
	"GERBILLO_PREFISSO":           "GERBILLO_PREFIX",
	"GERBILLO_MAIL_SESSIONE":      "GERBILLO_MAIL_SESSION",
	"GERBILLO_MAIL_PER_INDIRIZZO": "GERBILLO_MAIL_PER_ADDRESS",
	"GERBILLO_SITO":               "GERBILLO_SITE_URL",
	"GERBILLO_PUBBLICO":           "GERBILLO_PUBLIC_URL",
}

// adottaNomiVecchi copia nel nome nuovo il valore di quello vecchio, se c'è. Va
// chiamata prima di leggere l'ambiente; i processi figli (il build) ereditano i nomi nuovi.
func adottaNomiVecchi() {
	for _, vecchio := range slices.Sorted(maps.Keys(nomiVecchi)) {
		nuovo := nomiVecchi[vecchio]
		v, ok := os.LookupEnv(vecchio)
		if !ok {
			continue
		}
		// Vince il vecchio: è la configurazione scritta a mano (env file), mentre il nuovo può
		// essere solo il default del Dockerfile.
		os.Setenv(nuovo, v)
		os.Unsetenv(vecchio) // il build figlio non lo ripete
		log.Printf("%s è il nome vecchio di %s (#175): rinominala nella configurazione", vecchio, nuovo)
	}
}
