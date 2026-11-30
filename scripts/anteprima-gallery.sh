#!/usr/bin/env bash
# Genera in ./prova i dati di prova: un GERBILLO_DATA completo (ADR 0028), con il Repository dei
# contenuti (Importazione dei dati di test e testdata/arricchimento), la Gallery pubblica in dist/,
# gli indici in cache/, le copie locali degli Originali e config/groups.yaml e vocabulary.yaml.
# Manca solo config/gerbillo.yaml (e secrets.yaml): lo scrive chi avvia l'istanza (e2e/avvia.sh,
# il server per dev).
# Richiede un MySQL con testdata/coppermine.sql.gz caricato e l'utente gerbillo_ro.
#
# Uso: scripts/anteprima-gallery.sh [host:porta MySQL] [striscia]
# MEDIA è l'URL di albums/ da cui si leggono gli Originali e le immagini della Gallery (di default
# quello pubblico di Coppermine); IMPRONTE il file delle impronte già calcolate (vuoto: si
# calcolano scaricando i file, #139).
set -euo pipefail
cd "$(dirname "$0")/.."
indirizzo=${1:-}
striscia=${2:-anteprima locale}
media=${MEDIA:-https://progettodighe.it/gallery/albums/}
impronte=${IMPRONTE-testdata/impronte.tsv}
lavoro=$(mktemp -d)
trap 'rm -rf "$lavoro"' EXIT

(cd backend && CGO_ENABLED=0 go build -tags nodynamic,migrazione -o "$lavoro/gerbillo" .)
d=$PWD/prova
rm -rf "$d" && mkdir -p "$d/config" "$d/cache" "$d/contents"
# Nell'anteprima nginx serve la Gallery sotto /gerbillo/ e toglie il prefisso.
cat > "$d/config/gerbillo.yaml" <<FINE
base: /gerbillo/
albums_url: $media
banner: "$striscia"
stores:
  coppermine: $media
mysql:
  user: gerbillo_ro
  addr: "$indirizzo"
  socket: /var/run/mysqld/mysqld.sock
FINE
(umask 077 && printf 'mysql:\n  password: gerbillo\n' > "$d/config/secrets.yaml")
cp testdata/config/groups.yaml "$d/config/"
cp dati/vocabolario.yaml "$d/config/vocabulary.yaml"
# testdata/arricchimento/ è il Livello di arricchimento dei dati di test (#38, #39, #134); le
# Entità della Gallery stanno fuori dal Livello (ADR 0018).
cp -R testdata/arricchimento "$d/contents/arricchimento"
mv "$d/contents/arricchimento/entita" "$d/contents/entita"
# Le copie locali di prova degli Originali (#186).
cp -R testdata/originals "$d/originals"

export GERBILLO_DATA=$d
g() { "$lavoro/gerbillo" "$@"; }
g indice-entita -sito testdata/sito > "$d/cache/indice.json"
g importa ${impronte:+-impronte "$impronte"}
git -C "$d/contents" -c user.name=gerbillo -c user.email=gerbillo@localhost add entita arricchimento
git -C "$d/contents" -c user.name=gerbillo -c user.email=gerbillo@localhost commit -qm "anteprima: Entità e Livello di arricchimento da testdata/arricchimento"
g build -redazione "$d/cache/redazione.json"
# La configurazione è di chi avvia l'istanza.
rm "$d/config/gerbillo.yaml" "$d/config/secrets.yaml"
