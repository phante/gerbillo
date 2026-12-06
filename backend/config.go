package main

// Configurazione (ADR 0028, #193): una sola variabile, GERBILLO_DATA, la cartella dell'istanza.
// Il resto ha un posto fisso lì dentro (dentro), e i valori stanno in config/gerbillo.yaml e, per i
// segreti, in config/secrets.yaml. Una chiave obbligatoria che manca ferma il comando all'avvio,
// con un errore che la nomina. Default solo per i valori innocui, mai per percorsi e segreti.
// Le chiavi sono elencate in config.esempio/.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// dati è GERBILLO_DATA; cfg sono le chiavi dei due file, appiattite ("smtp.host").
var (
	dati string
	cfg  = map[string]string{}
)

// chiaviConfig sono le chiavi ammesse; true per i segreti, che stanno solo in secrets.yaml.
var chiaviConfig = map[string]bool{
	"url": false, "addr": false, "prefix": false, "preview_token": true,
	"base": false, "public_url": false, "site_url": false, "albums_url": false, "banner": false,
	"mysql.user": false, "mysql.password": true, "mysql.socket": false, "mysql.addr": false,
	"mysql.db_gallery": false, "mysql.db_forum": false, "mysql.ssh_host": false, "sync_every": false,
	"bridge": false, "preview_link": false, "forum_login": false, "forum_cookie": false,
	"smtp.host": false, "smtp.port": false, "smtp.user": false, "smtp.password": true, "smtp.from": false,
	"mail.session": false, "mail.per_address": false, "mail.per_ip": false, "mail.link_minutes": false,
	"telegram.token": true, "telegram.chat_id": false,
	"nominatim": false, "host_status": false,
	"stores.coppermine":  false,
	"stores.s3.endpoint": false, "stores.s3.bucket": false, "stores.s3.region": false,
	"stores.s3.access_key": true, "stores.s3.secret_key": true,
	"stores.b2.endpoint": false, "stores.b2.bucket": false, "stores.b2.region": false,
	"stores.b2.access_key": true, "stores.b2.secret_key": true,
}

const (
	fileConfig  = "config/gerbillo.yaml"
	fileSegreti = "config/secrets.yaml"
)

// caricaConfig legge GERBILLO_DATA e i due file. Senza GERBILLO_DATA non legge niente: lo dicono
// i comandi che ne hanno bisogno (configurazione.dentro), perché verifica-gruppi e indice-entita
// non la usano.
func caricaConfig() error {
	dati, cfg = os.Getenv("GERBILLO_DATA"), map[string]string{}
	if dati == "" {
		return nil
	}
	if err := leggiFileConfig(filepath.Join(dati, fileConfig), false); err != nil {
		return err
	}
	return leggiFileConfig(filepath.Join(dati, fileSegreti), true)
}

// leggiFileConfig aggiunge a cfg le chiavi di un file. Il file dei segreti è facoltativo (dev e
// e2e ne fanno a meno) ma, se c'è, leggibile solo dal proprietario.
func leggiFileConfig(p string, segreti bool) error {
	b, err := os.ReadFile(p)
	if segreti && errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if segreti {
		if st, err := os.Stat(p); err != nil {
			return err
		} else if st.Mode().Perm()&0o077 != 0 {
			return fmt.Errorf("%s è leggibile da altri (%v): chmod 600", p, st.Mode().Perm())
		}
	}
	var m map[string]any
	if err := yaml.Unmarshal(b, &m); err != nil {
		return fmt.Errorf("%s: %w", p, err)
	}
	piatte := map[string]string{}
	if err := appiattisci("", m, piatte); err != nil {
		return fmt.Errorf("%s: %w", p, err)
	}
	for k, v := range piatte {
		segreto, ok := chiaviConfig[k]
		switch {
		case !ok:
			return fmt.Errorf("%s: chiave sconosciuta %q (vedi config.esempio/)", p, k)
		case segreto != segreti && segreto:
			return fmt.Errorf("%s: %q è un segreto, va in %s", p, k, fileSegreti)
		case segreto != segreti:
			return fmt.Errorf("%s: %q non è un segreto, va in %s", p, k, fileConfig)
		}
		cfg[k] = v
	}
	return nil
}

func appiattisci(prefisso string, m map[string]any, out map[string]string) error {
	for k, v := range m {
		switch x := v.(type) {
		case map[string]any:
			if err := appiattisci(prefisso+k+".", x, out); err != nil {
				return err
			}
		case []any:
			return fmt.Errorf("%q: una lista non è un valore ammesso", prefisso+k)
		case nil:
		default:
			out[prefisso+k] = fmt.Sprint(x)
		}
	}
	return nil
}

// configurazione raccoglie le chiavi obbligatorie che mancano, per nominarle tutte insieme.
type configurazione struct{ mancanti []string }

// serve è una chiave obbligatoria.
func (c *configurazione) serve(k string) string {
	v := cfg[k]
	if v == "" {
		c.manca(k)
	}
	return v
}

func (c *configurazione) manca(k string) {
	if !slices.Contains(c.mancanti, k) {
		c.mancanti = append(c.mancanti, k)
	}
}

// dentro è un percorso fisso in GERBILLO_DATA (ADR 0028); senza GERBILLO_DATA è un errore.
func (c *configurazione) dentro(rel string) string {
	if dati == "" {
		if !slices.Contains(c.mancanti, "GERBILLO_DATA") {
			c.mancanti = append([]string{"GERBILLO_DATA"}, c.mancanti...)
		}
		return ""
	}
	return filepath.Join(dati, rel)
}

// errore nomina le chiavi obbligatorie che mancano; nil se ci sono tutte.
func (c *configurazione) errore() error {
	if len(c.mancanti) == 0 {
		return nil
	}
	return fmt.Errorf("configurazione mancante: %s (in $GERBILLO_DATA/%s, vedi config.esempio/)", strings.Join(c.mancanti, ", "), fileConfig)
}

func confOr(k, d string) string {
	if v := cfg[k]; v != "" {
		return v
	}
	return d
}

// dentroDati è un percorso fisso in GERBILLO_DATA, per chi lo usa se c'è; "" senza.
func dentroDati(rel string) string {
	if dati == "" {
		return ""
	}
	return filepath.Join(dati, rel)
}
