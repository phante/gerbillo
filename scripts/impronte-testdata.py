#!/usr/bin/env python3
"""Ricalcola testdata/impronte.tsv: lo sha256 degli Originali delle Foto di testdata (#139).

L'Importazione dell'anteprima e della CI lo usa come cache (importa -impronte), per non
scaricare da progettodighe.it migliaia di file a ogni build. Si rilancia solo quando cambia
testdata/coppermine.sql.gz, dopo scripts/anteprima-gallery.sh (legge prova/contents/importazione/foto/).
Scarica i file uno per uno, 4 alla volta, senza salvarli.

Uso: python3 -I scripts/impronte-testdata.py
"""
import concurrent.futures as cf
import hashlib
import pathlib
import sys
import urllib.parse
import urllib.request

BASE = "https://progettodighe.it/gallery/albums/"
radice = pathlib.Path(__file__).resolve().parent.parent
percorsi = set()
for p in (radice / "prova" / "contents" / "importazione" / "foto").glob("*.yaml"):
    fp = fn = None
    for riga in p.read_text(encoding="utf-8").splitlines():
        s = riga.strip()
        if s.startswith("filepath:"):
            fp = s.split(":", 1)[1].strip().strip('"').strip("'")
        elif s.startswith("filename:"):
            fn = s.split(":", 1)[1].strip().strip('"').strip("'")
    if fp is not None and fn:
        percorsi.add(fp + fn)


def impronta(percorso):
    url = BASE + "/".join(urllib.parse.quote(x) for x in percorso.split("/"))
    req = urllib.request.Request(url, headers={"User-Agent": "gerbillo-impronte-testdata"})
    try:
        with urllib.request.urlopen(req, timeout=60) as r:
            h = hashlib.sha256()
            while b := r.read(1 << 16):
                h.update(b)
            return percorso, h.hexdigest(), None
    except Exception as e:  # noqa: BLE001 - un file che manca resta fuori, come nell'Importazione
        return percorso, None, str(e)


righe, mancanti = [], []
with cf.ThreadPoolExecutor(4) as ex:
    for i, (p, h, err) in enumerate(ex.map(impronta, sorted(percorsi)), 1):
        if h:
            righe.append(f"{p}\t{h}")
        else:
            mancanti.append(f"{p}\t{err}")
        if i % 1000 == 0:
            print(f"{i}/{len(percorsi)}", file=sys.stderr, flush=True)
intestazione = "# Dato di test: sha256 degli Originali di testdata, da scripts/impronte-testdata.py (#139).\n"
(radice / "testdata" / "impronte.tsv").write_text(intestazione + "\n".join(righe) + "\n", encoding="utf-8")
print(f"{len(righe)} impronte, {len(mancanti)} file non letti", file=sys.stderr)
for m in mancanti:
    print(m, file=sys.stderr)
