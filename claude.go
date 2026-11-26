package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wizki/core"
	"wizki/fx"
	"wizki/i18n"
)

// claudeStatus è lo stato di un elemento dell'export rispetto alla wiki.
type claudeStatus int

const (
	statusNew      claudeStatus = iota // da scrivere in inbox
	statusInbox                        // già in inbox, non ancora acquisito
	statusIngested                     // già acquisito, con lo stesso contenuto
	statusChanged                      // già acquisito, ma l'export ora è diverso
)

func (s claudeStatus) label(d *i18n.Dict) string {
	return [...]string{d.ClaudeStatusNew, d.ClaudeStatusInbox, d.ClaudeStatusIngested, d.ClaudeStatusChanged}[s]
}

// claudeArgs legge gli argomenti di `claude`: l'export (prima o dopo le
// opzioni) e le opzioni di selezione.
type claudeArgs struct {
	export string
	list   bool
	only   func(int) bool
	maxN   int // il numero più alto chiesto da -only, per segnalare gli sbagli
	kinds  map[core.ClaudeKind]bool
	since  time.Time
}

func parseClaudeArgs(args []string, errw io.Writer) (claudeArgs, error) {
	d := i18n.T()
	var a claudeArgs
	fs := flag.NewFlagSet("claude", flag.ContinueOnError)
	fs.SetOutput(errw)
	fs.BoolVar(&a.list, "list", false, d.ClaudeFlagList)
	only := fs.String("only", "", d.ClaudeFlagOnly)
	kind := fs.String("kind", "", d.ClaudeFlagKind)
	since := fs.String("since", "", d.ClaudeFlagSince)
	usage := fmt.Errorf(d.Usage, d.UsageClaude)
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		a.export, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return a, usage
	}
	if a.export == "" && fs.NArg() > 0 {
		a.export = fs.Arg(0)
	} else if fs.NArg() > 0 {
		return a, usage
	}
	if a.export == "" || fs.NArg() > 1 {
		return a, usage
	}
	var err error
	if *only != "" {
		if a.only, a.maxN, err = core.ParseSelection(*only); err != nil {
			return a, err
		}
	}
	if a.kinds, err = core.ParseKinds(*kind); err != nil {
		return a, err
	}
	if *since != "" {
		if a.since, err = time.Parse("2006-01-02", *since); err != nil {
			return a, fmt.Errorf(d.ClaudeBadSince, *since)
		}
	}
	return a, nil
}

// claudeExport porta un export dei dati di Claude nella inbox: una fonte .md
// per chat, progetto, documento di progetto, memoria, design e pagina. Gli
// elementi sono numerati per data; -list li mostra senza scrivere nulla,
// -only/-kind/-since restringono la scelta. Non sovrascrive nulla: un
// elemento già in inbox o già acquisito (in raw/doc/, riconosciuto da tipo e id,
// anche se ha cambiato titolo) si salta, e
// se l'export ora è diverso lo segnala. Su stdout stampa i path scritti, uno
// per riga, nell'ordine in cui acquisirli; il riepilogo va su stderr.
func claudeExport(root string, args []string, out, errw io.Writer) error {
	d := i18n.T()
	a, err := parseClaudeArgs(args, errw)
	if err != nil {
		return err
	}
	if err := fx.CheckRaw(root); err != nil {
		return err
	}
	files, err := fx.LoadClaudeExport(a.export)
	if err != nil {
		return err
	}
	items, skips := core.ParseClaudeExport(files)
	if a.only != nil && a.maxN > len(items) {
		return fmt.Errorf(d.ClaudeOnlyTooHigh, a.maxN, len(items))
	}
	inboxDir := filepath.Join(root, "inbox")
	rawDoc := filepath.Join(root, "raw", "doc")

	// le fonti già scritte da un export precedente, per chiave (tipo e id):
	// così un elemento che ha cambiato titolo non si scrive una seconda volta
	inInbox, err := claudeFiles(inboxDir)
	if err != nil {
		return err
	}
	// extract mette l'originale in raw/doc/ con il nome slug: il nostro lo è già
	ingested, err := claudeFiles(rawDoc)
	if err != nil {
		return err
	}
	changedAs := map[string]string{} // chiave -> nome della fonte acquisita
	status := func(it core.ClaudeItem) (claudeStatus, error) {
		if _, ok := inInbox[it.Key()]; ok {
			return statusInbox, nil
		}
		name, ok := ingested[it.Key()]
		if !ok {
			return statusNew, nil
		}
		old, err := os.ReadFile(filepath.Join(rawDoc, name))
		if err != nil {
			return 0, err
		}
		if core.SameContent(old, []byte(it.Body)) {
			return statusIngested, nil
		}
		changedAs[it.Key()] = name
		return statusChanged, nil
	}
	keep := func(n int, it core.ClaudeItem) bool {
		return (a.only == nil || a.only(n)) &&
			(a.kinds == nil || a.kinds[it.Kind]) &&
			(a.since.IsZero() || !it.Created.Before(a.since))
	}

	if a.list {
		cols := strings.Fields(d.ClaudeListHeader)
		fmt.Fprintf(out, listRow, cols[0], cols[1], cols[2], cols[3], cols[4], cols[5])
		for i, it := range items {
			if !keep(i+1, it) {
				continue
			}
			st, err := status(it)
			if err != nil {
				return err
			}
			msgs := "-"
			if it.Messages > 0 {
				msgs = fmt.Sprint(it.Messages)
			}
			date := core.PublishedUnknown()
			if !it.Created.IsZero() {
				date = it.Created.UTC().Format("2006-01-02")
			}
			fmt.Fprintf(out, listRow, fmt.Sprint(i+1), it.Kind, date, msgs, st.label(d), it.Title)
		}
		printSkips(skips, errw)
		return nil
	}

	if err := os.MkdirAll(inboxDir, 0o755); err != nil {
		return err
	}
	var counts [4]int
	filtered := 0
	for i, it := range items {
		if !keep(i+1, it) {
			filtered++
			continue
		}
		st, err := status(it)
		if err != nil {
			return err
		}
		counts[st]++
		switch st {
		case statusChanged:
			fmt.Fprintf(errw, d.ClaudeChanged+"\n", changedAs[it.Key()])
		case statusNew:
			p := filepath.Join(inboxDir, it.FileName())
			// O_EXCL: mai sovrascrivere, nemmeno se il file compare nel frattempo
			f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
			if err != nil {
				return err
			}
			_, werr := io.Copy(f, bytes.NewReader([]byte(it.Body)))
			if cerr := f.Close(); werr == nil {
				werr = cerr
			}
			if werr != nil {
				_ = os.Remove(p)
				return werr
			}
			fmt.Fprintln(out, p)
		}
	}
	printSkips(skips, errw)
	fmt.Fprintf(errw, d.ClaudeSummary+"\n", counts[statusNew], counts[statusInbox], counts[statusIngested], counts[statusChanged], filtered)
	return nil
}

// listRow è una riga di -list: numero, tipo, data, messaggi, stato, titolo.
const listRow = "%4s  %-7s  %-10s  %4s  %-10s  %s\n"

// claudeFiles indicizza le fonti di `wizki claude` in una cartella: chiave
// (tipo e id, vedi core.ClaudeItem.Key) e nome del file -> nome del file. Una
// cartella che non esiste è vuota.
func claudeFiles(dir string) (map[string]string, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, e := range entries {
		if key, ok := core.ClaudeKeyOf(e.Name()); ok && !e.IsDir() {
			out[key] = e.Name()
			out[e.Name()] = e.Name() // elementi senza id: la chiave è il nome
		}
	}
	return out, nil
}

// printSkips segnala su stderr le parti dell'export lasciate fuori.
func printSkips(skips []core.ClaudeSkip, errw io.Writer) {
	d := i18n.T()
	for _, s := range skips {
		reason := map[core.ClaudeSkipReason]string{
			core.SkipEmpty: d.ClaudeSkipEmpty, core.SkipAccount: d.ClaudeSkipAccount, core.SkipInvalid: d.ClaudeSkipInvalid,
		}[s.Reason]
		fmt.Fprintf(errw, d.ClaudeSkipped+"\n", s.What, reason)
	}
}
