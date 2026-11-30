# Immagine dell'anteprima dev (ADR 0011), con il codice di Migrazione (ADR 0020, #132): un solo binario, più git per i commit della
# modifica delle Foto nel Repository dei contenuti (#43).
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
# I dati di prova (ADR 0028) li genera il workflow prima del build (scripts/anteprima-gallery.sh).
# Non li legge il Backend: il timer del server li copia in GERBILLO_DATA a ogni immagine nuova.
COPY prova/ /prova/
# Il container gira con la radice in sola lettura: git scrive la sua configurazione in /tmp.
ENV HOME=/tmp
# GERBILLO_DATA è la cartella dell'istanza sul server, montata qui; la configurazione sta nella
# sua config/ (ADR 0028).
ENV GERBILLO_DATA=/data
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/gerbillo", "serve"]
