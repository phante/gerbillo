# Immagine dell'anteprima dev (ADR 0011), con il codice di Migrazione (ADR 0020, #132): un solo binario, più git per i commit della
# modifica delle Foto nel Repository dei contenuti, che il Backend crea in /tmp (#43).
FROM golang:1.27-alpine AS build
ARG BRANCH=locale
ARG COMMIT=sconosciuto
WORKDIR /src
COPY backend/ .
RUN CGO_ENABLED=0 go build -trimpath -tags nodynamic,migrazione \
    -ldflags "-s -w -X main.branch=${BRANCH} -X main.commit=${COMMIT}" -o /gerbillo .

FROM alpine:3.22
RUN apk add --no-cache git
COPY --from=build /gerbillo /gerbillo
# La Gallery pubblica e il seme li genera il workflow prima del build (scripts/anteprima-gallery.sh).
COPY dist/ /dist/
COPY seme/ /seme/
# Il container gira con la radice in sola lettura: git scrive la sua configurazione in /tmp.
ENV HOME=/tmp
# Configurazione dell'anteprima (#131, .env.esempio). GERBILLO_BASE e GERBILLO_ALBUMS_URL sono
# quelle di scripts/anteprima-gallery.sh: il Backend rifà lo stesso build dopo ogni modifica.
ARG STRISCIA=""
ENV GERBILLO_URL=https://dev.progettodighe.it/gerbillo/ \
    GERBILLO_DIST=/dist GERBILLO_SEED=/seme \
    GERBILLO_CONTENTS=/tmp/contenuti GERBILLO_DIST_EDITS=/tmp/dist GERBILLO_EDITORIAL_INDEX=/tmp/redazione.json \
    GERBILLO_HOST_STATUS=/stato/stato.json GERBILLO_USERS=/tmp/users \
    GERBILLO_STORE_COPPERMINE=https://progettodighe.it/gallery/albums/ GERBILLO_VARIANTS=/tmp/varianti \
    GERBILLO_CACHE=/tmp/cache GERBILLO_STATE=/tmp/state GERBILLO_STORE_GERBILLO=/tmp/originals GERBILLO_VOCABULARY=/seme/vocabolario.yaml \
    GERBILLO_BASE=/gerbillo/ GERBILLO_ALBUMS_URL=https://progettodighe.it/gallery/albums/ \
    GERBILLO_BANNER="${STRISCIA}"
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/gerbillo", "serve"]
