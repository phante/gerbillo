package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gen2brain/webp"
)

// jpegConOrientamento crea un JPEG w×h con un segmento EXIF che dichiara l'orientamento o.
func jpegConOrientamento(t *testing.T, w, h, o int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	var j bytes.Buffer
	if err := jpeg.Encode(&j, img, nil); err != nil {
		t.Fatal(err)
	}
	tiff := []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x01")
	tiff = append(tiff, 0x01, 0x12, 0x00, 0x03, 0, 0, 0, 1, byte(o>>8), byte(o), 0, 0)
	tiff = append(tiff, 0, 0, 0, 0)
	seg := append([]byte("Exif\x00\x00"), tiff...)
	app1 := []byte{0xff, 0xe1, 0, 0}
	binary.BigEndian.PutUint16(app1[2:], uint16(len(seg)+2))
	b := j.Bytes()
	return append(append(append([]byte{}, b[:2]...), append(app1, seg...)...), b[2:]...)
}

func TestOrientamento(t *testing.T) {
	for _, o := range []int{1, 3, 6, 8} {
		if got := orientamento(jpegConOrientamento(t, 8, 4, o)); got != o {
			t.Errorf("orientamento %d letto come %d", o, got)
		}
	}
	if orientamento([]byte("\x89PNG")) != 1 {
		t.Error("PNG senza EXIF")
	}
	// Un segmento con lunghezza 0 o 1 non ferma il lotto (#93).
	for _, b := range []string{"\xff\xd8\xff\xe1\x00\x00\xff\xd9", "\xff\xd8\xff\xe1\x00\x01\xff\xd9"} {
		if orientamento([]byte(b)) != 1 {
			t.Errorf("JPEG anomalo %q", b)
		}
	}
}

func TestRaddrizza(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 2))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	r := raddrizza(img, 6) // 90° in senso orario: l'angolo in alto a sinistra va in alto a destra
	if b := r.Bounds(); b.Dx() != 2 || b.Dy() != 4 {
		t.Fatalf("dimensioni %v", b)
	}
	if c := color.RGBAModel.Convert(r.At(1, 0)).(color.RGBA); c.R != 255 {
		t.Errorf("pixel ruotato nel posto sbagliato: %v", c)
	}
}

func TestRidimensiona(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2000, 1000))
	if b := ridimensiona(img, 400).Bounds(); b.Dx() != 400 || b.Dy() != 200 {
		t.Errorf("400: %v", b)
	}
	if b := ridimensiona(img, 4000).Bounds(); b.Dx() != 2000 {
		t.Errorf("non deve ingrandire: %v", b)
	}
}

func TestScriviVarianti(t *testing.T) {
	dir := t.TempDir()
	dim, err := scriviVarianti(dir, jpegConOrientamento(t, 1800, 900, 6))
	if err != nil {
		t.Fatal(err)
	}
	if len(dim) != len(varianti) || !presenti(dir) {
		t.Fatalf("varianti mancanti: %v", dim)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "schermo.webp"))
	c, err := webp.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if c.Width != 800 || c.Height != 1600 { // ruotata e ridotta a 1600 sul lato lungo
		t.Errorf("schermo %d×%d", c.Width, c.Height)
	}
	if bytes.Contains(b, []byte("EXIF")) || bytes.Contains(b, []byte("Exif")) {
		t.Error("la Variante contiene EXIF")
	}
}

// La Variante documento è il file stesso, e una seconda volta non si riscrive (#90).
func TestCopiaDocumento(t *testing.T) {
	orig, dir := t.TempDir(), filepath.Join(t.TempDir(), "2")
	if err := os.WriteFile(filepath.Join(orig, "a.pdf"), []byte("%PDF-1.4"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := fotoOriginale{pid: "2", formato: "pdf", original: []voceOriginale{{storeCoppermine, "a.pdf", impronta([]byte("%PDF-1.4"))}}}
	for range 2 {
		if err := copiaDocumento(nil, storeOriginali{radici: map[string]string{storeCoppermine: orig}}, dir, f, func(fotoOriginale, string) {}); err != nil {
			t.Fatal(err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "documento.pdf")); string(b) != "%PDF-1.4" {
		t.Errorf("documento.pdf: %q", b)
	}
}

// #119: le Varianti seguono la regola del build. Una Foto riservata non le ha; una di un album
// con «pubblica» in riservati.yaml, o con riservata: false nella sua scheda, sì.
func TestVariantiSoloFotoPubbliche(t *testing.T) {
	dir, _ := contenutiProva(t)
	foto, err := leggiFotoImportate(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range foto {
		got = append(got, f.pid)
	}
	// 6: album 40 «pubblica»; 9: riservata: false. Fuori 7 (album «cancella»), 8 (riservata), 10 (altro).
	if want := []string{"1", "2", "3", "4", "5", "6", "9"}; !slices.Equal(got, want) {
		t.Errorf("Foto con Varianti %v, attese %v", got, want)
	}
}

// #139: si legge dalla prima voce che risponde e ha l'impronta giusta. Una voce con l'impronta
// sbagliata si scarta e si segnala, anche se la successiva va bene; uno store non configurato
// è un errore di quella voce, non un crash.
func TestLeggiOriginaleDalleVoci(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "userpics", "1"), 0o755)
	os.WriteFile(filepath.Join(dir, "userpics", "1", "a.jpg"), []byte("giusto"), 0o644)
	s := storeOriginali{radici: map[string]string{storeCoppermine: dir, "copia": dir}}
	f := fotoOriginale{pid: "1", original: []voceOriginale{
		{"s3", "2005/06/1.jpg", "x"},
		{storeCoppermine, "userpics/1/a.jpg", impronta([]byte("sbagliato"))},
		{"copia", "userpics/1/a.jpg", impronta([]byte("giusto"))},
	}}
	var segnalate []string
	b, err := leggiOriginale(nil, s, f, func(_ fotoOriginale, m string) { segnalate = append(segnalate, m) })
	if err != nil || string(b) != "giusto" {
		t.Fatalf("%q, %v", b, err)
	}
	if len(segnalate) != 2 || !strings.Contains(segnalate[0], "non configurato") || !strings.Contains(segnalate[1], "impronta diversa") {
		t.Errorf("segnalate %q", segnalate)
	}
	f.original = f.original[:2]
	if _, err := leggiOriginale(nil, s, f, func(fotoOriginale, string) {}); err == nil || !strings.Contains(err.Error(), "nessuna voce valida") {
		t.Errorf("senza voci valide: %v", err)
	}
}
