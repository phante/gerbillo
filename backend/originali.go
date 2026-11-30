package main

// Dove sta l'Originale (ADR 0021, #139): il YAML della Foto ha una voce per ogni copia, con lo
// store, il percorso relativo e lo sha256 di quel file. Si legge dall'alto. Gli store sono un
// elenco chiuso (#186): coppermine, sorgente, con la radice di albums/ in GERBILLO_STORE_COPPERMINE;
// gerbillo, la cartella locale in GERBILLO_STORE_GERBILLO; s3 e b2, remoti (remoti.go).

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// voceOriginale è una copia dell'Originale.
type voceOriginale struct {
	Store  string
	Path   string
	Sha256 string
}

const (
	storeCoppermine = "coppermine"
	storeGerbillo   = "gerbillo"
)

// percorsoCoppermine è il percorso della voce coppermine, relativo ad albums/; "" se non c'è.
func percorsoCoppermine(voci []voceOriginale) string {
	for _, v := range voci {
		if v.Store == storeCoppermine {
			return v.Path
		}
	}
	return ""
}

// miniaturaCoppermine è la miniatura che Coppermine tiene accanto al file: thumb_<nome>.
func miniaturaCoppermine(p string) string {
	if d := path.Dir(p); d != "." {
		return d + "/thumb_" + path.Base(p)
	}
	return "thumb_" + p
}

// storeOriginali sono gli store configurati: radici dà la cartella o l'URL di coppermine e
// gerbillo, remoti i client di s3 e b2. problemi spiega gli store remoti non configurati o
// configurati a metà: non fermano niente, li segnala la coda delle copie (#186).
type storeOriginali struct {
	radici   map[string]string
	remoti   map[string]*storeRemoto
	problemi []string
}

func storeDaAmbiente() storeOriginali {
	s := storeOriginali{radici: map[string]string{}}
	for nome, v := range map[string]string{storeCoppermine: "GERBILLO_STORE_COPPERMINE", storeGerbillo: "GERBILLO_STORE_GERBILLO"} {
		if x := os.Getenv(v); x != "" {
			s.radici[nome] = x
		}
	}
	s.remoti, s.problemi = remotiDaAmbiente()
	return s
}

// leggi i byte del file di una voce. Uno store non configurato è un errore di quella voce.
func (s storeOriginali) leggi(client *http.Client, v voceOriginale) ([]byte, error) {
	if r := s.remoti[v.Store]; r != nil {
		return r.leggi(v.Path)
	}
	base, ok := s.radici[v.Store]
	if !ok {
		return nil, fmt.Errorf("store %q non configurato", v.Store)
	}
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		return os.ReadFile(filepath.Join(base, filepath.FromSlash(v.Path)))
	}
	var parti []string
	for _, x := range strings.Split(strings.Trim(v.Path, "/"), "/") {
		parti = append(parti, url.PathEscape(x))
	}
	r, err := client.Get(strings.TrimSuffix(base, "/") + "/" + strings.Join(parti, "/"))
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", r.StatusCode)
	}
	return io.ReadAll(r.Body)
}

// impronta è lo sha256 in esadecimale.
func impronta(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// originale legge dalla prima voce che risponde e ha l'impronta giusta. scartate spiega le voci
// saltate, anche quando una successiva va bene; senza nessuna voce valida err le riassume.
func (s storeOriginali) originale(client *http.Client, voci []voceOriginale) (b []byte, scartate []string, err error) {
	for _, v := range voci {
		b, err := s.leggi(client, v)
		switch {
		case err != nil:
			scartate = append(scartate, fmt.Sprintf("%s:%s: %v", v.Store, v.Path, err))
		case impronta(b) != v.Sha256:
			scartate = append(scartate, fmt.Sprintf("%s:%s: impronta diversa", v.Store, v.Path))
		default:
			return b, scartate, nil
		}
	}
	if len(voci) == 0 {
		return nil, nil, errors.New("nessuna voce original")
	}
	return nil, scartate, fmt.Errorf("nessuna voce valida: %s", strings.Join(scartate, "; "))
}
