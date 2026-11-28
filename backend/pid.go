package main

// Il pid è una stringa opaca (ADR 0005, #130): le cifre di Coppermine, al massimo 7, oppure un
// ULID in minuscolo per le Foto caricate in Gerbillo. Nessun ordinamento dipende dal suo valore,
// salvo lo spareggio.

import (
	"cmp"
	"crypto/rand"
	"encoding/binary"
	"regexp"
	"time"
)

// rePid: cifre di Coppermine, o ULID (26 caratteri base32 Crockford, il primo al massimo 7).
var rePid = regexp.MustCompile(`^(?:[0-9]{1,7}|[0-7][0-9a-hjkmnp-tv-z]{25})$`)

// pidValido dice se s ha una delle due forme. Un pid che arriva da fuori (URL, moduli) si
// controlla prima di usarlo: diventa un nome di file.
func pidValido(s string) bool { return rePid.MatchString(s) }

// cmpPid è lo spareggio: i pid di Coppermine in ordine numerico, poi gli ULID.
func cmpPid(a, b string) int { return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b)) }

// ordineCaricamento mette le Foto in ordine di Data di caricamento, a parità di pid. Le Foto
// senza Data, o con una Data illeggibile, vengono dopo, fra loro per pid.
func ordineCaricamento(a, b *fotoPubblicata) int {
	da, ea := time.Parse(time.RFC3339, a.Date)
	db, eb := time.Parse(time.RFC3339, b.Date)
	return cmp.Or(cmp.Compare(boolInt(ea != nil), boolInt(eb != nil)), da.Compare(db), cmpPid(a.Pid, b.Pid))
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

const crockford = "0123456789abcdefghjkmnpqrstvwxyz"

// nuovoULID: 48 bit di millisecondi e 80 bit casuali da crypto/rand, in base32 Crockford minuscolo.
func nuovoULID(t time.Time) string {
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], uint64(t.UnixMilli())<<16)
	rand.Read(b[6:]) // crypto/rand: non restituisce errori (Go 1.24)
	hi, lo := binary.BigEndian.Uint64(b[:8]), binary.BigEndian.Uint64(b[8:])
	var out [26]byte
	for i := 25; i >= 0; i-- {
		out[i] = crockford[lo&31]
		lo = lo>>5 | hi<<59
		hi >>= 5
	}
	return string(out[:])
}
