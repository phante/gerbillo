#!/usr/bin/env bash
# Avvia il Backend per i test end-to-end: gli stessi dati dell'anteprima, generati da
# scripts/anteprima-gallery.sh in dist/ e seme/ (per build identici: con GERBILLO_ALBUMS_URL
# del server finto, http://127.0.0.1:8092/albums/), sotto /gerbillo/ come dietro nginx, con
# un Repository dei contenuti nuovo a ogni avvio. Con GERBILLO_BIN usa quel binario invece di
# compilarlo (lo compila Air, in scripts/locale.sh start). Il log va in e2e/.avvio-<porta>.log.
set -euo pipefail
cd "$(dirname "$0")/.."
if [ ! -f seme/indice.json ] || [ ! -f seme/users/groups.yaml ] || [ ! -f dist/index.html ]; then
  echo "mancano dist/ e seme/: lancia prima mise run data (scripts/locale.sh data)" >&2
  exit 1
fi
lavoro=$(mktemp -d)
bin=${GERBILLO_BIN:-$lavoro/gerbillo}
[ -n "${GERBILLO_BIN:-}" ] || (cd backend && go build -o "$bin" .)
export GERBILLO_SEED=$PWD/seme GERBILLO_DIST=$PWD/dist \
  GERBILLO_CONTENTS=$lavoro/contenuti GERBILLO_DIST_EDITS=$lavoro/dist \
  GERBILLO_ADDR=127.0.0.1:${PORTA:-8091} GERBILLO_PREFIX=/gerbillo/ \
  GERBILLO_URL=http://127.0.0.1:${PORTA:-8091}/gerbillo/ \
  GERBILLO_HOST_STATUS=$lavoro/stato.json GERBILLO_EDITORIAL_INDEX=$lavoro/redazione.json \
  GERBILLO_BASE=/gerbillo/ GERBILLO_ALBUMS_URL=http://127.0.0.1:${PORTA_MEDIA:-8092}/albums/ \
  GERBILLO_BANNER="anteprima locale" GERBILLO_USERS=$lavoro/users \
  GERBILLO_STORE_COPPERMINE=http://127.0.0.1:${PORTA_MEDIA:-8092}/albums/ GERBILLO_VARIANTS=$lavoro/varianti \
  GERBILLO_NOMINATIM=http://127.0.0.1:${PORTA_MEDIA:-8092}/nominatim \
  GERBILLO_VOCABULARY=$PWD/seme/vocabolario.yaml GERBILLO_STATE=$lavoro/state \
  GERBILLO_STORE_GERBILLO=$lavoro/originals
# Il link di accesso va nel log (senza Telegram): lo legge e2e/accesso.ts.
exec "$bin" serve 2> >(tee "e2e/.avvio-${PORTA:-8091}.log" >&2)
