#!/usr/bin/env bash
# Genera in ./dist la Gallery pubblica dai dati di test, per l'anteprima (ADR 0011, 0012),
# e in ./seme quello che serve al Backend dell'anteprima per modificare le Foto (#43):
# l'Importazione, gli indici, il Livello di arricchimento, il vocabolario e gli argomenti del build.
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
cat > "$lavoro/gerbillo.toml" <<EOF
contenuti = "$lavoro/contenuti"
[mysql]
utente = "gerbillo_ro"
password = "gerbillo"
indirizzo = "$indirizzo"
EOF
g() { "$lavoro/gerbillo" "$@"; }
g indice-entita -sito testdata/sito > "$lavoro/indice.json"
# testdata/arricchimento/ fa da Livello di arricchimento dei dati di test (#38, #39, #134).
g importa -config "$lavoro/gerbillo.toml" -indice "$lavoro/indice.json" -arricchimento testdata/arricchimento -vocabolario dati/vocabolario.yaml
# Nell'anteprima nginx serve la Gallery sotto /gerbillo/ e toglie il prefisso.
opzioni=(-base /gerbillo/ -media https://progettodighe.it/gallery/albums/ -striscia "$striscia")
g build -config "$lavoro/gerbillo.toml" -indice "$lavoro/indice.json" -arricchimento testdata/arricchimento -dist dist \
  -redazione "$lavoro/redazione.json" "${opzioni[@]}"
# Il Backend rifà lo stesso build dopo ogni modifica: stessi dati, stesse opzioni (una per riga).
rm -rf seme && mkdir seme
cp -R "$lavoro/contenuti/importazione" "$lavoro/indice.json" "$lavoro/redazione.json" seme/
cp -R testdata/arricchimento seme/arricchimento
cp dati/vocabolario.yaml seme/
printf '%s\n' "${opzioni[@]}" > seme/build.args
