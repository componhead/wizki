package main

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"wizki/core"
	"wizki/i18n"
)

// fakeBin installa in PATH un eseguibile finto.
func fakeBin(t *testing.T, name, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func do(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	t.Setenv("WIKI_LOCALE", "") // i test si aspettano l'italiano, salvo -locale
	var out, errb bytes.Buffer
	code := run(context.Background(), args, &out, &errb)
	return code, out.String(), errb.String()
}

// wikiDir crea una cartella temporanea che wizki riconosce come wiki: contiene
// solo .zk/config.toml (vuoto, quindi lingua di default).
func wikiDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".zk"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".zk", "config.toml"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// extractOut separa l'output di extract: path del testo e id del PDF.
func extractOut(t *testing.T, out string) (path, id string) {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 {
		t.Fatalf("attese 2 righe (path, id), out = %q", out)
	}
	return lines[0], lines[1]
}

func TestLintConFakeZk(t *testing.T) {
	root := wikiDir(t)
	for _, f := range []string{"topics/scuola.md", "topics/economia.md"} {
		p := filepath.Join(root, f)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte("---\nsummary: s\n---\n# t\n"), 0o644)
	}
	fakeBin(t, "zk", `case "$*" in
  *--orphan*) printf 'sources/orfana.md\0' ;;
  *"--tag scuola"*) printf 'sources/a.md\0sources/b.md\0' ;;
  *"--link-to topics/scuola.md"*) printf 'sources/a.md\0topics/economia.md\0' ;;
  *"--tag economia"*) printf 'sources/b.md\0' ;;
  *"--link-to topics/economia.md"*) printf 'sources/b.md\0' ;;
esac
`)
	code, out, _ := do(t, "-root", root, "lint")
	if code != 1 {
		t.Errorf("exit = %d, atteso 1\n%s", code, out)
	}
	for _, want := range []string{
		"sources/b.md ha il tag ma non linka [[topics/scuola]]",
		"sources/orfana.md: nessun link in entrata",
		"economia: una sola fonte",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("manca %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "topics/economia.md") {
		t.Errorf("i link da topics/ vanno ignorati:\n%s", out)
	}
}

func TestExtractConFakePdftotext(t *testing.T) {
	root := wikiDir(t)
	pdf := filepath.Join(t.TempDir(), "Circolare 2026.pdf")
	_ = os.WriteFile(pdf, []byte("%PDF-finto"), 0o644)
	fakeBin(t, "pdftotext", fakePdftotextPagina)

	code, out, errb := do(t, "-root", root, "extract", pdf)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	path, id := extractOut(t, out)
	if want := filepath.Join(root, "raw", "text", "circolare-2026.md"); path != want {
		t.Errorf("path = %q, want %q", path, want)
	}
	// sha256("%PDF-finto")
	if want := "39a364a0"; id != want {
		t.Errorf("id = %q, want %q", id, want)
	}
	if _, err := os.Stat(filepath.Join(root, "raw", "pdf", "circolare-2026.pdf")); err != nil {
		t.Error("PDF non spostato in raw/pdf")
	}
	if _, err := os.Stat(pdf); err == nil {
		t.Error("l'originale dovrebbe essere stato spostato")
	}
}

// fakePdftotextPagina: pdftotext finto che estrae una pagina di testo vero
// (abbastanza lettere da non sembrare una scansione: niente OCR).
const fakePdftotextPagina = `printf 'Circolare sugli orari delle lezioni: dal primo ottobre le lezioni iniziano alle otto.\n\f' > "$3"`

// scanFixture: pdf finto + pdftotext che non estrae nulla.
func scanFixture(t *testing.T) (root, pdf string) {
	t.Helper()
	root = wikiDir(t)
	pdf = filepath.Join(t.TempDir(), "scan.pdf")
	_ = os.WriteFile(pdf, []byte("%PDF-finto"), 0o644)
	fakeBin(t, "pdftotext", `: > "$3"`)
	return
}

func assertScanIntatta(t *testing.T, root, pdf string) {
	t.Helper()
	if _, err := os.Stat(pdf); err != nil {
		t.Error("la scansione doveva restare nella posizione originale")
	}
	if _, err := os.Stat(filepath.Join(root, "raw", "pdf", "scan.pdf")); err == nil {
		t.Error("raw/pdf non deve contenere la scansione")
	}
	if _, err := os.Stat(filepath.Join(root, "raw", "text", "scan.md")); err == nil {
		t.Error("raw/text non deve contenere un file parziale")
	}
}

func TestExtractNoOCRRestituisceCodice3(t *testing.T) {
	root, pdf := scanFixture(t)
	if code, _, errb := do(t, "-root", root, "-no-ocr", "extract", pdf); code != 3 || !strings.Contains(errb, "nessun testo") {
		t.Errorf("code=%d err=%q", code, errb)
	}
	assertScanIntatta(t, root, pdf)
}

// OCR finto: pdftoppm crea 10 pagine (per provare l'ordine numerico), tesseract
// risponde con il nome della pagina.
const fakePdftoppm = `prefix="$5"; for n in 1 2 10; do : > "${prefix}-$n.png"; done`
const fakeTesseract = `if [ "$1" = "--list-langs" ]; then printf 'List of available languages (2):\neng\nita\n'; exit 0; fi
printf 'testo di %s lingua %s\n' "$(basename "$1" .png)" "$4"`

func TestExtractOCRFallback(t *testing.T) {
	root, pdf := scanFixture(t)
	fakeBin(t, "pdftoppm", fakePdftoppm)
	fakeBin(t, "tesseract", fakeTesseract)

	code, out, errb := do(t, "-root", root, "extract", pdf)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if !strings.Contains(errb, "OCR") {
		t.Errorf("atteso avviso OCR su stderr: %q", errb)
	}
	path, _ := extractOut(t, out)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "testo di p-1 lingua ita\n\ntesto di p-2 lingua ita\n\ntesto di p-10 lingua ita\n"
	if string(b) != want {
		t.Errorf("testo = %q, want %q", b, want)
	}
	if _, err := os.Stat(filepath.Join(root, "raw", "pdf", "scan.pdf")); err != nil {
		t.Error("PDF non in raw/pdf")
	}
}

func TestExtractOCRLinguaMancante(t *testing.T) {
	root, pdf := scanFixture(t)
	fakeBin(t, "pdftoppm", fakePdftoppm)
	fakeBin(t, "tesseract", fakeTesseract)
	code, _, errb := do(t, "-root", root, "-ocr-lang", "ita+deu", "extract", pdf)
	if code != 4 || !strings.Contains(errb, "deu") {
		t.Errorf("code=%d err=%q", code, errb)
	}
	assertScanIntatta(t, root, pdf)
}

func TestExtractOCRSenzaTestoRestituisceCodice3(t *testing.T) {
	root, pdf := scanFixture(t)
	fakeBin(t, "pdftoppm", fakePdftoppm)
	fakeBin(t, "tesseract", `if [ "$1" = "--list-langs" ]; then printf 'List of available languages (1):\nita\n'; exit 0; fi
printf '  \n'`)
	if code, _, errb := do(t, "-root", root, "extract", pdf); code != 3 {
		t.Errorf("code=%d err=%q", code, errb)
	}
	assertScanIntatta(t, root, pdf)
}

func TestExtractOCRErroreDiPdftoppmFaRollback(t *testing.T) {
	root, pdf := scanFixture(t)
	fakeBin(t, "pdftoppm", `echo boom >&2; exit 1`)
	fakeBin(t, "tesseract", fakeTesseract)
	if code, _, errb := do(t, "-root", root, "extract", pdf); code != 1 || !strings.Contains(errb, "boom") {
		t.Errorf("code=%d err=%q", code, errb)
	}
	assertScanIntatta(t, root, pdf)
}

// scantFixture: pdf finto + pdftotext che estrae solo i numeri di pagina,
// come una scansione con un livello di testo minimo.
func scantFixture(t *testing.T) (root, pdf string) {
	t.Helper()
	root = wikiDir(t)
	pdf = filepath.Join(t.TempDir(), "scan.pdf")
	_ = os.WriteFile(pdf, []byte("%PDF-finto"), 0o644)
	fakeBin(t, "pdftotext", `printf '1\f2\f10\f' > "$3"`)
	return
}

// TestExtractTestoScarsoUsaOCR: poco testo nel PDF -> OCR, e il testo
// dell'OCR (più lettere) sostituisce quello di pdftotext.
func TestExtractTestoScarsoUsaOCR(t *testing.T) {
	root, pdf := scantFixture(t)
	fakeBin(t, "pdftoppm", fakePdftoppm)
	fakeBin(t, "tesseract", fakeTesseract)
	code, out, errb := do(t, "-root", root, "extract", pdf)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if !strings.Contains(errb, "poco testo") || !strings.Contains(errb, "uso quello") {
		t.Errorf("stderr = %q", errb)
	}
	path, _ := extractOut(t, out)
	b, _ := os.ReadFile(path)
	if want := "testo di p-1 lingua ita\n\ntesto di p-2 lingua ita\n\ntesto di p-10 lingua ita\n"; string(b) != want {
		t.Errorf("testo = %q, want %q", b, want)
	}
	assertNessunTemporaneo(t, filepath.Dir(path))
}

// TestExtractTestoScarsoOCRPeggiore: se l'OCR legge meno lettere, resta il
// testo di pdftotext.
func TestExtractTestoScarsoOCRPeggiore(t *testing.T) {
	root, pdf := scantFixture(t)
	fakeBin(t, "pdftotext", `printf 'Pagina uno\f' > "$3"`)
	fakeBin(t, "pdftoppm", fakePdftoppm)
	fakeBin(t, "tesseract", `if [ "$1" = "--list-langs" ]; then printf 'List of available languages (1):\nita\n'; exit 0; fi
printf 'x\n'`)
	code, out, errb := do(t, "-root", root, "extract", pdf)
	if code != 0 || !strings.Contains(errb, "tengo quello del PDF") {
		t.Fatalf("code=%d err=%q", code, errb)
	}
	path, _ := extractOut(t, out)
	if b, _ := os.ReadFile(path); string(b) != "Pagina uno\f" {
		t.Errorf("testo = %q", b)
	}
	assertNessunTemporaneo(t, filepath.Dir(path))
}

// TestExtractTestoScarsoSenzaOCR: OCR non disponibile o fallito -> niente
// errore, resta il testo di pdftotext e lo dice su stderr.
func TestExtractTestoScarsoSenzaOCR(t *testing.T) {
	cases := []struct{ name, args, pdftoppm string }{
		{"lingua mancante", "ita+deu", fakePdftoppm},
		{"pdftoppm fallisce", "ita", `echo boom >&2; exit 1`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root, pdf := scantFixture(t)
			fakeBin(t, "pdftoppm", c.pdftoppm)
			fakeBin(t, "tesseract", fakeTesseract)
			code, out, errb := do(t, "-root", root, "-ocr-lang", c.args, "extract", pdf)
			if code != 0 || !strings.Contains(errb, "tengo il poco testo") {
				t.Fatalf("code=%d err=%q", code, errb)
			}
			path, _ := extractOut(t, out)
			if b, _ := os.ReadFile(path); string(b) != "1\f2\f10\f" {
				t.Errorf("testo = %q", b)
			}
			assertNessunTemporaneo(t, filepath.Dir(path))
		})
	}
}

// TestExtractTestoScarsoNoOCR: con -no-ocr il testo scarso si tiene senza
// tentare l'OCR.
func TestExtractTestoScarsoNoOCR(t *testing.T) {
	root, pdf := scantFixture(t)
	fakeBin(t, "pdftoppm", `echo non dovevo essere chiamato >&2; exit 1`)
	code, _, errb := do(t, "-root", root, "-no-ocr", "extract", pdf)
	if code != 0 || errb != "" {
		t.Errorf("code=%d err=%q", code, errb)
	}
}

// assertNessunTemporaneo: l'OCR di ripiego non lascia file temporanei in raw/text.
func assertNessunTemporaneo(t *testing.T, dir string) {
	t.Helper()
	if tmp, _ := filepath.Glob(filepath.Join(dir, ".ocr-*")); len(tmp) > 0 {
		t.Errorf("file temporanei rimasti: %v", tmp)
	}
}

func TestExtractNonSovrascrive(t *testing.T) {
	root := wikiDir(t)
	_ = os.MkdirAll(filepath.Join(root, "raw", "pdf"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "raw", "pdf", "a.pdf"), []byte("vecchio"), 0o644)
	pdf := filepath.Join(t.TempDir(), "a.pdf")
	_ = os.WriteFile(pdf, []byte("nuovo"), 0o644)
	fakeBin(t, "pdftotext", `printf 'x' > "$3"`)
	if code, _, errb := do(t, "-root", root, "extract", pdf); code != 1 || !strings.Contains(errb, "immutabile") {
		t.Errorf("code=%d err=%q", code, errb)
	}
	b, _ := os.ReadFile(filepath.Join(root, "raw", "pdf", "a.pdf"))
	if string(b) != "vecchio" {
		t.Error("raw/ è stato modificato")
	}
}

// Stesso contenuto, nome diverso: exit 5, il PDF resta dov'è e raw/ non cambia.
func TestExtractDuplicatoConNomeDiverso(t *testing.T) {
	root := wikiDir(t)
	_ = os.MkdirAll(filepath.Join(root, "raw", "pdf"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "raw", "pdf", "circolare.pdf"), []byte("%PDF-finto"), 0o644)
	pdf := filepath.Join(t.TempDir(), "Copia di circolare.PDF")
	_ = os.WriteFile(pdf, []byte("%PDF-finto"), 0o644)
	fakeBin(t, "pdftotext", `printf 'x' > "$3"`)

	code, out, errb := do(t, "-root", root, "extract", pdf)
	if code != 5 || !strings.Contains(errb, "circolare.pdf") || !strings.Contains(errb, "39a364a0") {
		t.Errorf("code=%d out=%q err=%q", code, out, errb)
	}
	if _, err := os.Stat(pdf); err != nil {
		t.Error("il duplicato doveva restare nella posizione originale")
	}
	entries, _ := os.ReadDir(filepath.Join(root, "raw", "pdf"))
	if len(entries) != 1 {
		t.Errorf("raw/pdf modificato: %d file", len(entries))
	}
	if _, err := os.Stat(filepath.Join(root, "raw", "text")); err == nil {
		t.Error("raw/text non doveva essere creato")
	}
}

// Contenuto diverso: nessun falso positivo anche se raw/pdf non è vuoto.
func TestExtractContenutoDiversoNonEDuplicato(t *testing.T) {
	root := wikiDir(t)
	_ = os.MkdirAll(filepath.Join(root, "raw", "pdf"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "raw", "pdf", "altro.pdf"), []byte("%PDF-altro"), 0o644)
	pdf := filepath.Join(t.TempDir(), "nuovo.pdf")
	_ = os.WriteFile(pdf, []byte("%PDF-finto"), 0o644)
	fakeBin(t, "pdftotext", fakePdftotextPagina)
	if code, _, errb := do(t, "-root", root, "extract", pdf); code != 0 {
		t.Errorf("code=%d err=%q", code, errb)
	}
}

// Lint: id duplicati e id mancanti nelle note-fonte.
func TestLintIdFonti(t *testing.T) {
	root := wikiDir(t)
	notes := map[string]string{
		"sources/39a364a0-circolare.md":       "---\nid: 39a364a0\ntitle: Circolare\n---\n",
		"sources/39a364a0-copia-circolare.md": "---\nid: 39a364a0\ntitle: Copia\n---\n",
		"sources/senza-id.md":                 "---\ntitle: Senza id\n---\n",
		"sources/ok.md":                       "---\nid: deadbeef\n---\n",
	}
	for f, c := range notes {
		p := filepath.Join(root, f)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte(c), 0o644)
	}
	fakeBin(t, "zk", ":")
	code, out, _ := do(t, "-root", root, "lint")
	if code != 1 {
		t.Errorf("exit = %d, atteso 1\n%s", code, out)
	}
	for _, want := range []string{
		"id 39a364a0: stesso PDF in più note: sources/39a364a0-circolare.md, sources/39a364a0-copia-circolare.md",
		"sources/senza-id.md: id mancante nel frontmatter",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("manca %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "deadbeef") {
		t.Errorf("id unico segnalato per errore:\n%s", out)
	}
}

func TestLogAppendOnly(t *testing.T) {
	root := wikiDir(t)
	for _, title := range []string{"Primo", "Secondo"} {
		if code, _, errb := do(t, "-root", root, "log", "ingest", title); code != 0 {
			t.Fatalf("exit %d: %s", code, errb)
		}
	}
	b, _ := os.ReadFile(filepath.Join(root, "log.md"))
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 || !strings.HasSuffix(lines[0], "ingest | Primo") || !strings.HasSuffix(lines[1], "ingest | Secondo") {
		t.Errorf("log = %q", b)
	}
}

// TestInitCreaLaWiki: `init mia` crea il progetto mia/ (README.md, CLAUDE.md,
// comandi di Claude Code, repository git) con la wiki in mia/library/.
func TestInitCreaLaWiki(t *testing.T) {
	t.Chdir(t.TempDir())
	code, out, errb := do(t, "init", "mia")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	lib := filepath.Join("mia", "library")
	for _, p := range []string{".", "inbox", "raw", "raw/pdf", "raw/doc", "raw/assets", "raw/data", "raw/epub", "raw/text", "sources", "topics", "entities", "analyses", ".zk", ".zk/templates"} {
		if fi, err := os.Stat(filepath.Join(lib, p)); err != nil || !fi.IsDir() {
			t.Errorf("manca la cartella library/%s", p)
		}
		if _, err := os.Stat(filepath.Join(lib, p, ".gitkeep")); err != nil {
			t.Errorf("manca library/%s/.gitkeep", p)
		}
	}
	if fi, err := os.Stat(filepath.Join("mia", ".git")); err != nil || !fi.IsDir() {
		t.Error("manca il repository git nella radice del progetto")
	}
	if _, err := os.Stat(filepath.Join(lib, ".git")); err == nil {
		t.Error("repository git dentro library/")
	}
	cfg, _ := os.ReadFile(filepath.Join(lib, ".zk", "config.toml"))
	want, _ := zkConfig.ReadFile("library/.zk/config.toml")
	if len(cfg) == 0 || !bytes.Equal(cfg, want) {
		t.Error("config.toml diverso da quello incorporato")
	}
	for rel, src := range map[string]string{
		"README.md":                  "locales/it/README.md",
		"CLAUDE.md":                  "CLAUDE.md",
		".claude/commands/ingest.md": ".claude/commands/ingest.md",
		".claude/commands/lint.md":   ".claude/commands/lint.md",
	} {
		got, _ := os.ReadFile(filepath.Join("mia", rel))
		if want, _ := zkConfig.ReadFile(src); len(got) == 0 || !bytes.Equal(got, want) {
			t.Errorf("%s diverso da %s incorporato", rel, src)
		}
	}
	for _, p := range []string{".zk/templates/source.md", ".zk/templates/topic.md", ".zk/templates/entity.md", ".zk/templates/analysis.md", "overview.md", "index.md"} {
		if _, err := os.Stat(filepath.Join(lib, p)); err != nil {
			t.Errorf("manca library/%s", p)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(lib, "log.md")); string(b) != "# Log: mia\n\n" {
		t.Errorf("log.md = %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(lib, ".gitignore")); !strings.Contains(string(b), ".zk/notebook.db") {
		t.Errorf(".gitignore = %q", b)
	}
	head, _ := os.ReadFile(filepath.Join("mia", ".git", "HEAD"))
	if strings.TrimSpace(string(head)) != "ref: refs/heads/master" {
		t.Errorf("HEAD = %q", head)
	}
	if !strings.Contains(out, `progetto "mia" pronto`) {
		t.Errorf("out = %s", out)
	}
}

// TestProgettoSenzaRoot: dentro un progetto i comandi trovano la wiki in
// library/ senza -root; da fuori basta -root <progetto>.
func TestProgettoSenzaRoot(t *testing.T) {
	t.Chdir(t.TempDir())
	if code, _, errb := do(t, "init", "mia"); code != 0 {
		t.Fatalf("init: %s", errb)
	}
	_ = os.WriteFile(filepath.Join("mia", "library", "inbox", "a.txt"), []byte("testo"), 0o644)
	if code, out, errb := do(t, "-root", "mia", "inbox"); code != 0 || strings.TrimSpace(out) != "a.txt" {
		t.Errorf("-root mia: exit %d, out %q, err %q", code, out, errb)
	}
	t.Chdir("mia")
	if code, out, errb := do(t, "inbox"); code != 0 || strings.TrimSpace(out) != "a.txt" {
		t.Errorf("dal progetto: exit %d, out %q, err %q", code, out, errb)
	}
}

// TestInitNonSovrascrive: rilanciata, init completa senza toccare ciò che c'è.
func TestInitNonSovrascrive(t *testing.T) {
	t.Chdir(t.TempDir())
	if code, _, errb := do(t, "init", "mia"); code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	log := filepath.Join("mia", "library", "log.md")
	if err := os.WriteFile(log, []byte("mio log\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errb := do(t, "init", "mia")
	if code != 0 {
		t.Fatalf("seconda init: exit %d: %s", code, errb)
	}
	if b, _ := os.ReadFile(log); string(b) != "mio log\n" {
		t.Errorf("log.md sovrascritto: %q", b)
	}
	for _, want := range []string{"già presente: mia/library/log.md", "già presente: mia/README.md", "già presente: mia/.git"} {
		if !strings.Contains(out, want) {
			t.Errorf("manca %q in:\n%s", want, out)
		}
	}
}

// TestInitLayoutPrecedente: init non completa una wiki col layout vecchio
// (wiki nella radice), rimanda a upgrade e non crea nulla.
func TestInitLayoutPrecedente(t *testing.T) {
	t.Chdir(t.TempDir())
	_ = os.MkdirAll(filepath.Join("vecchia", ".zk"), 0o755)
	_ = os.WriteFile(filepath.Join("vecchia", ".zk", "config.toml"), []byte("[note]\nlanguage = \"it\"\n"), 0o644)
	code, _, errb := do(t, "init", "vecchia")
	if code != 1 || !strings.Contains(errb, "wizki -root vecchia upgrade") {
		t.Errorf("exit %d: %s", code, errb)
	}
	if _, err := os.Stat(filepath.Join("vecchia", "library")); err == nil {
		t.Error("creata library/ in una wiki col layout precedente")
	}
}

func TestInitNomeNonValido(t *testing.T) {
	t.Chdir(t.TempDir())
	if code, _, _ := do(t, "init", "a/b"); code != 1 {
		t.Errorf("exit = %d, atteso 1", code)
	}
	if code, _, _ := do(t, "init"); code != 1 {
		t.Errorf("senza nome: exit = %d, atteso 1", code)
	}
}

// TestIndexPoiLintSenzaWarn: `wizki index` scrive un indice che il lint
// considera aggiornato; la panoramica senza link in entrata non è orfana.
func TestIndexPoiLintSenzaWarn(t *testing.T) {
	root := wikiDir(t)
	notes := map[string]string{
		"overview.md":          "---\ntitle: Panoramica\nsummary: tesi\n---\n[[topics/scuola|scuola]]\n",
		"topics/scuola.md":     "---\ntitle: scuola\nsummary: la scuola\n---\n",
		"entities/mim.md":      "---\ntitle: MIM\ntipo: ente\nsummary: ministero\n---\n",
		"sources/1-a.md":       "---\nid: 11111111\ntitle: A\nsummary: a\ndate: 2026-11-08\npublished: 2026-10\n---\n#scuola [[topics/scuola|scuola]] [[entities/mim|MIM]]\n",
		"sources/ignorato.txt": "non è una pagina",
	}
	for f, c := range notes {
		p := filepath.Join(root, f)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte(c), 0o644)
	}
	fakeBin(t, "zk", `case "$*" in
  *--orphan*) printf 'overview.md\0' ;;
  *"--tag scuola"*) printf 'sources/1-a.md\0' ;;
  *"--link-to topics/scuola.md"*) printf 'sources/1-a.md\0overview.md\0' ;;
esac
`)
	code, out, errb := do(t, "-root", root, "index")
	if code != 0 || strings.TrimSpace(out) != filepath.Join(root, "index.md") {
		t.Fatalf("index: exit %d, out %q, err %q", code, out, errb)
	}
	idx, _ := os.ReadFile(filepath.Join(root, "index.md"))
	for _, want := range []string{
		"- [[topics/scuola|scuola]] — la scuola · 1 fonte",
		"- [[entities/mim|MIM]] — ministero · 1 fonte",
		"- [[sources/1-a|A]] — a · pubbl. 2026-10 · acq. 2026-11-08",
	} {
		if !strings.Contains(string(idx), want) {
			t.Errorf("manca %q in index.md:\n%s", want, idx)
		}
	}
	if strings.Contains(string(idx), "ignorato") {
		t.Errorf("file non .md nell'indice:\n%s", idx)
	}
	code, out, _ = do(t, "-root", root, "lint")
	if code != 0 || strings.Contains(out, "[warn]") {
		t.Errorf("lint dopo index: exit %d\n%s", code, out)
	}
	_ = os.WriteFile(filepath.Join(root, "topics", "scuola.md"), []byte("---\ntitle: scuola\nsummary: cambiato\n---\n"), 0o644)
	if code, out, _ = do(t, "-root", root, "lint"); code != 1 || !strings.Contains(out, "index.md: non aggiornato") {
		t.Errorf("lint dopo una modifica: exit %d\n%s", code, out)
	}
}

// TestUpgrade: senza -apply non cambia nulla; con -apply aggiorna config e
// file del progetto (con .bak), crea ciò che manca, rigenera index.md e non
// tocca le note; rilanciato, non ha più niente da fare.
func TestUpgrade(t *testing.T) {
	t.Chdir(t.TempDir())
	if code, _, errb := do(t, "init", "w"); code != 0 {
		t.Fatalf("init: %s", errb)
	}
	lib := filepath.Join("w", "library")
	cfg := filepath.Join(lib, ".zk", "config.toml")
	_ = os.WriteFile(cfg, []byte("vecchia\n"), 0o644)
	readme := filepath.Join("w", "README.md")
	_ = os.WriteFile(readme, []byte("mio readme\n"), 0o644)
	_ = os.Remove(filepath.Join("w", ".claude", "commands", "lint.md"))
	_ = os.RemoveAll(filepath.Join(lib, "entities"))
	_ = os.Remove(filepath.Join(lib, "index.md"))
	note := filepath.Join(lib, "topics", "mia.md")
	_ = os.WriteFile(note, []byte("---\ntitle: mia\n---\n"), 0o644)

	code, out, errb := do(t, "-root", "w", "upgrade")
	for _, want := range []string{
		"prova: nessuna modifica",
		"aggiorna: w/library/.zk/config.toml (copia del vecchio in w/library/.zk/config.toml.bak)",
		"aggiorna: w/README.md (copia del vecchio in w/README.md.bak)",
		"crea: w/.claude/commands/lint.md",
		"crea: w/library/entities/",
		"crea: w/library/index.md",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("prova: manca %q in\n%s%s", want, out, errb)
		}
	}
	if code != 0 {
		t.Fatalf("prova: exit %d", code)
	}
	if b, _ := os.ReadFile(cfg); string(b) != "vecchia\n" {
		t.Error("la prova ha modificato la config")
	}

	if code, out, errb = do(t, "-root", "w", "upgrade", "-apply"); code != 0 {
		t.Fatalf("apply: exit %d\n%s%s", code, out, errb)
	}
	want, _ := zkConfig.ReadFile("library/.zk/config.toml")
	if b, _ := os.ReadFile(cfg); !bytes.Equal(b, want) {
		t.Error("config non aggiornata")
	}
	if b, _ := os.ReadFile(cfg + ".bak"); string(b) != "vecchia\n" {
		t.Errorf("copia .bak = %q", b)
	}
	if b, _ := os.ReadFile(readme); !bytes.Contains(b, []byte("wizki init")) {
		t.Errorf("README.md non aggiornato: %q", b)
	}
	if b, _ := os.ReadFile(readme + ".bak"); string(b) != "mio readme\n" {
		t.Errorf("README.md.bak = %q", b)
	}
	for _, p := range []string{"library/entities/.gitkeep", "library/index.md", ".claude/commands/lint.md"} {
		if _, err := os.Stat(filepath.Join("w", p)); err != nil {
			t.Errorf("manca %s", p)
		}
	}
	if idx, _ := os.ReadFile(filepath.Join(lib, "index.md")); !strings.Contains(string(idx), "[[topics/mia|mia]]") {
		t.Errorf("index.md non rigenerato:\n%s", idx)
	}
	if b, _ := os.ReadFile(note); string(b) != "---\ntitle: mia\n---\n" {
		t.Errorf("nota modificata: %q", b)
	}

	if code, out, _ = do(t, "-root", "w", "upgrade"); code != 0 || !strings.Contains(out, "w/library è già aggiornata") {
		t.Errorf("secondo giro: exit %d\n%s", code, out)
	}
}

// TestUpgradeMigra: una wiki col layout precedente (wiki e .git nella stessa
// cartella) viene spostata in library/, con i file del progetto accanto; la
// prova non sposta nulla; dopo, -root sul progetto trova la wiki.
func TestUpgradeMigra(t *testing.T) {
	t.Chdir(t.TempDir())
	cfg, _ := zkConfig.ReadFile("library/.zk/config.toml")
	files := map[string]string{
		".git/HEAD":           "ref: refs/heads/master\n",
		".zk/config.toml":     string(cfg),
		".gitignore":          "/.zk/notebook.db\n",
		"log.md":              "# Log: w\n\nstoria\n",
		"overview.md":         "---\ntitle: Panoramica\nsummary: tesi\n---\n",
		"topics/mia.md":       "---\ntitle: mia\nsummary: s\n---\n",
		"raw/pdf/a.pdf":       "%PDF",
		"README.md":           "readme della versione prima\n",
		"inbox/da-leggere.md": "x",
	}
	for rel, c := range files {
		p := filepath.Join("w", rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte(c), 0o644)
	}

	code, out, errb := do(t, "-root", "w", "upgrade")
	for _, want := range []string{
		"crea: w/library/",
		"sposta: w/topics -> w/library/topics",
		"sposta: w/.zk -> w/library/.zk",
		"aggiorna: w/README.md (copia del vecchio in w/README.md.bak)",
		"crea: w/CLAUDE.md",
		"crea: w/library/entities/",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("prova: manca %q in\n%s%s", want, out, errb)
		}
	}
	// in prova non si propone di ricreare ciò che verrà spostato
	lines := strings.Split(out, "\n")
	for _, bad := range []string{"sposta: w/.git -> w/library/.git", "sposta: w/README.md -> w/library/README.md", "crea: w/library/topics/", "crea: w/library/log.md"} {
		if slices.Contains(lines, bad) {
			t.Errorf("prova: non atteso %q in\n%s", bad, out)
		}
	}
	if strings.Contains(out, "aggiorna: w/library/.zk/config.toml") {
		t.Errorf("prova: la config uguale va lasciata com'è\n%s", out)
	}
	if code != 0 {
		t.Fatalf("prova: exit %d", code)
	}
	if _, err := os.Stat(filepath.Join("w", "library")); err == nil {
		t.Fatal("la prova ha creato library/")
	}

	if code, out, errb = do(t, "-root", "w", "upgrade", "-apply"); code != 0 || !strings.Contains(out, "la wiki ora è in w/library") {
		t.Fatalf("apply: exit %d\n%s%s", code, out, errb)
	}
	for rel, c := range files {
		p := filepath.Join("w", "library", rel)
		switch rel {
		case ".git/HEAD", "README.md":
			p = filepath.Join("w", rel)
		}
		if rel == "README.md" {
			p += ".bak"
		}
		if b, _ := os.ReadFile(p); string(b) != c {
			t.Errorf("%s = %q, atteso %q", p, b, c)
		}
	}
	for _, p := range []string{"CLAUDE.md", ".claude/commands/ingest.md", "library/entities/.gitkeep", "library/index.md"} {
		if _, err := os.Stat(filepath.Join("w", p)); err != nil {
			t.Errorf("manca %s", p)
		}
	}
	if _, err := os.Stat(filepath.Join("w", "topics")); err == nil {
		t.Error("topics/ è rimasta nella radice")
	}
	if code, out, _ = do(t, "-root", "w", "upgrade"); code != 0 || !strings.Contains(out, "è già aggiornata") {
		t.Errorf("secondo giro: exit %d\n%s", code, out)
	}
	if code, _, errb = do(t, "init", "w"); code != 0 {
		t.Errorf("init dopo la migrazione: exit %d %s", code, errb)
	}
}

// TestUpgradeRepoWizki: la library/ del repo di wizki è una wiki senza
// progetto: upgrade non scrive README.md o CLAUDE.md nel repo.
func TestUpgradeRepoWizki(t *testing.T) {
	t.Chdir(t.TempDir())
	_ = os.MkdirAll(".git", 0o755)
	_ = os.WriteFile("go.mod", []byte("module wizki\n\ngo 1.25\n"), 0o644)
	_ = os.WriteFile("README.md", []byte("readme di wizki\n"), 0o644)
	cfg, _ := zkConfig.ReadFile("library/.zk/config.toml")
	_ = os.MkdirAll(filepath.Join("library", ".zk"), 0o755)
	_ = os.WriteFile(filepath.Join("library", ".zk", "config.toml"), cfg, 0o644)
	if code, out, errb := do(t, "upgrade", "-apply"); code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errb)
	}
	if b, _ := os.ReadFile("README.md"); string(b) != "readme di wizki\n" {
		t.Errorf("README.md del repo toccato: %q", b)
	}
	for _, p := range []string{"CLAUDE.md", ".claude", "README.md.bak"} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("creato %s nel repo di wizki", p)
		}
	}
}

// TestUpgradeNonWiki: una cartella senza .zk/config.toml non viene toccata.
func TestUpgradeNonWiki(t *testing.T) {
	dir := t.TempDir()
	code, _, errb := do(t, "-root", dir, "upgrade", "-apply")
	if code != 1 || !strings.Contains(errb, "non sembra una wiki") {
		t.Errorf("exit %d: %s", code, errb)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("creati file in una cartella che non è una wiki: %v", entries)
	}
}

// TestExtractDocConImmagini: un .md della inbox va in raw/doc con le sue
// immagini locali; il testo punta ai nuovi path; l'id è lo SHA del .md.
func TestExtractDocConImmagini(t *testing.T) {
	root := wikiDir(t)
	in := filepath.Join(root, "inbox")
	_ = os.MkdirAll(filepath.Join(in, "img"), 0o755)
	_ = os.WriteFile(filepath.Join(in, "img", "Foto 1.png"), []byte("PNG"), 0o644)
	md := filepath.Join(in, "Nota.md")
	_ = os.WriteFile(md, []byte("![f](img/Foto%201.png)\n![r](https://h/r.png)\n"), 0o644)

	code, out, errb := do(t, "-root", root, "extract", md)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	path, _ := extractOut(t, out)
	if want := filepath.Join(root, "raw", "text", "nota-md.md"); path != want {
		t.Errorf("path = %q", path)
	}
	if b, _ := os.ReadFile(path); string(b) != "![f](raw/assets/nota/foto-1.png)\n![r](https://h/r.png)\n" {
		t.Errorf("testo = %q", b)
	}
	for _, p := range []string{"raw/doc/nota.md", "raw/assets/nota/foto-1.png"} {
		if _, err := os.Stat(filepath.Join(root, p)); err != nil {
			t.Errorf("manca %s", p)
		}
	}
	if !strings.Contains(errb, "1 immagine locale") || !strings.Contains(errb, "1 immagine remota non scaricata") {
		t.Errorf("stderr = %q", errb)
	}
}

// TestExtractDestinazioneEsistenteNonToccaNulla: se il testo esiste già in
// raw/text, niente viene spostato (né la fonte né le sue immagini).
func TestExtractDestinazioneEsistenteNonToccaNulla(t *testing.T) {
	root := wikiDir(t)
	in := filepath.Join(root, "inbox")
	_ = os.MkdirAll(in, 0o755)
	_ = os.WriteFile(filepath.Join(in, "a.png"), []byte("PNG"), 0o644)
	md := filepath.Join(in, "x.md")
	_ = os.WriteFile(md, []byte("![](a.png)\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(root, "raw", "text"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "raw", "text", "x-md.md"), []byte("vecchio"), 0o644)

	code, _, errb := do(t, "-root", root, "extract", md)
	if code != 1 || !strings.Contains(errb, "esiste già") {
		t.Errorf("exit %d: %s", code, errb)
	}
	for _, p := range []string{md, filepath.Join(in, "a.png")} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s spostato", p)
		}
	}
}

// TestExtractImmagineConOCR: l'immagine va in raw/assets, il testo ha il
// riferimento e l'OCR; senza OCR solo il riferimento, con un avviso.
func TestExtractImmagineConOCR(t *testing.T) {
	root := wikiDir(t)
	img := filepath.Join(t.TempDir(), "Cartello.PNG")
	_ = os.WriteFile(img, []byte("PNG-1"), 0o644)
	fakeBin(t, "tesseract", `case "$1" in
  --list-langs) printf 'List of available languages (1):\nita\n' ;;
  *) printf 'CIAO\n' ;;
esac
`)
	code, out, errb := do(t, "-root", root, "extract", img)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	path, _ := extractOut(t, out)
	if b, _ := os.ReadFile(path); string(b) != "![cartello](raw/assets/cartello.png)\n\n## Testo (OCR)\n\nCIAO\n" {
		t.Errorf("testo = %q", b)
	}

	img2 := filepath.Join(t.TempDir(), "altra.png")
	_ = os.WriteFile(img2, []byte("PNG-2"), 0o644)
	code, out, errb = do(t, "-root", root, "-ocr-lang", "klingon", "extract", img2)
	path, _ = extractOut(t, out)
	if b, _ := os.ReadFile(path); code != 0 || string(b) != "![altra](raw/assets/altra.png)\n" || !strings.Contains(errb, "niente OCR") {
		t.Errorf("senza OCR: exit %d, testo %q, err %q", code, b, errb)
	}
}

// TestExtractDuplicatoTraTipi: lo stesso contenuto già acquisito con un altro
// nome (in raw/doc) è un duplicato anche se cambia l'estensione del tipo doc.
func TestExtractDuplicatoTraTipi(t *testing.T) {
	root := wikiDir(t)
	a := filepath.Join(t.TempDir(), "a.md")
	_ = os.WriteFile(a, []byte("uguale\n"), 0o644)
	if code, _, errb := do(t, "-root", root, "extract", a); code != 0 {
		t.Fatalf("prima: %s", errb)
	}
	b := filepath.Join(t.TempDir(), "b.txt")
	_ = os.WriteFile(b, []byte("uguale\n"), 0o644)
	if code, _, errb := do(t, "-root", root, "extract", b); code != 5 || !strings.Contains(errb, "raw/doc/a.md") {
		t.Errorf("exit %d: %s", code, errb)
	}
}

// TestExtractVuotoETipoIgnoto: testo vuoto -> 3, tipo non supportato -> 1; la fonte resta.
func TestExtractVuotoETipoIgnoto(t *testing.T) {
	root := wikiDir(t)
	v := filepath.Join(t.TempDir(), "v.txt")
	_ = os.WriteFile(v, []byte("\n"), 0o644)
	if code, _, _ := do(t, "-root", root, "extract", v); code != 3 {
		t.Errorf("vuoto: exit %d", code)
	}
	x := filepath.Join(t.TempDir(), "x.docx")
	_ = os.WriteFile(x, []byte("d"), 0o644)
	if code, _, errb := do(t, "-root", root, "extract", x); code != 1 || !strings.Contains(errb, "non supportato") {
		t.Errorf("ignoto: exit %d %s", code, errb)
	}
	for _, p := range []string{v, x} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s spostato", p)
		}
	}
}

// TestInbox: elenco ordinato, senza le immagini allegate ai documenti.
func TestInbox(t *testing.T) {
	root := wikiDir(t)
	in := filepath.Join(root, "inbox")
	_ = os.MkdirAll(in, 0o755)
	files := map[string]string{
		"z.png": "x", "allegato.png": "x", "a.pdf": "x", ".gitkeep": "",
		"p.html": `<p>x</p><img src="allegato.png">`, "n.docx": "x",
	}
	for f, c := range files {
		_ = os.WriteFile(filepath.Join(in, f), []byte(c), 0o644)
	}
	code, out, errb := do(t, "-root", root, "inbox")
	if code != 0 || out != "a.pdf\np.html\nz.png\n" {
		t.Errorf("exit %d, out %q, err %q", code, out, errb)
	}
}

// TestMain: nei test nessuno risponde alle domande, qualunque sia lo stdin.
func TestMain(m *testing.M) {
	interactive = func() bool { return false }
	// la cache degli hash non deve finire nella cache vera dell'utente
	cache, err := os.MkdirTemp("", "wizki-test-cache-")
	if err != nil {
		panic(err)
	}
	os.Setenv("XDG_CACHE_HOME", cache)
	code := m.Run()
	os.RemoveAll(cache)
	os.Exit(code)
}

// onlyBins sostituisce il PATH con una cartella che contiene solo questi
// eseguibili finti (nome -> script sh).
func onlyBins(t *testing.T, bins map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, script := range bins {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	return dir
}

// TestDepsPropostaSenzaTerminale: elenca ciò che manca e stampa il comando
// di installazione, senza lanciarlo; exit 1.
func TestDepsPropostaSenzaTerminale(t *testing.T) {
	onlyBins(t, map[string]string{
		"git":       "",
		"pacman":    "",
		"tesseract": `printf 'List of available languages (1):\neng\n'`,
	})
	code, out, _ := do(t, "deps")
	for _, want := range []string{
		"✗ pdftotext", "✓ tesseract ", "✗ tesseract-ita", "✗ zk",
		"sudo pacman -S --needed poppler tesseract-data-ita zk",
		"Lancialo in un terminale",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("manca %q in:\n%s", want, out)
		}
	}
	if code != 1 {
		t.Errorf("exit %d", code)
	}
}

// TestDepsInstallaSeConfermato: con un terminale e la risposta "s" lancia il
// comando proposto, poi ricontrolla.
func TestDepsInstallaSeConfermato(t *testing.T) {
	log := filepath.Join(t.TempDir(), "sudo.log")
	onlyBins(t, map[string]string{
		"git": "", "pdftotext": "", "pdftoppm": "", "zk": "", "brew": "",
		"tesseract": `printf 'List of available languages (1):\neng\n'`,
	})
	interactive = func() bool { return true }
	stdin = strings.NewReader("s\n")
	t.Cleanup(func() { interactive = func() bool { return false }; stdin = os.Stdin })
	// brew non usa sudo: il finto brew registra gli argomenti
	_ = os.WriteFile(filepath.Join(filepath.Dir(lookPathOrFail(t, "brew")), "brew"), []byte("#!/bin/sh\necho \"$@\" > "+log+"\n"), 0o755)

	_, out, _ := do(t, "deps")
	if b, _ := os.ReadFile(log); strings.TrimSpace(string(b)) != "install tesseract-lang" {
		t.Errorf("comando lanciato = %q\n%s", b, out)
	}
	if strings.Count(out, "Dipendenze:") != 2 {
		t.Errorf("atteso un secondo controllo dopo l'installazione:\n%s", out)
	}
}

func lookPathOrFail(t *testing.T, name string) string {
	t.Helper()
	p, err := exec.LookPath(name)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestInitSenzaGit: senza git, init si ferma prima di creare qualsiasi cosa.
func TestInitSenzaGit(t *testing.T) {
	t.Chdir(t.TempDir())
	onlyBins(t, map[string]string{"zk": ""})
	code, _, errb := do(t, "init", "w")
	if code != 1 || !strings.Contains(errb, "manca git") {
		t.Errorf("exit %d: %s", code, errb)
	}
	if _, err := os.Stat("w"); err == nil {
		t.Error("init ha creato la cartella senza git")
	}
}

// TestRawRemota: wizki raw sposta raw/ in una cartella "remota" (prova, poi
// -apply), extract scrive lì attraverso il link; se la condivisione non è
// montata (marcatore assente) extract esce con 6 e la fonte resta in inbox.
func TestRawRemota(t *testing.T) {
	t.Chdir(t.TempDir())
	if code, _, errb := do(t, "init", "w"); code != 0 {
		t.Fatalf("init: %s", errb)
	}
	old := filepath.Join("w", "library", "inbox", "vecchio.md")
	_ = os.WriteFile(old, []byte("prima\n"), 0o644)
	if code, _, errb := do(t, "-root", "w", "extract", old); code != 0 {
		t.Fatalf("extract locale: %s", errb)
	}
	nas := t.TempDir()

	code, out, errb := do(t, "-root", "w", "raw", nas)
	if code != 0 || !strings.Contains(out, "prova: nessuna modifica") {
		t.Fatalf("prova: exit %d\n%s%s", code, out, errb)
	}
	if fi, _ := os.Lstat(filepath.Join("w", "library", "raw")); fi.Mode()&os.ModeSymlink != 0 {
		t.Fatal("la prova ha creato il link")
	}
	if code, out, errb = do(t, "-root", "w", "raw", nas, "-apply"); code != 0 {
		t.Fatalf("apply: exit %d\n%s%s", code, out, errb)
	}
	if b, _ := os.ReadFile(filepath.Join(nas, "doc", "vecchio.md")); string(b) != "prima\n" {
		t.Errorf("originale non copiato: %q", b)
	}
	// il marcatore porta il nome del progetto, non "library"
	if b, _ := os.ReadFile(filepath.Join(nas, ".wizki-raw")); core.RawMarkerWiki(string(b)) != "w" {
		t.Errorf("marcatore = %q", b)
	}
	if target, _ := os.Readlink(filepath.Join("w", "library", "raw")); target != nas {
		t.Errorf("link = %q", target)
	}
	backups, _ := filepath.Glob(filepath.Join("w", "library", "raw.local-*", "doc", "vecchio.md"))
	if len(backups) != 1 {
		t.Errorf("manca la copia locale: %v", backups)
	}
	if code, out, _ = do(t, "-root", "w", "raw", nas); code != 0 || !strings.Contains(out, "è già in") {
		t.Errorf("secondo giro: %s", out)
	}

	nuovo := filepath.Join("w", "library", "inbox", "nuovo.md")
	_ = os.WriteFile(nuovo, []byte("dopo\n"), 0o644)
	if code, _, errb = do(t, "-root", "w", "extract", nuovo); code != 0 {
		t.Fatalf("extract remoto: %s", errb)
	}
	if _, err := os.Stat(filepath.Join(nas, "doc", "nuovo.md")); err != nil {
		t.Error("la fonte non è finita nella cartella remota")
	}

	_ = os.Remove(filepath.Join(nas, ".wizki-raw")) // come un punto di mount vuoto
	terzo := filepath.Join("w", "library", "inbox", "terzo.md")
	_ = os.WriteFile(terzo, []byte("ancora\n"), 0o644)
	if code, _, errb = do(t, "-root", "w", "extract", terzo); code != 6 || !strings.Contains(errb, "montata") {
		t.Errorf("non montata: exit %d %s", code, errb)
	}
	if _, err := os.Stat(terzo); err != nil {
		t.Error("la fonte doveva restare in inbox")
	}
	if code, _, _ = do(t, "-root", "w", "upgrade", "-apply"); code != 6 {
		t.Errorf("upgrade con raw non montata: exit %d", code)
	}
}

// TestInitLocaleEn: `init <nome> --locale en` crea una wiki tutta in inglese
// (config e template zk, panoramica, indice, messaggi), e i comandi successivi
// la riconoscono dalla config senza bisogno di flag.
func TestInitLocaleEn(t *testing.T) {
	t.Chdir(t.TempDir())
	code, out, errb := do(t, "init", "mine", "--locale", "en")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if !strings.Contains(out, `project "mine" ready`) || !strings.Contains(out, "created: mine/library/log.md") {
		t.Errorf("out = %s", out)
	}
	lib := filepath.Join("mine", "library")
	for rel, src := range map[string]string{
		"library/.zk/config.toml":         "locales/en/zk/config.toml",
		"library/.zk/templates/entity.md": "locales/en/zk/templates/entity.md",
		"README.md":                       "locales/en/README.md",
		"CLAUDE.md":                       "CLAUDE.md",
	} {
		got, _ := os.ReadFile(filepath.Join("mine", rel))
		want, _ := zkConfig.ReadFile(src)
		if len(want) == 0 || !bytes.Equal(got, want) {
			t.Errorf("%s diverso da %s", rel, src)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(lib, "overview.md")); !strings.Contains(string(b), "## Open questions") {
		t.Errorf("overview.md = %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(lib, "index.md")); !strings.Contains(string(b), "## Topics (0)\n\n_(no pages)_") {
		t.Errorf("index.md = %q", b)
	}
	// i comandi sulla wiki parlano inglese anche senza flag
	_ = os.WriteFile(filepath.Join(lib, "sources", "a.md"), []byte("---\ntitle: A\nsummary: s\npublished: unknown\n---\n"), 0o644)
	fakeBin(t, "zk", `exit 0`)
	code, out, _ = do(t, "-root", "mine", "lint")
	if code != 1 || !strings.Contains(out, "index.md: out of date: run `wizki index`") || strings.Contains(out, "published:") {
		t.Errorf("lint: exit %d\n%s", code, out)
	}
	if code, out, _ = do(t, "-root", "mine", "upgrade"); code != 0 || !strings.Contains(out, "is already up to date") {
		t.Errorf("upgrade: exit %d\n%s", code, out)
	}
	// rilanciata senza --locale, init completa la wiki nella sua lingua
	_ = os.Remove(filepath.Join(lib, ".zk", "templates", "topic.md"))
	if code, out, errb = do(t, "init", "mine"); code != 0 || !strings.Contains(out, "already there: mine/library/log.md") {
		t.Fatalf("seconda init: exit %d\n%s%s", code, out, errb)
	}
	got, _ := os.ReadFile(filepath.Join(lib, ".zk", "templates", "topic.md"))
	if want, _ := zkConfig.ReadFile("locales/en/zk/templates/topic.md"); !bytes.Equal(got, want) {
		t.Errorf("topic.md ricreato in un'altra lingua: %q", got)
	}
}

// TestInitLocaleConflitto: una wiki in inglese non si completa in italiano.
func TestInitLocaleConflitto(t *testing.T) {
	t.Chdir(t.TempDir())
	if code, _, errb := do(t, "init", "--locale=en", "mine"); code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	code, _, errb := do(t, "init", "mine", "--locale", "it")
	if code != 1 || !strings.Contains(errb, `è una wiki in lingua "en"`) {
		t.Errorf("exit %d: %s", code, errb)
	}
}

// TestLocaleSconosciuta: una lingua che non c'è è un errore, prima di creare qualcosa.
func TestLocaleSconosciuta(t *testing.T) {
	t.Chdir(t.TempDir())
	if code, _, errb := do(t, "init", "w", "--locale", "fr"); code != 1 || !strings.Contains(errb, `"fr" non disponibile`) {
		t.Errorf("init: exit %d: %s", code, errb)
	}
	if _, err := os.Stat("w"); err == nil {
		t.Error("creata la wiki con una lingua sconosciuta")
	}
	if code, _, errb := do(t, "-locale", "fr", "deps"); code != 2 || !strings.Contains(errb, "fr") {
		t.Errorf("-locale fr: exit %d: %s", code, errb)
	}
	if code, _, errb := do(t, "init", "w", "--locale"); code != 1 || !strings.Contains(errb, "uso: wizki init") {
		t.Errorf("--locale senza valore: exit %d: %s", code, errb)
	}
}

// TestLocaleGlobaleSenzaWiki: -locale vale per i comandi che non hanno una wiki.
func TestLocaleGlobaleSenzaWiki(t *testing.T) {
	if code, _, errb := do(t, "-locale", "en", "boh"); code != 1 || !strings.Contains(errb, `error: unknown command "boh"`) {
		t.Errorf("exit %d: %s", code, errb)
	}
}

// TestZkDirsCompleti: ogni lingua del dizionario ha la sua configurazione zk,
// con gli stessi file.
func TestZkDirsCompleti(t *testing.T) {
	ref, err := zkFiles(i18n.DefaultCode)
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range i18n.Codes() {
		files, err := zkFiles(code)
		if err != nil {
			t.Fatalf("%s: %v", code, err)
		}
		if len(files) != len(ref) {
			t.Errorf("%s: %d file, in %s %d", code, len(files), i18n.DefaultCode, len(ref))
		}
		if lang := core.ConfigLanguage(string(files[filepath.Join(".zk", "config.toml")])); lang != code {
			t.Errorf("%s: language = %q nella config", code, lang)
		}
	}
}

// writeEpub scrive in dir/name un EPUB minimo: un capitolo con un'immagine e,
// se drm, il capitolo segnato come cifrato in encryption.xml.
func writeEpub(t *testing.T, dir, name string, drm bool) string {
	t.Helper()
	files := map[string]string{
		"mimetype":               "application/epub+zip",
		"META-INF/container.xml": `<container><rootfiles><rootfile full-path="book.opf"/></rootfiles></container>`,
		"book.opf": `<package><metadata><title>Il libro</title><creator>Anna Verdi</creator><date>2021</date></metadata>
<manifest><item id="c" href="c.xhtml"/><item id="i" href="cover.jpg"/></manifest><spine><itemref idref="c"/></spine></package>`,
		"c.xhtml":   `<html><body><h1>Inizio</h1><p>Il primo capitolo.</p><img src="cover.jpg" alt="Copertina"/></body></html>`,
		"cover.jpg": "JPG",
	}
	if drm {
		files["META-INF/encryption.xml"] = `<encryption><EncryptedData><CipherData><CipherReference URI="c.xhtml"/></CipherData></EncryptedData></encryption>`
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for n, body := range files {
		w, _ := zw.Create(n)
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestExtractEpub: originale in raw/epub/, copertina in raw/assets/<stem>/,
// testo con metadati e capitolo; la inbox lo elenca prima di acquisirlo.
func TestExtractEpub(t *testing.T) {
	root := wikiDir(t)
	inboxDir := filepath.Join(root, "inbox")
	_ = os.MkdirAll(inboxDir, 0o755)
	src := writeEpub(t, inboxDir, "Il Libro.epub", false)

	if code, out, errb := do(t, "-root", root, "inbox"); code != 0 || out != "Il Libro.epub\n" {
		t.Errorf("inbox: code=%d out=%q err=%q", code, out, errb)
	}
	code, out, errb := do(t, "-root", root, "extract", src)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if !strings.Contains(errb, "1 immagine del libro") {
		t.Errorf("stderr = %q", errb)
	}
	path, _ := extractOut(t, out)
	if want := filepath.Join(root, "raw", "text", "il-libro-epub.md"); path != want {
		t.Errorf("path = %q, want %q", path, want)
	}
	b, _ := os.ReadFile(path)
	want := "# Il libro\n\n- Autore: Anna Verdi\n- Data: 2021\n\n# Inizio\n\nIl primo capitolo.\n\n![Copertina](raw/assets/il-libro/cover.jpg)\n"
	if string(b) != want {
		t.Errorf("testo = %q, want %q", b, want)
	}
	if img, _ := os.ReadFile(filepath.Join(root, "raw", "assets", "il-libro", "cover.jpg")); string(img) != "JPG" {
		t.Error("copertina non in raw/assets/il-libro/")
	}
	if _, err := os.Stat(filepath.Join(root, "raw", "epub", "il-libro.epub")); err != nil {
		t.Error("EPUB non in raw/epub")
	}
	if _, err := os.Stat(src); err == nil {
		t.Error("l'EPUB doveva lasciare la inbox")
	}
}

// TestExtractEpubDRM: exit 3, l'EPUB resta in inbox e raw/ non cambia.
func TestExtractEpubDRM(t *testing.T) {
	root := wikiDir(t)
	src := writeEpub(t, t.TempDir(), "protetto.epub", true)
	code, _, errb := do(t, "-root", root, "extract", src)
	if code != 3 || !strings.Contains(errb, "DRM") {
		t.Errorf("code=%d err=%q", code, errb)
	}
	if _, err := os.Stat(src); err != nil {
		t.Error("l'EPUB doveva restare dov'era")
	}
	if _, err := os.Stat(filepath.Join(root, "raw")); err == nil {
		t.Error("raw/ non doveva essere creata")
	}
}

// TestRootDefaultCartellaCorrente: senza -root né WIKI_ROOT, se la cartella
// corrente è una wiki wizki lavora lì invece che in library/.
func TestRootDefaultCartellaCorrente(t *testing.T) {
	t.Setenv("WIKI_ROOT", "")
	root := wikiDir(t)
	if err := os.Mkdir(filepath.Join(root, "inbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	code, out, errb := do(t, "inbox")
	if code != 0 {
		t.Errorf("exit %d, out %q, err %q", code, out, errb)
	}
}

// TestComandoSuNonWikiMostraPathAssoluto: un comando di wiki su una cartella
// che non è una wiki si ferma subito e mostra il percorso assoluto cercato.
func TestComandoSuNonWikiMostraPathAssoluto(t *testing.T) {
	t.Setenv("WIKI_ROOT", "")
	dir := t.TempDir()
	t.Chdir(dir)
	code, _, errb := do(t, "lint")
	want := filepath.Join(dir, "library") + " non sembra una wiki"
	if code != 1 || !strings.Contains(errb, want) {
		t.Errorf("exit %d, err %q, voglio %q", code, errb, want)
	}
}

// writeZip scrive uno zip con questi file (nome -> contenuto).
func writeZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// claudeExportDir crea una cartella con un export di Claude: due chat in
// conversations-000.zip (la seconda con il testo dato) e i dati dell'account.
func claudeExportDir(t *testing.T, second string) string {
	return claudeExportNamed(t, "Pane", "Vino", second)
}

// claudeExportNamed è come claudeExportDir, con i titoli delle due chat.
func claudeExportNamed(t *testing.T, pane, vino, second string) string {
	t.Helper()
	dir := t.TempDir()
	convs := `[
	 {"uuid":"11111111-a","name":"` + pane + `","created_at":"2026-08-01T10:00:00Z","chat_messages":[
	  {"uuid":"m1","sender":"human","text":"Come si fa il pane?","created_at":"2026-08-01T10:00:00Z"}]},
	 {"uuid":"22222222-b","name":"` + vino + `","created_at":"2026-09-01T10:00:00Z","chat_messages":[
	  {"uuid":"m2","sender":"human","text":"` + second + `","created_at":"2026-09-01T10:00:00Z"}]}]`
	writeZip(t, filepath.Join(dir, "conversations-000.zip"), map[string]string{"conversations.json": convs})
	writeZip(t, filepath.Join(dir, "light_metadata-000.zip"), map[string]string{"users.json": "[]"})
	return dir
}

// TestClaude: -list numera senza scrivere; poi le fonti vanno in inbox (path
// su stdout), si acquisiscono con extract, e al giro dopo risultano già in
// inbox, acquisite o cambiate; -only e -kind restringono la scelta.
func TestClaude(t *testing.T) {
	root := wikiDir(t)
	export := claudeExportDir(t, "Rosso o bianco?")
	inbox := filepath.Join(root, "inbox")

	code, out, errb := do(t, "-root", root, "claude", export, "-list")
	if code != 0 || !strings.Contains(out, "   1  chat     2026-08-01     1  nuova       Pane") ||
		!strings.Contains(out, "   2  chat     2026-09-01     1  nuova       Vino") || !strings.Contains(errb, "dati dell'account") {
		t.Fatalf("list: exit %d\nout %s\nerr %s", code, out, errb)
	}
	if exists(filepath.Join(root, "inbox")) {
		t.Error("-list non deve scrivere nulla")
	}

	code, out, errb = do(t, "-root", root, "claude", "-only", "2", export)
	vino := filepath.Join(inbox, "claude-chat-2026-09-01-vino-22222222.md")
	if code != 0 || out != vino+"\n" || !strings.Contains(errb, "1 nuove in inbox") || !strings.Contains(errb, "1 escluse dai filtri") {
		t.Fatalf("only: exit %d, out %q, err %q", code, out, errb)
	}
	if code, _, errb := do(t, "-root", root, "extract", vino); code != 0 {
		t.Fatalf("extract: exit %d, err %q", code, errb)
	}

	code, out, errb = do(t, "-root", root, "claude", export)
	pane := filepath.Join(inbox, "claude-chat-2026-08-01-pane-11111111.md")
	if code != 0 || out != pane+"\n" || !strings.Contains(errb, "1 nuove in inbox, 0 già in inbox, 1 già acquisite") {
		t.Fatalf("tutte: exit %d, out %q, err %q", code, out, errb)
	}

	// export nuovo: la chat acquisita è cambiata, quella in inbox resta com'è
	export = claudeExportDir(t, "Rosso, bianco o rosato?")
	code, out, errb = do(t, "-root", root, "claude", export)
	if code != 0 || out != "" || !strings.Contains(errb, "0 nuove in inbox, 1 già in inbox, 0 già acquisite, 1 cambiate") ||
		!strings.Contains(errb, "cambiata dopo l'acquisizione") {
		t.Fatalf("cambiata: exit %d, out %q, err %q", code, out, errb)
	}
	// export ancora più nuovo: le due chat hanno cambiato titolo, ma sono le stesse
	renamed := claudeExportNamed(t, "Pane fatto in casa", "Vini", "Rosso o bianco?")
	code, out, errb = do(t, "-root", root, "claude", renamed)
	if code != 0 || out != "" || !strings.Contains(errb, "0 nuove in inbox, 1 già in inbox, 0 già acquisite, 1 cambiate") ||
		!strings.Contains(errb, "claude-chat-2026-09-01-vino-22222222.md") {
		t.Fatalf("rinominate: exit %d, out %q, err %q", code, out, errb)
	}

	code, out, _ = do(t, "-root", root, "claude", export, "-list", "-kind", "chat", "-since", "2026-09-01")
	if code != 0 || strings.Contains(out, "Pane") || !strings.Contains(out, "cambiata    Vino") {
		t.Errorf("list filtrata: exit %d\n%s", code, out)
	}
}

// TestClaudeErrori: manifest al posto dei dati, cartella senza export,
// selezioni e opzioni sbagliate; nessuna scrive nella inbox.
func TestClaudeErrori(t *testing.T) {
	root := wikiDir(t)
	manifest := filepath.Join(t.TempDir(), "manifest-x.json")
	_ = os.WriteFile(manifest, []byte(`{"data_files":[{"export_url":"https://claude.ai/export/x","filename":"a.zip"}]}`), 0o644)
	export := claudeExportDir(t, "x")
	cases := map[string][]string{
		"è il manifest":      {"claude", manifest},
		"nessun file":        {"claude", t.TempDir()},
		"ma gli elementi":    {"claude", export, "-only", "3"},
		"selezione":          {"claude", export, "-only", "2-1"},
		"tipo sconosciuto":   {"claude", export, "-kind", "foto"},
		"data non valida":    {"claude", export, "-since", "ieri"},
		"uso: wizki [-root ": {"claude", export, "altro"},
	}
	for want, args := range cases {
		code, _, errb := do(t, append([]string{"-root", root}, args...)...)
		if code == 0 || !strings.Contains(errb, want) {
			t.Errorf("%v: exit %d, err %q, voglio %q", args, code, errb, want)
		}
	}
	if exists(filepath.Join(root, "inbox")) {
		t.Error("gli errori non devono scrivere nella inbox")
	}
}

// exists dice se il path esiste.
func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
