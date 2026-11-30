package main

// Store remoti degli Originali (ADR 0015, 0021, #186): s3 e b2, entrambi con API compatibile S3.
// L'elenco è chiuso nel codice; la configurazione dice solo dove stanno, con cinque chiavi per store.
// Uno store non configurato, o configurato a metà, non ferma il Backend: lo segnala la coda.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

const (
	storeS3 = "s3"
	storeB2 = "b2"
)

// storiRemoti sono gli store remoti gestiti, nell'ordine in cui si aggiungono le voci.
var storiRemoti = []string{storeS3, storeB2}

// variabiliRemoto sono le chiavi di stores.<nome>.: le prime tre in gerbillo.yaml, le chiavi
// di accesso in secrets.yaml.
var variabiliRemoto = []string{"endpoint", "bucket", "region", "access_key", "secret_key"}

// tempoRemoto è il massimo per una lettura o una scrittura: un Originale pesa al più decine di MB.
const tempoRemoto = 5 * time.Minute

type storeRemoto struct {
	nome   string
	bucket string
	client *minio.Client
}

// remotiDaConfig legge gli store remoti. Uno senza nessuna variabile o con qualcuna mancante
// resta fuori, e problemi lo spiega.
func remotiDaConfig() (map[string]*storeRemoto, []string) {
	remoti := map[string]*storeRemoto{}
	var problemi []string
	for _, nome := range storiRemoti {
		v := map[string]string{}
		var mancanti []string
		for _, s := range variabiliRemoto {
			k := "stores." + nome + "." + s
			if v[s] = cfg[k]; v[s] == "" {
				mancanti = append(mancanti, k)
			}
		}
		switch {
		case len(mancanti) == len(variabiliRemoto):
			problemi = append(problemi, fmt.Sprintf("Store %s non configurato", nome))
			continue
		case len(mancanti) > 0:
			problemi = append(problemi, fmt.Sprintf("Store %s configurato a metà: mancano %s", nome, strings.Join(mancanti, ", ")))
			continue
		}
		r, err := nuovoRemoto(nome, v["endpoint"], v["bucket"], v["region"], v["access_key"], v["secret_key"])
		if err != nil {
			problemi = append(problemi, fmt.Sprintf("Store %s: %v", nome, err))
			continue
		}
		remoti[nome] = r
	}
	return remoti, problemi
}

// nuovoRemoto prepara il client. endpoint è un host (HTTPS) o un URL http:// (minio in locale, test).
func nuovoRemoto(nome, endpoint, bucket, regione, chiave, segreto string) (*storeRemoto, error) {
	sicuro := !strings.HasPrefix(endpoint, "http://")
	host := strings.TrimPrefix(strings.TrimPrefix(endpoint, "http://"), "https://")
	c, err := minio.New(host, &minio.Options{
		Creds:  credentials.NewStaticV4(chiave, segreto, ""),
		Secure: sicuro,
		Region: regione,
		// Serve a minio-go per accettare l'header x-amz-checksum-sha256 messo da noi.
		TrailingHeaders: true,
		// Un tentativo solo: i successivi li fa la coda, a intervalli crescenti (copie.go).
		MaxRetries: 1,
	})
	if err != nil {
		return nil, err
	}
	return &storeRemoto{nome: nome, bucket: bucket, client: c}, nil
}

// tempoProva è il massimo per la prova all'avvio, che il Backend aspetta prima di rispondere.
const tempoProva = 10 * time.Second

// prova dice se lo store risponde e ha il bucket, per il messaggio di avvio.
func (r *storeRemoto) prova() error {
	ctx, annulla := context.WithTimeout(context.Background(), tempoProva)
	defer annulla()
	ok, err := r.client.BucketExists(ctx, r.bucket)
	if err == nil && !ok {
		err = fmt.Errorf("il bucket %s non esiste", r.bucket)
	}
	return err
}

func (r *storeRemoto) leggi(p string) ([]byte, error) {
	ctx, annulla := context.WithTimeout(context.Background(), tempoRemoto)
	defer annulla()
	o, err := r.client.GetObject(ctx, r.bucket, p, minio.GetObjectOptions{})
	if err != nil {
		return nil, err
	}
	defer o.Close()
	return io.ReadAll(o)
}

// scrivi carica b in p e torna nil solo se lo store conferma lo SHA-256 di b (ADR 0021): l'header
// x-amz-checksum-sha256 gli fa verificare il corpo ricevuto, e la risposta lo deve riportare.
func (r *storeRemoto) scrivi(p string, b []byte) error {
	h := sha256.Sum256(b)
	atteso := base64.StdEncoding.EncodeToString(h[:])
	ctx, annulla := context.WithTimeout(context.Background(), tempoRemoto)
	defer annulla()
	info, err := r.client.PutObject(ctx, r.bucket, p, bytes.NewReader(b), int64(len(b)), minio.PutObjectOptions{
		ContentType:  "application/octet-stream",
		UserMetadata: map[string]string{"x-amz-checksum-sha256": atteso},
		// Una PUT sola: con il multipart il checksum sarebbe delle parti, non del file.
		DisableMultipart: true,
	})
	if err != nil {
		return err
	}
	if info.ChecksumSHA256 != atteso {
		return fmt.Errorf("lo store non ha confermato lo SHA-256 (risposta %q)", info.ChecksumSHA256)
	}
	return nil
}
