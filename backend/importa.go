package main

//lint:file-ignore U1000 senza il tag migrazione il lettore aspetta la Sincronizzazione (#133)

// Lettore di Coppermine (G1, #9): query, campi e regola di encoding, senza tag perché servono
// anche alla Sincronizzazione (ADR 0020). Il comando importa sta in migrazione_importa.go.

import (
	"database/sql"
	"errors"
	"fmt"
	"html"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"gopkg.in/yaml.v3"
)

// configMySQL è il MySQL di Coppermine, dall'ambiente (#131).
type configMySQL struct {
	utente, password string
	socket           string // socket locale sul server; con ssh è quello remoto
	indirizzo        string // host:porta TCP al posto del socket (MySQL di GitHub Actions per l'anteprima)
	dbGallery        string
	dbForum          string
	ssh              string // facoltativo: dal Mac il socket del server arriva da un tunnel (es. ubuntu@prdi.it)
}

func leggiConfigMySQL(a *ambiente) configMySQL {
	c := configMySQL{utente: a.serve("GERBILLO_MYSQL_USER"), password: a.serve("GERBILLO_MYSQL_PASSWORD"),
		socket: os.Getenv("GERBILLO_MYSQL_SOCKET"), indirizzo: os.Getenv("GERBILLO_MYSQL_ADDR"),
		dbGallery: envOr("GERBILLO_MYSQL_DB_GALLERY", "progettodighe_it_gallery"),
		dbForum:   envOr("GERBILLO_MYSQL_DB_FORUM", "progettodighe_it_forum"), ssh: os.Getenv("GERBILLO_SSH_HOST")}
	if c.socket == "" && c.indirizzo == "" {
		a.mancanti = append(a.mancanti, "GERBILLO_MYSQL_SOCKET o GERBILLO_MYSQL_ADDR")
	}
	return c
}

// apri si collega al MySQL, con il tunnel ssh se c'è. chiudi chiude connessione e tunnel.
func (c configMySQL) apri() (db *sql.DB, chiudi func(), err error) {
	sock, chiudiTunnel := c.socket, func() {}
	if c.ssh != "" && c.indirizzo == "" {
		if sock, chiudiTunnel, err = tunnel(c.ssh, sock); err != nil {
			return nil, nil, err
		}
	}
	cfg := mysql.NewConfig()
	cfg.User, cfg.Passwd, cfg.Net, cfg.Addr = c.utente, c.password, "unix", sock
	if c.indirizzo != "" {
		cfg.Net, cfg.Addr = "tcp", c.indirizzo
	}
	if db, err = sql.Open("mysql", cfg.FormatDSN()); err != nil {
		chiudiTunnel()
		return nil, nil, err
	}
	return db, func() { db.Close(); chiudiTunnel() }, nil
}

// tunnel inoltra il socket MySQL del server su un socket locale con ssh -L.
func tunnel(host, remoto string) (string, func(), error) {
	dir, err := os.MkdirTemp("", "gerbillo-ssh")
	if err != nil {
		return "", nil, err
	}
	locale := filepath.Join(dir, "mysql.sock")
	cmd := exec.Command("ssh", "-N", "-o", "ExitOnForwardFailure=yes", "-L", locale+":"+remoto, host)
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		os.RemoveAll(dir)
		return "", nil, err
	}
	chiudi := func() { cmd.Process.Kill(); cmd.Wait(); os.RemoveAll(dir) }
	for range 150 {
		if _, err := os.Stat(locale); err == nil {
			return locale, chiudi, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	chiudi()
	return "", nil, fmt.Errorf("tunnel ssh verso %s non pronto", host)
}

// rigaFoto contiene i byte grezzi delle colonne ammesse di cpg1410_pictures.
// Mai IP né guest_token: le colonne lette sono solo queste.
type rigaFoto struct {
	pid, aid, width, height, owner int
	ctime                          int64
	approved                       string
	filepath, filename             []byte
	titolo, descrizione, keywords  []byte
	user1, user2, user3            []byte
}

type datiCoppermine struct {
	foto      []rigaFoto
	exif      map[int]string // pid → DateTimeOriginal
	utenti    map[int]string // user_id → username
	album     albumCoppermine
	riservati map[int]int // aid degli album non pubblici → visibility (diversa da 0)
}

// albumCoppermine è il contenuto di importazione/album.yaml: l'input della Mappatura (G2).
type albumCoppermine struct {
	Album     map[int]albumYAML     `yaml:"album"`
	Categorie map[int]categoriaYAML `yaml:"categorie"`
}

type albumYAML struct {
	Categoria int    `yaml:"categoria"` // da 10000 in su: User galleries (10000 + owner)
	Foto      int    `yaml:"foto"`
	Title     string `yaml:"title"`
}

type categoriaYAML struct {
	Nome   string `yaml:"nome"`
	Parent int    `yaml:"parent"`
}

func leggiCoppermine(db *sql.DB, gallery, forum string) (*datiCoppermine, error) {
	d := &datiCoppermine{exif: map[int]string{}, utenti: map[int]string{}}
	// BINARY: i byte così come sono, senza conversioni del driver (latin1 con UTF-8 dentro).
	r, err := db.Query(`SELECT pid, aid, pwidth, pheight, owner_id, ctime, approved,
		BINARY filepath, BINARY filename, BINARY title, BINARY caption, BINARY keywords,
		BINARY user1, BINARY user2, BINARY user3
		FROM ` + gallery + `.cpg1410_pictures ORDER BY pid`)
	if err != nil {
		return nil, err
	}
	for r.Next() {
		var f rigaFoto
		if err := r.Scan(&f.pid, &f.aid, &f.width, &f.height, &f.owner, &f.ctime, &f.approved,
			&f.filepath, &f.filename, &f.titolo, &f.descrizione, &f.keywords,
			&f.user1, &f.user2, &f.user3); err != nil {
			return nil, err
		}
		d.foto = append(d.foto, f)
	}
	if err := r.Err(); err != nil {
		return nil, err
	}
	d.foto = soloApprovate(d.foto)
	r, err = db.Query(`SELECT pid, BINARY exifData FROM ` + gallery + `.cpg1410_exif`)
	if err != nil {
		return nil, err
	}
	for r.Next() {
		var pid int
		var b []byte
		if err := r.Scan(&pid, &b); err != nil {
			return nil, err
		}
		if v := dataExif(b); v != "" {
			d.exif[pid] = v
		}
	}
	if err := r.Err(); err != nil {
		return nil, err
	}
	r, err = db.Query(`SELECT user_id, username FROM ` + forum + `.phpbb_users`)
	if err != nil {
		return nil, err
	}
	for r.Next() {
		var id int
		var nome string
		if err := r.Scan(&id, &nome); err != nil {
			return nil, err
		}
		d.utenti[id] = html.UnescapeString(nome) // phpBB salva lo username escapato
	}
	if err := r.Err(); err != nil {
		return nil, err
	}
	return d, leggiAlbum(db, gallery, d)
}

// soloApprovate toglie le Foto in attesa di approvazione su Coppermine: durante la convivenza
// (ADR 0009) non vanno esportate. In dubbio non si pubblica: passa solo "YES".
func soloApprovate(foto []rigaFoto) []rigaFoto {
	return slices.DeleteFunc(foto, func(f rigaFoto) bool { return f.approved != "YES" })
}

func leggiAlbum(db *sql.DB, gallery string, d *datiCoppermine) error {
	d.album = albumCoppermine{Album: map[int]albumYAML{}, Categorie: map[int]categoriaYAML{}}
	d.riservati = map[int]int{}
	foto := map[int]int{}
	for _, f := range d.foto {
		foto[f.aid]++
	}
	r, err := db.Query(`SELECT aid, category, visibility, BINARY title FROM ` + gallery + `.cpg1410_albums`)
	if err != nil {
		return err
	}
	for r.Next() {
		var aid, cat, vis int
		var t []byte
		if err := r.Scan(&aid, &cat, &vis, &t); err != nil {
			return err
		}
		titolo, _ := decodifica(t)
		d.album.Album[aid] = albumYAML{cat, foto[aid], titolo}
		if vis != 0 {
			d.riservati[aid] = vis
		}
	}
	if err := r.Err(); err != nil {
		return err
	}
	r, err = db.Query(`SELECT cid, parent, BINARY name FROM ` + gallery + `.cpg1410_categories`)
	if err != nil {
		return err
	}
	for r.Next() {
		var cid, parent int
		var n []byte
		if err := r.Scan(&cid, &parent, &n); err != nil {
			return err
		}
		nome, _ := decodifica(n)
		d.album.Categorie[cid] = categoriaYAML{nome, parent}
	}
	return r.Err()
}

// exifData è un array PHP serializzato e piatto. Se ne legge solo DateTimeOriginal:
// numero di serie e altri campi identificativi non escono mai di qui. Coppermine
// non salva il GPS, quindi non c'è nulla da portare per la Vista per mappa.
var reDataExif = regexp.MustCompile(`s:16:"DateTimeOriginal";s:\d+:"([^"]*)"`)

func dataExif(b []byte) string {
	m := reDataExif.FindSubmatch(b)
	if m == nil {
		return ""
	}
	return strings.TrimSpace(string(m[1]))
}

type fotoYAML struct {
	pid  int
	file []byte
}

type rapporto struct {
	totale          int
	formati         map[formato]int
	altro           []string // "pid filename"
	cp1252          []int
	nonDecodificati []string // "pid campo"
	mojibake        []string // "pid campo"
	ospiti          int
	cancellati      map[int]int // owner_id → foto
	senzaAutore     int
	autori          map[string]int // valore grezzo → Foto
	alias           aliasAutori
	riservate       int
	senzaDecisione  []string                  // righe di tabella: album riservati senza riga in riservati.yaml (#35)
	datazioneExif   int                       // Datazione dall'EXIF (#18)
	soloUser3       int                       // senza Datazione, con user3 mostrato come testo
	senzaData       int                       // né l'una né l'altro
	exifScartati    []string                  // "pid valore": EXIF senza una data valida
	candidate       map[string]map[string]int // Datazione da user3 (#39): tipo → precisione → Foto
	residui         []string                  // righe di tabella: candidate senza regola
	scansioni       []string                  // righe di tabella, da controllare
	spariti         []int
	senzaOriginale  []string // "pid percorso: errore": file in albums/ che manca o non si legge (#139)
	scritte         int
	mappature       *rapportoMappature // solo con importa -indice
}

func formatoDi(nome string) formato {
	switch strings.ToLower(filepath.Ext(nome)) {
	case ".jpg", ".jpeg", ".png", ".gif":
		return formatoImmagine
	case ".pdf":
		return formatoPDF
	}
	return formatoAltro
}

// converti traduce le righe di Coppermine nei YAML delle Foto. impronta dà lo sha256 del file
// in albums/ (#139): un file che manca o non si legge va nel rapporto, e la Foto non ha la voce.
func converti(d *datiCoppermine, impronta func(percorso string) (string, error)) ([]fotoYAML, *rapporto) {
	rap := &rapporto{totale: len(d.foto), formati: map[formato]int{}, cancellati: map[int]int{}, autori: map[string]int{},
		candidate: map[string]map[string]int{}}
	var out []fotoYAML
	for _, f := range d.foto {
		cp := false
		testo := func(campo string, b []byte) string {
			s, e := decodifica(b)
			switch e {
			case inCP1252:
				cp = true
			case nonDecodificato:
				cp = true
				rap.nonDecodificati = append(rap.nonDecodificati, fmt.Sprintf("%d %s", f.pid, campo))
			}
			if mojibake(s) {
				rap.mojibake = append(rap.mojibake, fmt.Sprintf("%d %s", f.pid, campo))
			}
			return s
		}
		// Le mappe di yaml.v3 escono con le chiavi ordinate: output deterministico.
		y := map[string]any{
			"pid":    f.pid,
			"date":   time.Unix(f.ctime, 0).In(roma).Format(time.RFC3339),
			"width":  f.width,
			"height": f.height,
		}
		// Niente hits: cambia a ogni visita e sporcherebbe il diff di ogni Importazione.
		cpg := map[string]any{"aid": f.aid}
		metti := func(m map[string]any, k, v string) {
			if v != "" {
				m[k] = v
			}
		}
		metti(y, "title", testo("title", f.titolo))
		metti(y, "description", testo("caption", f.descrizione))
		autore := testo("user1", f.user1)
		// authors è una lista come nel sito (ADR 0013); gli alias (#19) si applicano al build.
		if autore != "" {
			y["authors"] = []string{autore}
			rap.autori[autore]++
		}
		nome := testo("filename", f.filename)
		// Una sola voce coppermine, con filepath + filename e l'impronta del file (ADR 0021).
		if percorso := testo("filepath", f.filepath) + nome; nome != "" {
			if h, err := impronta(percorso); err != nil {
				rap.senzaOriginale = append(rap.senzaOriginale, fmt.Sprintf("%d %s: %v", f.pid, percorso, err))
			} else {
				y["original"] = []map[string]any{{"store": storeCoppermine, "path": percorso, "sha256": h}}
			}
		}
		metti(cpg, "keywords", testo("keywords", f.keywords))
		metti(cpg, "luogo", testo("user2", f.user2))
		user3 := testo("user3", f.user3)
		metti(cpg, "data", user3)
		metti(cpg, "data_exif", d.exif[f.pid])
		exif, exifValido := datazioneExif(d.exif[f.pid])
		if !exifValido && d.exif[f.pid] != "" {
			rap.exifScartati = append(rap.exifScartati, fmt.Sprintf("%d %s", f.pid, d.exif[f.pid]))
		}
		caricata := time.Unix(f.ctime, 0).In(roma)
		tipo, du, interpretata := candidata(user3, exif, caricata)
		switch {
		case tipo != "":
			// Le regole valgono solo per le candidate (#39). Nelle scansioni l'EXIF è la data di
			// scansione: si butta, e resta grezzo in coppermine.data_exif.
			prec := du.prec
			riga := fmt.Sprintf("| %d | %s | %s | %s |", f.pid, cella(user3), d.exif[f.pid], caricata.Format("02/01/2006"))
			if interpretata {
				y["datazione"] = du.edtf
			} else {
				prec = "residui"
				rap.residui = append(rap.residui, riga)
			}
			if tipo == candScansione {
				rap.scansioni = append(rap.scansioni, riga+" "+du.edtf+" |")
			}
			if rap.candidate[tipo] == nil {
				rap.candidate[tipo] = map[string]int{}
			}
			rap.candidate[tipo][prec]++
		case exifValido:
			y["datazione"] = exif
			rap.datazioneExif++
		case user3 != "":
			rap.soloUser3++
		default:
			rap.senzaData++
		}
		y["coppermine"] = cpg
		// Un album non pubblico in Coppermine resta fuori dalla Gallery pubblica (#1). È un dato
		// dell'Importazione, non del Livello di arricchimento: la protezione non dipende da quello.
		// Vale anche per un album che non esiste più: in dubbio non si pubblica.
		if _, esiste := d.album.Album[f.aid]; !esiste || d.riservati[f.aid] != 0 {
			y["riservata"] = true
			rap.riservate++
		}

		fm := formatoDi(nome)
		y["formato"] = fm
		rap.formati[fm]++
		if fm == formatoAltro {
			rap.altro = append(rap.altro, fmt.Sprintf("%d %s", f.pid, nome))
		}
		// Ospiti: owner_id 0 e 1 (Anonymous). Un id non più in phpbb_users non è un'informazione.
		if n, ok := d.utenti[f.owner]; ok && f.owner > 1 {
			y["contributore"] = map[string]any{"id": "forum:" + strconv.Itoa(f.owner), "nome": n}
		} else if f.owner <= 1 {
			rap.ospiti++
		} else {
			rap.cancellati[f.owner]++
		}
		if autore == "" {
			rap.senzaAutore++
		}
		if cp {
			rap.cp1252 = append(rap.cp1252, f.pid)
		}
		b, err := yaml.Marshal(y)
		if err != nil {
			panic(err) // solo stringhe e interi: non può fallire
		}
		out = append(out, fotoYAML{f.pid, b})
	}
	return out, rap
}

// registra fa il commit di percorso nel Repository dei contenuti, che è solo locale.
// autore ("Nome <email>") è chi ha fatto la modifica; il committer è sempre gerbillo.
func registra(dir, percorso, msg, autore string) error {
	return registraCome(dir, percorso, msg, autore, "")
}

// registraCome è registra con un committer diverso da gerbillo («Nome <email>»): per una
// Correzione approvata, l'autore è chi l'ha proposta e il committer il Moderatore (ADR 0016).
func registraCome(dir, percorso, msg, autore, committer string) error {
	git := func(a ...string) *exec.Cmd {
		c := comandoGit(dir, a...)
		c.Stderr = os.Stderr
		return c
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); errors.Is(err, os.ErrNotExist) {
		if err := git("init", "-q").Run(); err != nil {
			return err
		}
	}
	if err := git("add", "-A", "--", percorso, ":(exclude,glob)**/.*"+suffissoTemporaneo+"*").Run(); err != nil {
		return err
	}
	if git("diff", "--cached", "--quiet").Run() == nil {
		fmt.Println("nessun cambiamento da registrare")
		return nil
	}
	a := []string{"commit", "-q", "-m", msg}
	if autore != "" {
		a = append(a, "--author", autore)
	}
	c := git(a...)
	if nome, email, ok := strings.Cut(strings.TrimSuffix(committer, ">"), " <"); ok {
		c.Env = append(os.Environ(), "GIT_COMMITTER_NAME="+nome, "GIT_COMMITTER_EMAIL="+email)
	}
	return c.Run()
}

// cella rende un testo libero sicuro dentro una tabella Markdown.
func cella(s string) string {
	return strings.NewReplacer("|", "\\|", "\n", " ").Replace(s)
}

// nuovaImpronta dà lo sha256 di un file di albums/ (#139). Con un file di impronte (GERBILLO_CHECKSUMS,
// righe «percorso<TAB>sha256», solo per i dati di test) prima guarda lì, per non scaricare migliaia
// di Originali a ogni build dell'anteprima; altrimenti legge il file dallo store coppermine.
func nuovaImpronta(s storeOriginali, fileImpronte string) (func(string) (string, error), error) {
	note := map[string]string{}
	if fileImpronte != "" {
		b, err := os.ReadFile(fileImpronte)
		if err != nil {
			return nil, err
		}
		for _, riga := range strings.Split(string(b), "\n") {
			if p, h, ok := strings.Cut(riga, "\t"); ok && !strings.HasPrefix(riga, "#") {
				note[p] = h
			}
		}
	}
	client := &http.Client{Timeout: time.Minute}
	return func(p string) (string, error) {
		if h, ok := note[p]; ok {
			return h, nil
		}
		b, err := s.leggi(client, voceOriginale{Store: storeCoppermine, Path: p})
		if err != nil {
			return "", err
		}
		return impronta(b), nil
	}, nil
}
