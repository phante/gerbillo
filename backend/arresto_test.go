package main

import (
	"context"
	"net/http"
	"os"
	"syscall"
	"testing"
	"time"
)

// #152: l'arresto aspetta il build in corso, ma non oltre il tempo concesso.
func TestFermaAspettaIlBuild(t *testing.T) {
	r := &redazione{build: func() error { time.Sleep(300 * time.Millisecond); return nil }}
	r.richiediBuild()
	ctx, annulla := context.WithTimeout(context.Background(), 5*time.Second)
	defer annulla()
	inizio := time.Now()
	r.ferma(ctx)
	if d := time.Since(inizio); d < 250*time.Millisecond {
		t.Errorf("non ha aspettato il build: %s", d)
	}
	if r.salvataggio.TryLock() {
		t.Error("dopo ferma un salvataggio può ancora partire")
	}

	lento := &redazione{build: func() error { time.Sleep(2 * time.Second); return nil }}
	lento.richiediBuild()
	ctx2, annulla2 := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer annulla2()
	inizio = time.Now()
	lento.ferma(ctx2)
	if d := time.Since(inizio); d > time.Second {
		t.Errorf("oltre il tempo concesso: %s", d)
	}
}

// SIGTERM chiude il server senza errore.
func TestArrestoSuSIGTERM(t *testing.T) {
	srv := &http.Server{Addr: "127.0.0.1:0"}
	fine := make(chan error, 1)
	go func() { fine <- ascoltaFinoAlSegnale(srv, nil) }()
	time.Sleep(100 * time.Millisecond) // il tempo di registrare il segnale
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-fine:
		if err != nil {
			t.Errorf("arresto: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("il server non si è fermato")
	}
}
