package main

// Mail agli admin (ADR 0023): quello che chiede attenzione, ma non subito. Va a tutti gli Utenti
// con il Permesso admin, da ogni fornitore di identità, una mail per indirizzo: nessun admin vede
// l'indirizzo degli altri.

import (
	"fmt"
	"log"
	"strings"
)

// mailAdmin sono gli indirizzi degli admin. Il forum li dà dal MySQL, con gerbillo_ro
// (docs/handoff/186-mail-admin-gerbillo-ro.md); senza GERBILLO_MYSQL_* non ce ne sono.
// shortcut: gli esterni (link via mail) hanno solo il Gruppo di default, quindi oggi non sono
// mai admin; quando avranno un Gruppo proprio, le loro mail si aggiungono qui.
func mailAdmin(my *configMySQL, g gruppiUtenti) ([]string, error) {
	gruppi := g.forumCon(permessoAdmin)
	if my == nil || len(gruppi) == 0 {
		return nil, nil
	}
	db, chiudi, err := my.apri()
	if err != nil {
		return nil, err
	}
	defer chiudi()
	segni := strings.TrimSuffix(strings.Repeat("?, ", len(gruppi)), ", ")
	args := make([]any, len(gruppi))
	for i, x := range gruppi {
		args[i] = x
	}
	// user_type 0 è un utente normale, 3 il fondatore: restano fuori gli inattivi e i bot.
	righe, err := db.Query("SELECT DISTINCT u.user_email FROM `"+my.dbForum+"`.phpbb_user_group g JOIN `"+my.dbForum+
		"`.phpbb_users u ON u.user_id = g.user_id WHERE g.user_pending = 0 AND u.user_type IN (0, 3) AND g.group_id IN ("+segni+")", args...)
	if err != nil {
		return nil, err
	}
	defer righe.Close()
	var out []string
	for righe.Next() {
		var m string
		if err := righe.Scan(&m); err != nil {
			return nil, err
		}
		if m != "" {
			out = append(out, m)
		}
	}
	return out, righe.Err()
}

// postaAdmin manda la mail a ogni admin. Senza destinatari il testo resta nel log.
func postaAdmin(p postino, destinatari func() ([]string, error)) func(oggetto, testo string) {
	return func(oggetto, testo string) {
		a, err := destinatari()
		if err != nil || len(a) == 0 {
			postaNelLog(oggetto, fmt.Sprintf("%s (admin: %d, %v)", testo, len(a), err))
			return
		}
		for _, x := range a {
			if err := p.manda(x, "Gerbillo: "+oggetto, testo); err != nil {
				log.Printf("mail all'admin %s: %v", x, err)
			}
		}
	}
}
