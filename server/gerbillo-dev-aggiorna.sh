#!/usr/bin/env bash
# Gira ogni minuto sul server (gerbillo-dev.timer), come root. ADR 0011.
# Scarica l'immagine dev, ricrea il container se è cambiata, scrive lo stato
# per /gerbillo/admin/stato e manda allarmi Telegram. Nessun input dall'esterno
# oltre all'immagine.
# Dev è un'istanza come la produzione (ADR 0028): GERBILLO_DATA è $DATI, montata in /data. A ogni
# immagine nuova si svuota, tranne config/gerbillo.yaml e secrets.yaml, e riceve i dati di prova
# dell'immagine (/prova). Le immagini di prima di ADR 0028 non hanno /prova e leggono ancora
# l'ambiente da $ENV: lo si passa finché qualche branch le costruisce.
set -uo pipefail
IMG=ghcr.io/phante/gerbillo:dev
NOME=gerbillo-dev
DIR=/srv/gerbillo-dev
ENV=/etc/gerbillo-dev.env
DATI=/var/lib/gerbillo/dev
UTENTE=65532:65532
SOGLIA_SWAP_MB=1500
# Rete propria (#44): nginx ascolta sul suo gateway per il bridge del forum di dev, e solo da lì.
# Subnet fissa, perché la scrive anche Ansible (progettodighe-server, ruolo progettodighe_it).
RETE=gerbillo-dev
SUBNET=172.30.90.0/24
mkdir -p "$DIR/stato"
# shellcheck disable=SC1090
. "$ENV"

avvisa() {
  curl -s -o /dev/null -X POST "https://api.telegram.org/bot$GERBILLO_TELEGRAM_TOKEN/sendMessage" \
    -d chat_id="$GERBILLO_TELEGRAM_CHAT_ID" --data-urlencode text="gerbillo-dev: $1"
}

# Cancella i messaggi con le password del container che sta per sparire: gli id sono nel suo log.
# Telegram rifiuta quelli già cancellati o più vecchi di 48 ore: va bene così.
cancella_password() {
  docker logs "$NOME" 2>&1 | sed -n 's/.* telegram message_id=\([0-9]*\)$/\1/p' | while read -r id; do
    curl -s -o /dev/null -X POST "https://api.telegram.org/bot$GERBILLO_TELEGRAM_TOKEN/deleteMessage" \
      -d chat_id="$GERBILLO_TELEGRAM_CHAT_ID" -d message_id="$id"
  done
}

# I dati di prova dell'immagine al posto di quelli del container di prima.
dati_di_prova() {
  docker rm -f "$NOME-prova" >/dev/null 2>&1
  docker create --name "$NOME-prova" "$IMG" >/dev/null || return 1
  rm -rf "$DATI.nuova" "$DATI.vecchia"
  if docker cp "$NOME-prova:/prova" "$DATI.nuova" >/dev/null 2>&1; then
    mkdir -p "$DATI.nuova/config"
    # La configurazione la scrive Ansible (progettodighe-server): resta fra un'immagine e l'altra.
    cp -p "$DATI/config/gerbillo.yaml" "$DATI/config/secrets.yaml" "$DATI.nuova/config/" 2>/dev/null
    chown -R "$UTENTE" "$DATI.nuova"
    chmod 0750 "$DATI.nuova" "$DATI.nuova/config" # come le crea Ansible
    [ ! -e "$DATI" ] || mv "$DATI" "$DATI.vecchia"
    mv "$DATI.nuova" "$DATI"
    rm -rf "$DATI.vecchia"
  fi
  rm -rf "$DATI.nuova"
  docker rm "$NOME-prova" >/dev/null
}

avvia() {
  cancella_password
  docker rm -f "$NOME" >/dev/null 2>&1
  dati_di_prova
  docker network inspect "$RETE" >/dev/null 2>&1 || docker network create --subnet "$SUBNET" "$RETE" >/dev/null
  docker run -d --name "$NOME" --restart unless-stopped \
    --network "$RETE" -p 127.0.0.1:8090:8080 \
    --memory 384m --memory-swap 384m --cpus 0.5 --pids-limit 256 \
    --cap-drop=ALL --security-opt no-new-privileges \
    --read-only --tmpfs /tmp:size=200m \
    --log-opt max-size=10m --log-opt max-file=2 \
    --env-file "$ENV" \
    -v "$DIR/stato:/stato:ro" -v "$DATI:/data" \
    "$IMG" >/dev/null
}

prima=$(docker image inspect -f '{{.Id}}' "$IMG" 2>/dev/null)
docker pull -q "$IMG" >/dev/null 2>&1
dopo=$(docker image inspect -f '{{.Id}}' "$IMG" 2>/dev/null)
in_uso=$(docker inspect -f '{{.Image}}' "$NOME" 2>/dev/null)
if [ -n "$dopo" ] && [ "$dopo" != "$in_uso" ]; then
  # Solo l'immagine del container vecchio: le altre dell'host non sono di gerbillo.
  avvia && [ -n "$in_uso" ] && docker rmi "$in_uso" >/dev/null 2>&1
fi

# Stato: numeri soltanto, letti dal container in sola lettura.
running=$(docker inspect -f '{{.State.Running}}' "$NOME" 2>/dev/null || echo false)
oom=$(docker inspect -f '{{.State.OOMKilled}}' "$NOME" 2>/dev/null || echo false)
restart=$(docker inspect -f '{{.RestartCount}}' "$NOME" 2>/dev/null || echo 0)
swap_mb=$(free -m | awk '/^Swap:/ {print $3}')
{
  echo "aggiornato: $(date -Is)"
  echo "container: running=$running oom_killed=$oom restart=$restart"
  docker stats --no-stream --format 'stats: cpu {{.CPUPerc}} mem {{.MemUsage}} ({{.MemPerc}})' "$NOME" 2>/dev/null
  free -m
  df -h / | tail -1
} > "$DIR/stato/stato.json.tmp" && mv "$DIR/stato/stato.json.tmp" "$DIR/stato/stato.json"

# Allarmi: solo quando la condizione cambia, per non ripetere ogni minuto.
allarme=""
[ "$running" = true ] || allarme="container fermo"
[ "$oom" = true ] && allarme="OOM kill (supera 384 MiB)"
[ "${swap_mb:-0}" -gt "$SOGLIA_SWAP_MB" ] && allarme="${allarme:+$allarme; }swap host ${swap_mb} MiB"
if [ "$allarme" != "$(cat "$DIR/ultimo-allarme" 2>/dev/null)" ]; then
  if [ -n "$allarme" ]; then avvisa "$allarme"; else avvisa "tutto ok"; fi
  printf '%s' "$allarme" > "$DIR/ultimo-allarme"
fi
