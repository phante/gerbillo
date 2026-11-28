// Server finto dei file di Coppermine per i test end-to-end: al posto di progettodighe.it,
// che la CI non deve interrogare (#93). A ogni percorso risponde con lo stesso PNG nero di
// 681 × 1024 px, valido: la scheda ne legge dimensioni e peso, e «Rigenera le Varianti» (#138)
// lo decodifica. Nella CI l'Importazione dei test ne calcola le impronte (anteprima.yml).
import http from 'node:http';
import zlib from 'node:zlib';

function chunk(tipo, dati) {
  const lun = Buffer.alloc(4);
  lun.writeUInt32BE(dati.length);
  const td = Buffer.concat([Buffer.from(tipo), dati]);
  const crc = Buffer.alloc(4);
  crc.writeUInt32BE(zlib.crc32(td));
  return Buffer.concat([lun, td, crc]);
}

const ihdr = Buffer.alloc(13);
ihdr.writeUInt32BE(681, 0);
ihdr.writeUInt32BE(1024, 4);
ihdr[8] = 8; // 8 bit per canale, RGB, il resto a zero
ihdr[9] = 2;
// Ogni riga: il byte del filtro (0) e 681 pixel RGB neri.
const righe = zlib.deflateSync(Buffer.alloc((681 * 3 + 1) * 1024));
const png = Buffer.concat([
  Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
  chunk('IHDR', ihdr),
  chunk('IDAT', righe),
  chunk('IEND', Buffer.alloc(0)),
]);

const porta = Number(process.env.PORTA_MEDIA || 8092);
// Anche Nominatim finto (#62): i test e la CI non chiamano quello vero.
const valtellina = JSON.stringify({ address: { county: 'Provincia di Sondrio', state: 'Lombardia', country: 'Italia' } });
http.createServer((req, res) => {
  if (req.url.startsWith('/nominatim/reverse')) {
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(valtellina);
    return;
  }
  res.writeHead(200, { 'Content-Type': 'image/png', 'Content-Length': png.length });
  res.end(req.method === 'HEAD' ? undefined : png);
}).listen(porta, '127.0.0.1');
