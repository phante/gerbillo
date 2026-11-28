#!/usr/bin/env bash
# Avvia il Backend per i test end-to-end: gli stessi dati dell'anteprima, generati da
# scripts/anteprima-gallery.sh in dist/ e seme/ (per build identici: con GERBILLO_ALBUMS_URL
# del server finto, http://127.0.0.1:8092/albums/), sotto /gerbillo/ come dietro nginx, con
# un Repository dei contenuti nuovo a ogni avvio.
set -euo pipefail
cd "$(dirname "$0")/.."
if [ ! -f seme/indice.json ] || [ ! -f dist/index.html ]; then
  echo "mancano dist/ e seme/: lancia prima scripts/anteprima-gallery.sh" >&2
  exit 1
fi
lavoro=$(mktemp -d)
(cd backend && go build -o "$lavoro/gerbillo" .)
export GERBILLO_SEME=$PWD/seme GERBILLO_DIST=$PWD/dist \
  GERBILLO_CONTENUTI=$lavoro/contenuti GERBILLO_DIST_MODIFICHE=$lavoro/dist \
  GERBILLO_ADDR=127.0.0.1:${PORTA:-8091} GERBILLO_PREFISSO=/gerbillo/ \
  GERBILLO_URL=http://127.0.0.1:${PORTA:-8091}/gerbillo/ \
  GERBILLO_STATO_HOST=$lavoro/stato.json GERBILLO_REDAZIONE=$lavoro/redazione.json \
  GERBILLO_BASE=/gerbillo/ GERBILLO_ALBUMS_URL=http://127.0.0.1:${PORTA_MEDIA:-8092}/albums/ \
  GERBILLO_STRISCIA="anteprima locale" GERBILLO_USERS=$lavoro/users \
  GERBILLO_STORE_COPPERMINE=http://127.0.0.1:${PORTA_MEDIA:-8092}/albums/ GERBILLO_VARIANTI=$lavoro/varianti \
  GERBILLO_NOMINATIM=http://127.0.0.1:${PORTA_MEDIA:-8092}/nominatim \
  GERBILLO_VOCABOLARIO=$PWD/seme/vocabolario.yaml GERBILLO_STATE=$lavoro/state
# Il link di accesso va nel log (senza Telegram): lo legge e2e/accesso.ts.
exec "$lavoro/gerbillo" serve 2> >(tee e2e/.avvio.log >&2)
