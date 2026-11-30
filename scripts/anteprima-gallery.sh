#!/usr/bin/env bash
# Genera in ./dist la Gallery pubblica dai dati di test, per l'anteprima (ADR 0011, 0012),
# e in ./seme quello che serve al Backend dell'anteprima per modificare le Foto (#43):
# l'Importazione, gli indici, il Livello di arricchimento e il vocabolario.
# Richiede un MySQL con testdata/coppermine.sql.gz caricato e l'utente gerbillo_ro.
# Le immagini puntano agli albums/ pubblici di Coppermine: le Varianti non ci sono ancora.
#
# Uso: scripts/anteprima-gallery.sh [host:porta MySQL] [testo della striscia]
set -euo pipefail
cd "$(dirname "$0")/.."
indirizzo=${1:-}
striscia=${2:-anteprima locale}
lavoro=$(mktemp -d)
trap 'rm -rf "$lavoro"' EXIT

(cd backend && CGO_ENABLED=0 go build -tags nodynamic,migrazione -o "$lavoro/gerbillo" .)
# La configurazione è nell'ambiente (#131). Senza host:porta, il socket locale di MySQL.
# Le impronte degli Originali vengono da testdata/impronte.tsv; solo quelle che mancano si
# calcolano scaricando il file (#139, scripts/impronte-testdata.py).
export GERBILLO_CONTENTS="$lavoro/contenuti" GERBILLO_INDEX="$lavoro/indice.json" GERBILLO_DIST=dist \
  GERBILLO_MYSQL_USER=gerbillo_ro GERBILLO_MYSQL_PASSWORD=gerbillo \
  GERBILLO_MYSQL_ADDR="$indirizzo" GERBILLO_MYSQL_SOCKET=/var/run/mysqld/mysqld.sock \
  GERBILLO_VOCABULARY=dati/vocabolario.yaml \
  GERBILLO_CHECKSUMS="${GERBILLO_CHECKSUMS-testdata/impronte.tsv}" \
  GERBILLO_STORE_COPPERMINE="${GERBILLO_STORE_COPPERMINE:-https://progettodighe.it/gallery/albums/}" \
  GERBILLO_ENRICHMENT=testdata/arricchimento
# Nell'anteprima nginx serve la Gallery sotto /gerbillo/ e toglie il prefisso. Gli stessi valori
# stanno nel Dockerfile, perché il Backend rifaccia lo stesso build dopo ogni modifica; gli e2e
# passano GERBILLO_ALBUMS_URL del server finto (e2e/media-finto.mjs).
export GERBILLO_BASE=/gerbillo/ GERBILLO_ALBUMS_URL="${GERBILLO_ALBUMS_URL:-https://progettodighe.it/gallery/albums/}" \
  GERBILLO_BANNER="$striscia"
g() { "$lavoro/gerbillo" "$@"; }
g indice-entita -sito testdata/sito > "$lavoro/indice.json"
# testdata/arricchimento/ fa da Livello di arricchimento dei dati di test (#38, #39, #134).
g importa
g build -redazione "$lavoro/redazione.json"
# Il Backend rifà lo stesso build dopo ogni modifica: stessi dati.
rm -rf seme && mkdir seme
cp -R "$lavoro/contenuti/importazione" "$lavoro/indice.json" "$lavoro/redazione.json" seme/
cp -R testdata/arricchimento seme/arricchimento
# Le copie locali di prova degli Originali (#186): il Backend le porta in GERBILLO_STORE_GERBILLO.
cp -R testdata/originals seme/originals
cp dati/vocabolario.yaml seme/
cp -R testdata/users seme/users
