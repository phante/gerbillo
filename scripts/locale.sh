#!/usr/bin/env bash
# Gerbillo in locale sul Mac, con i dati di test, per provare prima di PR e push (ADR 0017).
#   data      MySQL con testdata/ (scripts/mysql-locale.sh), poi dist/ e seme/ come il job test
#             della CI: immagini e impronte dal server finto (e2e/media-finto.mjs). Va rifatto
#             quando cambiano testdata/ o il build.
#   start     il Backend su http://127.0.0.1:8091/gerbillo/, per le prove a mano. Air lo
#             ricompila e lo riavvia a ogni modifica di backend/ (Go, HTML, CSS, JS), con dati
#             di test nuovi; il link «accesso:» nel log resta lo stesso fino a Ctrl-C, e così la
#             sessione nel browser. La pagina d'accesso è quella della produzione: il pulsante
#             del forum (che senza bridge non fa entrare) e la mail, con la casella vera:
#             GERBILLO_SMTP_* in .env, le stesse dell'anteprima (/etc/gerbillo-dev.env). Per
#             provare, chiedi il link per gallery@progettodighe.it.
#   verify    gli stessi controlli del job test della CI (.github/workflows/anteprima.yml).
#             Playwright avvia un Backend suo su 8093, con dati nuovi, e lo spegne alla fine:
#             start può restare acceso. Il server finto delle immagini (8092) è in comune.
# Con mise: mise run data | start | verify.
set -euo pipefail
cd "$(dirname "$0")/.."
# mise carica .env, che può puntare alla produzione (GERBILLO_SSH_HOST, password vere): qui
# valgono solo i dati di test, quindi via tutte le GERBILLO_*, tranne la casella della mail.
while read -r v; do unset "$v"; done < <(compgen -e | grep '^GERBILLO_' | grep -v '^GERBILLO_SMTP_' || true)

# Il server finto, se non è già acceso (per esempio da Playwright).
finto() {
  curl -sf -o /dev/null http://127.0.0.1:8092/albums/ && return
  node e2e/media-finto.mjs & finto=$!
  trap 'kill $finto 2>/dev/null' EXIT
}

case "${1:-}" in
data)
  scripts/mysql-locale.sh
  finto
  GERBILLO_ALBUMS_URL=http://127.0.0.1:8092/albums/ GERBILLO_STORE_COPPERMINE=http://127.0.0.1:8092/albums/ \
    GERBILLO_CHECKSUMS= scripts/anteprima-gallery.sh 127.0.0.1:3306
  ;;
start)
  # Senza dati di test (o con un seme/ di prima degli Utenti, #140) li genera.
  [ -f seme/users/groups.yaml ] && [ -f dist/index.html ] || "$0" data
  finto
  echo "Backend: http://127.0.0.1:8091/gerbillo/ (il link di accesso è la riga «accesso:» qui sotto)"
  [ -n "${GERBILLO_SMTP_HOST:-}" ] || echo "senza GERBILLO_SMTP_* in .env l'accesso via mail non compare" >&2
  # Cache e token restano gli stessi fra i riavvii di Air: le sessioni nel browser non scadono.
  GERBILLO_CACHE=$(mktemp -d) GERBILLO_PREVIEW_TOKEN=$(openssl rand -hex 24) GERBILLO_BIN=tmp/air/gerbillo \
    GERBILLO_FORUM_LOGIN='https://progettodighe.it/forum/ucp.php?mode=login' PORTA=8091 air
  ;;
verify)
  # Come la CI: senza mail vera.
  unset GERBILLO_SMTP_HOST
  (cd backend
    go vet ./...
    go vet -tags migrazione ./...
    staticcheck ./...
    staticcheck -tags migrazione ./...
    go test -race ./...
    go test -race -tags migrazione ./...
    # Serve il MySQL di «data» acceso (#133).
    GERBILLO_TEST_MYSQL_ADDR=127.0.0.1:3306 go test -run TestSincronizzaDump ./...)
  php ext/gerbillo/bridge/tests/utente_test.php
  (cd e2e
    [ -d node_modules ] || npm ci
    npx playwright install chromium
    npx playwright test)
  ;;
*)
  echo "uso: scripts/locale.sh data | start | verify" >&2
  exit 2
  ;;
esac
