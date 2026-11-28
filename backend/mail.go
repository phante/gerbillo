package main

// Mail dal Backend (ADR 0022, #142): net/smtp della libreria standard, con STARTTLS se il server
// lo offre (smtp.SendMail). Configurazione in GERBILLO_SMTP_*: senza, le funzioni che mandano
// mail non compaiono.

import (
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"os"
	"strings"
	"time"
)

// postino manda una mail di testo. Nei test è finto.
type postino interface {
	manda(a, oggetto, testo string) error
}

type postinoSMTP struct {
	indirizzo, utente, password, mittente string
}

// postinoDaAmbiente è nil se GERBILLO_SMTP_HOST non c'è; con l'host servono anche le altre.
func postinoDaAmbiente(a *ambiente) postino {
	host := os.Getenv("GERBILLO_SMTP_HOST")
	if host == "" {
		return nil
	}
	return &postinoSMTP{net.JoinHostPort(host, a.serve("GERBILLO_SMTP_PORT")), a.serve("GERBILLO_SMTP_USER"),
		a.serve("GERBILLO_SMTP_PASSWORD"), a.serve("GERBILLO_SMTP_FROM")}
}

func (p *postinoSMTP) manda(a, oggetto, testo string) error {
	if strings.ContainsAny(a, "\r\n") {
		return fmt.Errorf("destinatario non valido")
	}
	host, _, _ := net.SplitHostPort(p.indirizzo)
	msg := "From: Gerbillo <" + p.mittente + ">\r\nTo: " + a + "\r\nSubject: " + mime.QEncoding.Encode("utf-8", oggetto) +
		"\r\nDate: " + time.Now().Format(time.RFC1123Z) + "\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" +
		strings.ReplaceAll(testo, "\n", "\r\n")
	// PlainAuth rifiuta di mandare la password senza TLS, tranne verso localhost.
	return smtp.SendMail(p.indirizzo, smtp.PlainAuth("", p.utente, p.password, host), p.mittente, []string{a}, []byte(msg))
}
