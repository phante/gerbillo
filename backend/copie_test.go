package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var adminProva = &utente{ID: "forum:2", Nome: "admin", Permessi: []string{permessoUpload, permessoModerate, permessoAdmin}}

// copieDiProva è una redazione con la Foto 1 che ha la copia locale (voce gerbillo, nel YAML
// dell'Importazione) e due S3 finti come s3 e b2. avvisi raccoglie i messaggi per l'admin.
func copieDiProva(t *testing.T) (r *redazione, s3, b2 *s3Finto, avvisi *[]string, ora *time.Time) {
	r = redazioneProva(t)
	locale := t.TempDir()
	dati := []byte("jpeg di prova")
	os.MkdirAll(filepath.Join(locale, "2026", "11"), 0o755)
	os.WriteFile(filepath.Join(locale, "2026", "11", "1.jpg"), dati, 0o644)
	p := filepath.Join(r.contenuti, "importazione", "foto", "1.yaml")
	b, _ := os.ReadFile(p)
	y := strings.Replace(string(b), "original: [{store: coppermine, path: userpics/1/a.jpg, sha256: x}]",
		"original: [{store: gerbillo, path: 2026/11/1.jpg, sha256: "+impronta(dati)+"}]", 1)
	os.WriteFile(p, []byte(y), 0o644)
	if err := registra(r.contenuti, ".", "copia locale di prova", ""); err != nil {
		t.Fatal(err)
	}
	s3, srv3 := nuovoS3Finto(t)
	b2, srvB2 := nuovoS3Finto(t)
	store := storeOriginali{radici: map[string]string{storeGerbillo: locale},
		remoti: map[string]*storeRemoto{storeS3: remotoDiProva(t, storeS3, srv3), storeB2: remotoDiProva(t, storeB2, srvB2)}}
	r.copie = nuovoCopiatore(r, store, t.TempDir())
	avvisi = &[]string{}
	r.copie.avvisa = func(s string) { *avvisi = append(*avvisi, s) }
	adesso := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	ora = &adesso
	r.copie.ora = func() time.Time { return *ora }
	return r, s3, b2, avvisi, ora
}

func vociDi(t *testing.T, r *redazione, pid string) string {
	foto, err := r.fotoConCopiaLocale(r.copie.store)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range foto {
		if f.Pid == pid {
			var s []string
			for _, v := range f.Voci {
				s = append(s, v.Store)
			}
			return strings.Join(s, ",")
		}
	}
	return ""
}

// Un giro copia la copia locale su s3 e b2: ogni voce arriva in fondo, con il suo commit, solo
// dopo la conferma dello SHA-256. Un secondo giro non ricarica niente.
func TestCopieRemote(t *testing.T) {
	r, s3, b2, avvisi, _ := copieDiProva(t)
	r.copie.giro()
	if v := vociDi(t, r, "1"); v != "gerbillo,s3,b2" {
		t.Fatalf("voci %q", v)
	}
	if string(s3.oggetti["/originali/2026/11/1.jpg"]) != "jpeg di prova" || len(b2.oggetti) != 1 {
		t.Fatalf("oggetti s3 %v, b2 %v", s3.oggetti, b2.oggetti)
	}
	if m := gitLog(t, r.contenuti, "%s"); m != "foto 1: copia dell'Originale su b2" {
		t.Errorf("ultimo commit %q", m)
	}
	b, _ := os.ReadFile(filepath.Join(r.contenuti, "importazione", "foto", "1.yaml"))
	if !strings.Contains(string(b), "title: Diga") || strings.Count(string(b), "sha256: ") != 3 {
		t.Errorf("YAML riscritto male:\n%s", b)
	}
	r.copie.giro()
	if s3.put != 1 || b2.put != 1 {
		t.Errorf("PUT ripetute: s3 %d, b2 %d", s3.put, b2.put)
	}
	if len(*avvisi) != 0 {
		t.Errorf("avvisi %q", *avvisi)
	}
}

// Uno store che non risponde si ritenta dopo 1, 5, 30 minuti, poi ogni ora; manda un avviso al
// primo fallimento e uno quando torna, e intanto la fascia dell'admin lo dice.
func TestCopieStoreGiu(t *testing.T) {
	r, s3, _, avvisi, ora := copieDiProva(t)
	s3.guasto = true
	tentativi := 0
	for _, dopo := range []time.Duration{0, 30 * time.Second, time.Minute, 4 * time.Minute, time.Minute, 30 * time.Minute, time.Hour} {
		*ora = ora.Add(dopo)
		prima := s3.put
		r.copie.giro()
		tentativi += s3.put - prima
	}
	// 0: sì, +30s: no, +1m30s: sì (dopo 1m), +5m30s: no, +6m30s: sì (dopo 5m), +36m30s: sì (30m), +1h36m: sì (1h)
	if tentativi != 5 {
		t.Errorf("tentativi %d", tentativi)
	}
	if v := vociDi(t, r, "1"); v != "gerbillo,b2" {
		t.Fatalf("voci %q", v)
	}
	if len(*avvisi) != 1 || !strings.Contains((*avvisi)[0], "lo store s3 non risponde") {
		t.Fatalf("avvisi %q", *avvisi)
	}
	if a := r.copie.avvisi(); len(a) != 1 || a[0] != "Store s3 non risponde da 96 minuti: 1 Foto in attesa" {
		t.Errorf("fascia %q", a)
	}
	s3.guasto = false
	*ora = ora.Add(time.Hour)
	r.copie.giro()
	if v := vociDi(t, r, "1"); v != "gerbillo,b2,s3" {
		t.Fatalf("voci dopo il ritorno %q", v)
	}
	if len(*avvisi) != 2 || !strings.Contains((*avvisi)[1], "risponde di nuovo") || len(r.copie.avvisi()) != 0 {
		t.Errorf("avvisi %q, fascia %q", *avvisi, r.copie.avvisi())
	}
}

// Senza b2 configurato non si blocca niente: s3 riceve la copia, la fascia e il messaggio di avvio
// lo dicono, e dopo 24 ore il riepilogo del giorno, per mail, conta la Foto senza tutte le copie.
func TestCopieStoreNonConfigurato(t *testing.T) {
	r, _, _, avvisi, ora := copieDiProva(t)
	delete(r.copie.store.remoti, storeB2)
	delete(r.copie.remoti, storeB2)
	r.copie.store.problemi = []string{"Store b2 non configurato"}
	r.copie.giro()
	if v := vociDi(t, r, "1"); v != "gerbillo,s3" {
		t.Fatalf("voci %q", v)
	}
	if a := r.copie.avvisi(); len(a) != 1 || a[0] != "Store b2 non configurato" {
		t.Errorf("fascia %q", a)
	}
	// La copia locale è di adesso: il primo riepilogo non la conta, e non manda niente.
	if len(*avvisi) != 0 {
		t.Fatalf("avvisi %q", *avvisi)
	}
	locale := filepath.Join(r.copie.store.radici[storeGerbillo], "2026", "11", "1.jpg")
	os.Chtimes(locale, ora.Add(-25*time.Hour), ora.Add(-25*time.Hour))
	*ora = ora.Add(23 * time.Hour)
	r.copie.giro()
	if len(*avvisi) != 0 {
		t.Fatal("riepilogo prima di 24 ore dal precedente")
	}
	*ora = ora.Add(time.Hour)
	var posta []string
	r.copie.posta = func(oggetto, testo string) { posta = append(posta, oggetto+"\n"+testo) }
	r.copie.giro()
	// Il riepilogo va per mail, non su Telegram (ADR 0023).
	if len(*avvisi) != 0 || len(posta) != 1 || posta[0] != "Originali senza tutte le copie remote\n1 Foto senza tutte le copie remote da più di 24 ore.\nb2: 1 mancanti (non configurato)" {
		t.Errorf("avvisi %q, posta %q", *avvisi, posta)
	}
}

// Una copia locale che non ha più la sua impronta non si copia.
func TestCopiaLocaleRovinata(t *testing.T) {
	r, s3, _, _, _ := copieDiProva(t)
	os.WriteFile(filepath.Join(r.copie.store.radici[storeGerbillo], "2026", "11", "1.jpg"), []byte("rovinata"), 0o644)
	r.copie.giro()
	if s3.put != 0 || vociDi(t, r, "1") != "gerbillo" {
		t.Errorf("PUT %d, voci %q", s3.put, vociDi(t, r, "1"))
	}
}

func postOriginali(r *redazione, u *utente, pids ...string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/admin/originali", strings.NewReader(url.Values{"pid": pids}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	soloModeratore(&utenteFinto{u: u}, r.paginaOriginali)(w, req)
	return w
}

// «Cancella copia locale» con 0 copie remote si rifiuta; con almeno una toglie voce e file, in
// un commit dell'admin che compare fra le Operazioni recenti e non si annulla.
func TestCancellaCopiaLocale(t *testing.T) {
	r, _, b2, _, _ := copieDiProva(t)
	w := postOriginali(r, adminProva, "1")
	if !strings.Contains(w.Body.String(), "1: nessuna copia remota, è l&#39;unico Originale") || vociDi(t, r, "1") != "gerbillo" {
		t.Fatalf("con 0 copie remote: %s", w.Body)
	}
	b2.guasto = true
	r.copie.giro() // solo s3
	w = postOriginali(r, adminProva, "1", "3")
	if !strings.Contains(w.Body.String(), "Copia locale cancellata per 1 Foto: 1.") || !strings.Contains(w.Body.String(), "3: non ha la copia locale") {
		t.Fatalf("risposta: %s", w.Body)
	}
	b, _ := os.ReadFile(filepath.Join(r.contenuti, "importazione", "foto", "1.yaml"))
	if strings.Contains(string(b), storeGerbillo) || !strings.Contains(string(b), "store: s3") {
		t.Errorf("YAML:\n%s", b)
	}
	if esiste(filepath.Join(r.copie.store.radici[storeGerbillo], "2026", "11", "1.jpg")) {
		t.Error("file locale ancora lì")
	}
	ops, err := r.operazioni()
	if err != nil || len(ops) == 0 || ops[0].Tipo != "Copia locale cancellata" || ops[0].Autore != "admin" || ops[0].Annullabile() || strings.Join(ops[0].Pid, ",") != "1" {
		t.Errorf("operazioni %+v, %v", ops, err)
	}
	// Senza copia locale la Foto non è più fra quelle che aspettano le copie, anche con b2 giù.
	b2.guasto = false
	r.copie.giro()
	if b2.put != 1 { // solo il tentativo fallito di prima
		t.Errorf("PUT su b2 %d", b2.put)
	}
}

// La pagina degli Originali è solo per l'admin, filtra per numero di copie remote e la fascia
// la vede solo l'admin.
func TestPaginaOriginali(t *testing.T) {
	r, s3, _, _, _ := copieDiProva(t)
	s3.guasto = true
	r.copie.giro()
	avvisiAdmin = r.copie.avvisi
	t.Cleanup(func() { avvisiAdmin = nil })
	get := func(u *utente, q string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		soloModeratore(&utenteFinto{u: u}, r.paginaOriginali)(w, httptest.NewRequest("GET", "/admin/originali"+q, nil))
		return w
	}
	if w := get(moderatoreProva, ""); w.Code != http.StatusForbidden {
		t.Errorf("Moderatore: HTTP %d", w.Code)
	}
	if w := postOriginali(r, moderatoreProva, "1"); w.Code != http.StatusForbidden {
		t.Errorf("Moderatore in POST: HTTP %d", w.Code)
	}
	w := get(adminProva, "?copie=1")
	if !strings.Contains(w.Body.String(), `href="foto/1"`) || !strings.Contains(w.Body.String(), "Copie remote: b2") ||
		!strings.Contains(w.Body.String(), "1 copia remota (1)") || !strings.Contains(w.Body.String(), "Store s3 non risponde da 1 minuto: 1 Foto in attesa") {
		t.Errorf("pagina con 1 copia remota:\n%s", w.Body)
	}
	if w := get(adminProva, "?copie=2"); strings.Contains(w.Body.String(), `href="foto/1"`) {
		t.Error("la Foto con 1 copia remota è fra quelle con 2")
	}
	scheda := func(u *utente) string {
		w := httptest.NewRecorder()
		soloModeratore(&utenteFinto{u: u}, r.foto)(w, httptest.NewRequest("GET", "/admin/foto/1", nil))
		return w.Body.String()
	}
	if !strings.Contains(scheda(adminProva), "Cancella copia locale") || strings.Contains(scheda(moderatoreProva), "Cancella copia locale") {
		t.Error("«Cancella copia locale» nella scheda: solo per l'admin")
	}
	g := httptest.NewRecorder()
	soloModeratore(&utenteFinto{u: moderatoreProva}, r.admin)(g, httptest.NewRequest("GET", "/admin/", nil))
	if strings.Contains(g.Body.String(), "non risponde") {
		t.Error("il Moderatore vede la fascia")
	}
}

// Un commit della Sincronizzazione tocca solo importazione/: non è fra le Operazioni recenti,
// anche ora che importazione/ è fra i percorsi per la copia locale cancellata.
func TestOperazioniSenzaSincronizzazione(t *testing.T) {
	r := redazioneProva(t)
	p := filepath.Join(r.contenuti, "importazione", "foto", "3.yaml")
	b, _ := os.ReadFile(p)
	os.WriteFile(p, append(b, "user1: nuovo\n"...), 0o644)
	if err := registra(r.contenuti, ".", "sincronizzazione: 1 Foto cambiata", "Sincronizzazione <sincronizzazione@gerbillo.invalid>"); err != nil {
		t.Fatal(err)
	}
	if ops, err := r.operazioni(); err != nil || len(ops) != 0 {
		t.Errorf("operazioni %+v, %v", ops, err)
	}
}

// Il messaggio di avvio è uno: link e store, con ✅ o ❌. Uno store che non risponde all'avvio
// parte già come guasto: la fascia lo mostra e il primo tentativo fallito non manda altro.
func TestMessaggioAvvio(t *testing.T) {
	r, _, b2, avvisi, _ := copieDiProva(t)
	b2.guasto = true
	r.copie.store.problemi = []string{"Store s3 configurato a metà: mancano GERBILLO_STORE_S3_BUCKET"}
	delete(r.copie.store.remoti, storeS3)
	m := messaggioAvvio("https://dev/gerbillo/admin/accedi?t=a&b", r.copie.controlla())
	righe := strings.Split(m, "\n")
	if len(righe) != 5 || !strings.HasPrefix(righe[0], "Gerbillo dev ") ||
		righe[1] != `✅ <a href="https://dev/gerbillo/admin/accedi?t=a&amp;b">Entra nel Backend</a>, vale fino al prossimo riavvio` ||
		righe[2] != "✅ Store gerbillo" ||
		righe[3] != "❌ Store s3 configurato a metà: mancano GERBILLO_STORE_S3_BUCKET" ||
		!strings.HasPrefix(righe[4], "❌ Store b2 non risponde: ") {
		t.Fatalf("messaggio:\n%s", m)
	}
	if a := r.copie.avvisi(); len(a) != 2 || !strings.HasPrefix(a[1], "Store b2 non risponde da") {
		t.Errorf("fascia %q", a)
	}
	r.copie.giro()
	if len(*avvisi) != 0 {
		t.Errorf("avvisi dopo l'avvio %q", *avvisi)
	}
	if m := messaggioAvvio("", nil); !strings.HasPrefix(m, "Gerbillo ") || strings.Contains(m, "dev") || strings.Contains(m, "\n") {
		t.Errorf("senza link: %q", m)
	}
}
