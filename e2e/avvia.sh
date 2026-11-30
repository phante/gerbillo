#!/usr/bin/env bash
# Avvia il Backend per i test end-to-end: gli stessi dati dell'anteprima, generati da
# scripts/anteprima-gallery.sh in prova/ (per build identici: con MEDIA del server finto,
# http://127.0.0.1:8092/albums/), copiati in un GERBILLO_DATA nuovo a ogni avvio (ADR 0028), sotto
# /gerbillo/ come dietro nginx. Con GERBILLO_BIN usa quel binario invece di compilarlo (lo compila
# Air, in scripts/locale.sh start). Con DATI usa quella cartella, e la riempie solo se è vuota: Air
# la tiene fra i riavvii, con le modifiche e le sessioni. CONFIG sono righe in più per
# gerbillo.yaml, SEGRETI il contenuto di secrets.yaml. Il log va in e2e/.avvio-<porta>.log.
set -euo pipefail
cd "$(dirname "$0")/.."
if [ ! -f prova/cache/indice.json ] || [ ! -f prova/config/groups.yaml ] || [ ! -f prova/dist/index.html ]; then
  echo "mancano i dati di prova in prova/: lancia prima mise run data (scripts/locale.sh data)" >&2
  exit 1
fi
lavoro=$(mktemp -d)
bin=${GERBILLO_BIN:-$lavoro/gerbillo}
[ -n "${GERBILLO_BIN:-}" ] || (cd backend && go build -o "$bin" .)
export GERBILLO_DATA=${DATI:-$lavoro/dati}
if [ ! -f "$GERBILLO_DATA/config/groups.yaml" ]; then
  rmdir "$GERBILLO_DATA" 2>/dev/null || true
  # Sul Mac cp -c clona i file (APFS) senza copiarli: i dati di prova sono centinaia di MB.
  cp -Rc prova "$GERBILLO_DATA" 2>/dev/null || cp -R prova "$GERBILLO_DATA"
fi
porta=${PORTA:-8091} media=http://127.0.0.1:${PORTA_MEDIA:-8092}
cat > "$GERBILLO_DATA/config/gerbillo.yaml" <<FINE
addr: 127.0.0.1:$porta
prefix: /gerbillo/
url: http://127.0.0.1:$porta/gerbillo/
base: /gerbillo/
albums_url: $media/albums/
banner: anteprima locale
stores:
  coppermine: $media/albums/
nominatim: $media/nominatim
host_status: $lavoro/stato.json
${CONFIG:-}
FINE
if [ -n "${SEGRETI:-}" ]; then
  (umask 077 && printf '%s\n' "$SEGRETI" > "$GERBILLO_DATA/config/secrets.yaml")
fi
# Il link di accesso va nel log (senza Telegram): lo legge e2e/accesso.ts.
exec "$bin" serve 2> >(tee "e2e/.avvio-$porta.log" >&2)
