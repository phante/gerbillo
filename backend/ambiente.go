package main

// Configurazione dall'ambiente (ADR 0020, #131): variabili GERBILLO_*. Una variabile
// obbligatoria che manca ferma il comando all'avvio, con un errore che la nomina. Default solo
// per i valori innocui, mai per percorsi e segreti. Le variabili sono elencate in .env.esempio.

import (
	"fmt"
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
