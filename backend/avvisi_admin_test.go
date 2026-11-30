package main

import (
	"errors"
	"slices"
	"testing"
)

// La mail va a ogni admin, una per indirizzo; senza admin, o se non si sanno, resta nel log.
func TestPostaAdmin(t *testing.T) {
	p := &postinoFinto{}
	postaAdmin(p, func() ([]string, error) { return []string{"a@x", "b@x"}, nil })("oggetto", "testo")
	if len(p.mail) != 2 || p.mail[0] != "a@x\ntesto" || p.mail[1] != "b@x\ntesto" {
		t.Errorf("mail %q", p.mail)
	}
	p.mail = nil
	postaAdmin(p, func() ([]string, error) { return nil, errors.New("MySQL giù") })("oggetto", "testo")
	postaAdmin(p, func() ([]string, error) { return nil, nil })("oggetto", "testo")
	if len(p.mail) != 0 {
		t.Errorf("mail senza destinatari %q", p.mail)
	}
}

// Gli admin del forum sono nei group_id di phpBB dei Gruppi con il Permesso admin.
func TestForumCon(t *testing.T) {
	if got := gruppiProva(t).forumCon(permessoAdmin); !slices.Equal(got, []int{5}) {
		t.Errorf("group_id admin %v", got)
	}
}
