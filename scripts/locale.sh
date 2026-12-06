#!/usr/bin/env bash
# Gerbillo in locale sul Mac, con i dati di test, per provare prima di PR e push (ADR 0017).
#   data      MySQL con testdata/ (scripts/mysql-locale.sh), poi i dati di prova in prova/ come il
#             job test della CI: immagini e impronte dal server finto (e2e/media-finto.mjs). Va
#             rifatto quando cambiano testdata/ o il build.
#   start     il Backend su http://127.0.0.1:8091/gerbillo/, per le prove a mano. Air lo
#             ricompila e lo riavvia a ogni modifica di backend/ (Go, HTML, CSS, JS), con dati
#             di test nuovi; il link «accesso:» nel log resta lo stesso fino a Ctrl-C, e così la
#             sessione nel browser. La pagina d'accesso è quella della produzione: il pulsante
#             del forum (che senza bridge non fa entrare) e la mail, con la casella vera:
#             GERBILLO_SMTP_* in .env, le stesse dell'anteprima. Le legge solo questo script, che
#             le scrive nella config/ del Backend (ADR 0028). Per provare, chiedi il link per
#             gallery@progettodighe.it.
#   forum     il Backend su 8091 con il bridge verso un phpBB vero su 8095 (scripts/forum-locale.sh):
#             si entra dal forum con gli utenti di prova. Senza Air: si riavvia a mano.
#   verify    gli stessi controlli del job test della CI (.github/workflows/anteprima.yml).
#             Playwright avvia un Backend suo su 8093, con dati nuovi, e lo spegne alla fine:
#             start può restare acceso. Il server finto delle immagini (8092) è in comune.
# Con mise: mise run data | start | forum | verify.
set -euo pipefail
cd "$(dirname "$0")/.."
# Il Backend legge solo GERBILLO_DATA, che scrive e2e/avvia.sh: via quella di un .env vecchio.
unset GERBILLO_DATA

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
  MEDIA=http://127.0.0.1:8092/albums/ IMPRONTE= scripts/anteprima-gallery.sh 127.0.0.1:3306
  ;;
start)
  # Senza dati di prova (o con quelli di prima di ADR 0028) li genera.
  [ -f prova/config/groups.yaml ] && [ -f prova/dist/index.html ] || "$0" data
  finto
  echo "Backend: http://127.0.0.1:8091/gerbillo/ (il link di accesso è la riga «accesso:» qui sotto)"
  [ -n "${GERBILLO_SMTP_HOST:-}" ] || echo "senza GERBILLO_SMTP_* in .env l'accesso via mail non compare" >&2
  # Dati e token restano gli stessi fra i riavvii di Air: le sessioni nel browser non scadono.
  config="forum_login: 'https://progettodighe.it/forum/ucp.php?mode=login'"
  segreti="preview_token: $(openssl rand -hex 24)"
  if [ -n "${GERBILLO_SMTP_HOST:-}" ]; then
    config+=$'\n'"smtp: {host: '$GERBILLO_SMTP_HOST', port: '$GERBILLO_SMTP_PORT', user: '$GERBILLO_SMTP_USER', from: '$GERBILLO_SMTP_FROM'}"
    segreti+=$'\n'"smtp: {password: '$GERBILLO_SMTP_PASSWORD'}"
  fi
  DATI=$(mktemp -d) CONFIG=$config SEGRETI=$segreti GERBILLO_BIN=tmp/air/gerbillo PORTA=8091 air
  ;;
forum)
  # Il Backend con il bridge su un phpBB vero (scripts/forum-locale.sh): si entra dal forum, con
  # gli utenti di prova. Senza Air: si riavvia a mano.
  [ -f prova/config/groups.yaml ] && [ -f prova/dist/index.html ] || "$0" data
  finto
  scripts/forum-locale.sh & forum=$!
  trap 'kill $forum ${finto:-} 2>/dev/null' EXIT
  until curl -sf -o /dev/null http://127.0.0.1:8095/; do sleep 1; done
  echo "Backend: http://127.0.0.1:8091/gerbillo/admin/ (entra prima dal forum)"
  CONFIG="bridge: http://127.0.0.1:8095/app.php/gerbillo/utente
forum_cookie: phpbb3_locale
forum_login: 'http://127.0.0.1:8095/ucp.php?mode=login'" PORTA=8091 e2e/avvia.sh
  ;;
verify)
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
  echo "uso: scripts/locale.sh data | start | forum | verify" >&2
  exit 2
  ;;
esac
