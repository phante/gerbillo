package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// s3Finto è un S3 con lo stile a percorso (/bucket/chiave): PUT verifica x-amz-checksum-sha256
// come S3 e lo riporta nella risposta, GET restituisce l'oggetto. guasto fa rispondere 503.
type s3Finto struct {
	mu       sync.Mutex
	oggetti  map[string][]byte
	guasto   bool
	senzaSha bool // non riporta il checksum, come uno store che non lo verifica
	put      int
	header   string // l'ultimo x-amz-checksum-sha256 ricevuto
}

func nuovoS3Finto(t *testing.T) (*s3Finto, *httptest.Server) {
	f := &s3Finto{oggetti: map[string][]byte{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *s3Finto) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Method == http.MethodPut {
		f.put++
	}
	if f.guasto {
		http.Error(w, "<Error><Code>ServiceUnavailable</Code></Error>", http.StatusServiceUnavailable)
		return
	}
	switch r.Method {
	case http.MethodPut:
		b, err := corpoS3(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		h := sha256.Sum256(b)
		sha := base64.StdEncoding.EncodeToString(h[:])
		f.header = r.Header.Get("x-amz-checksum-sha256")
		if atteso := f.header; atteso != "" && atteso != sha {
			http.Error(w, "<Error><Code>BadDigest</Code></Error>", http.StatusBadRequest)
			return
		}
		f.oggetti[r.URL.Path] = b
		if !f.senzaSha {
			w.Header().Set("x-amz-checksum-sha256", sha)
		}
		w.Header().Set("ETag", `"`+strconv.Itoa(len(b))+`"`)
	case http.MethodHead:
		if !strings.Contains(strings.Trim(r.URL.Path, "/"), "/") { // il bucket, per BucketExists
			return
		}
		fallthrough
	case http.MethodGet:
		b, ok := f.oggetti[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, "<Error><Code>NoSuchKey</Code></Error>")
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		w.Header().Set("ETag", `"`+strconv.Itoa(len(b))+`"`)
		w.Header().Set("Last-Modified", "Mon, 30 Nov 2026 10:00:00 GMT")
		if r.Method == http.MethodGet {
			w.Write(b)
		}
	default:
		w.WriteHeader(http.StatusNotImplemented)
	}
}

// corpoS3 è il corpo di una PUT, anche quando minio-go lo manda a pezzi (aws-chunked).
func corpoS3(r *http.Request) ([]byte, error) {
	if !strings.Contains(r.Header.Get("Content-Encoding"), "aws-chunked") &&
		!strings.HasPrefix(r.Header.Get("x-amz-content-sha256"), "STREAMING-") {
		return io.ReadAll(r.Body)
	}
	var out []byte
	br := bufio.NewReader(r.Body)
	for {
		riga, err := br.ReadString('\n')
		if err != nil {
			return nil, err
		}
		dim, _, _ := strings.Cut(strings.TrimSpace(riga), ";")
		n, err := strconv.ParseInt(dim, 16, 64)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return out, nil
		}
		pezzo := make([]byte, n+2) // più \r\n
		if _, err := io.ReadFull(br, pezzo); err != nil {
			return nil, err
		}
		out = append(out, pezzo[:n]...)
	}
}

func remotoDiProva(t *testing.T, nome string, srv *httptest.Server) *storeRemoto {
	r, err := nuovoRemoto(nome, srv.URL, "originali", "eu-central-1", "chiave", "segreto")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Un Originale scritto su uno store remoto si rilegge uguale, e la scrittura riesce solo se lo
// store conferma lo SHA-256.
func TestStoreRemotoScriveERilegge(t *testing.T) {
	f, srv := nuovoS3Finto(t)
	r := remotoDiProva(t, storeS3, srv)
	dati := []byte(strings.Repeat("pixel", 1000))
	if err := r.scrivi("2026/11/10001.jpg", dati); err != nil {
		t.Fatal(err)
	}
	if f.header == "" {
		t.Fatal("la PUT non ha mandato x-amz-checksum-sha256: lo store non verificherebbe il corpo")
	}
	b, err := r.leggi("2026/11/10001.jpg")
	if err != nil || string(b) != string(dati) {
		t.Fatalf("riletto %d byte, err %v", len(b), err)
	}
	f.senzaSha = true
	if err := r.scrivi("2026/11/10002.jpg", dati); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("senza conferma del checksum: %v", err)
	}
}

// Uno store senza variabili o con qualcuna mancante resta fuori, e il motivo nomina le variabili.
func TestRemotiDaAmbiente(t *testing.T) {
	for _, s := range variabiliRemoto {
		t.Setenv("GERBILLO_STORE_S3_"+s, "x")
		t.Setenv("GERBILLO_STORE_B2_"+s, "")
	}
	t.Setenv("GERBILLO_STORE_S3_ENDPOINT", "s3.eu-central-1.amazonaws.com")
	t.Setenv("GERBILLO_STORE_S3_SECRET_KEY", "")
	remoti, problemi := remotiDaAmbiente()
	if len(remoti) != 0 {
		t.Fatalf("remoti %v", remoti)
	}
	want := []string{"Store s3 configurato a metà: mancano GERBILLO_STORE_S3_SECRET_KEY", "Store b2 non configurato"}
	if strings.Join(problemi, "|") != strings.Join(want, "|") {
		t.Fatalf("problemi %q", problemi)
	}
	t.Setenv("GERBILLO_STORE_S3_SECRET_KEY", "y")
	if remoti, _ := remotiDaAmbiente(); remoti[storeS3] == nil {
		t.Fatal("s3 completo non configurato")
	}
}
