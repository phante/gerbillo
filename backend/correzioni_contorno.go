package main

// Il contorno delle Correzioni (#46, ADR 0016): antispam, «Le mie Correzioni», contatore della
// coda, avviso Telegram all'admin quando la coda è lunga e chiusura delle Correzioni di un account
// cancellato.

import (
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const maxCorrezioniAperte = 20

// sogliaCoda è da quanti Suggerimenti aperti la coda è lunga. Una coda normale non avvisa:
// i Moderatori la vedono nel Backend. Una lunga chiede attenzione subito (ADR 0023).
// shortcut: costante, diventa una variabile d'ambiente se servirà cambiarla senza un deploy.
const sogliaCoda = 20

// controllaCoda avvisa su Telegram quando la coda arriva a sogliaCoda, una volta sola: si
// riarma quando un Suggerimento nuovo trova la coda di nuovo sotto la soglia.
func (r *redazione) controllaCoda() {
	n := r.quanteInCoda()
	if n < sogliaCoda {
		r.codaLunga.Store(false)
		return
	}
	if r.codaLunga.Swap(true) {
		return
	}
	if _, err := telegram(fmt.Sprintf("⚠️ Gerbillo: la coda dei Suggerimenti è lunga, %d in attesa di un Moderatore.", n)); err != nil {
		log.Printf("avviso della coda: %v", err)
	}
}

// rigaCoda è la voce della coda nel messaggio di avvio, solo quando è lunga: così dopo un
// riavvio non arriva un secondo messaggio.
func (r *redazione) rigaCoda() []rigaAvvio {
	if n := r.quanteInCoda(); n >= sogliaCoda {
		r.codaLunga.Store(true)
		return []rigaAvvio{{false, fmt.Sprintf("Coda dei Suggerimenti lunga: %d in attesa", n)}}
	}
	return nil
}

var reURL = regexp.MustCompile(`(?i)https?://|www\.`)

// aggiungeURL dice se la Correzione porta un URL che prima non c'era: un'etichetta in coda.
func (c *correzione) AggiungeURL() bool {
	for _, x := range c.Campi {
		if len(reURL.FindAllString(x.A, -1)) > len(reURL.FindAllString(x.Da, -1)) {
			return true
		}
	}
	return false
}

// aperteDi conta le Correzioni aperte di un utente.
func (r *redazione) aperteDi(id string) (int, error) {
	tutte, err := r.correzioni.tutte()
	n := 0
	for _, c := range tutte {
		if c.Stato == statoAperta && c.Autore.ID == id {
			n++
		}
	}
	return n, err
}

// rifiutaTutte rifiuta le Correzioni aperte di un utente: per lo spam, o per un account cancellato.
func (r *redazione) rifiutaTutte(id, motivo, moderatore string) (int, error) {
	tutte, err := r.correzioni.tutte()
	if err != nil {
		return 0, err
	}
	r.correzioni.mu.Lock()
	defer r.correzioni.mu.Unlock()
	n := 0
	for _, c := range tutte {
		if c.Stato == statoAperta && c.Autore.ID == id {
			c.Stato, c.Chiusa, c.Moderatore, c.Motivo = statoRifiutata, time.Now(), moderatore, motivo
			if err := r.correzioni.scrivi(c); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
}

// quanteInCoda è il contatore della coda per i Moderatori.
func (r *redazione) quanteInCoda() int {
	if r.correzioni == nil {
		return 0
	}
	tutte, err := r.correzioni.tutte()
	if err != nil {
		return 0
	}
	n := 0
	for _, c := range tutte {
		if c.Stato == statoAperta {
			n++
		}
	}
	return n
}

// mie risponde a /admin/correzioni/mie: le Correzioni dell'utente, con stato e motivo.
func (r *redazione) mie(w http.ResponseWriter, req *http.Request) {
	u := utenteDi(req)
	tutte, err := r.correzioni.tutte()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var mie []*correzione
	for _, c := range slices.Backward(tutte) {
		if c.Autore.ID == u.ID {
			mie = append(mie, c)
		}
	}
	mostraPagina(w, req, "mie-correzioni", "Le mie Correzioni", mie)
}

// verificaAccount chiude come rifiutate le Correzioni aperte di account che non esistono più:
// utenti del forum spariti da phpbb_users, esterni tolti dall'anagrafica.
func (r *redazione) verificaAccount(forum func(id int) (bool, error), esterni func(id string) bool) {
	tutte, err := r.correzioni.tutte()
	if err != nil {
		log.Printf("correzioni: %v", err)
		return
	}
	visti := map[string]bool{}
	for _, c := range tutte {
		if c.Stato != statoAperta || visti[c.Autore.ID] {
			continue
		}
		visti[c.Autore.ID] = true
		esiste := true
		if n, ok := strings.CutPrefix(c.Autore.ID, "forum:"); ok && forum != nil {
			id, _ := strconv.Atoi(n)
			if e, err := forum(id); err == nil {
				esiste = e
			}
		} else if strings.HasPrefix(c.Autore.ID, "mail:") && esterni != nil {
			esiste = esterni(c.Autore.ID)
		}
		if !esiste {
			if n, err := r.rifiutaTutte(c.Autore.ID, "account cancellato", "Gerbillo"); err != nil {
				log.Printf("correzioni: %v", err)
			} else {
				log.Printf("correzioni: %d chiuse, account %s cancellato", n, c.Autore.ID)
			}
		}
	}
}

// ogniGiorno chiude le Correzioni degli account cancellati.
func (r *redazione) ogniGiorno(my *configMySQL, m *accessoMail) {
	for {
		time.Sleep(24 * time.Hour)
		var forum func(int) (bool, error)
		if my != nil {
			forum = func(id int) (bool, error) {
				db, chiudi, err := my.apri()
				if err != nil {
					return false, err
				}
				defer chiudi()
				var x int
				err = db.QueryRow("SELECT user_id FROM `"+my.dbForum+"`.phpbb_users WHERE user_id = ?", id).Scan(&x)
				if err == sql.ErrNoRows {
					return false, nil
				}
				return err == nil, err
			}
		}
		var esterni func(string) bool
		if m != nil {
			esterni = func(id string) bool {
				e, err := m.leggiEsterni()
				return err != nil || slices.ContainsFunc(e, func(x esterno) bool { return x.ID == id })
			}
		}
		r.verificaAccount(forum, esterni)
	}
}
