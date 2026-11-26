package core

// Export dei dati di Claude (claude.ai → Impostazioni → Privacy → Esporta
// dati). L'export arriva come un manifest JSON con i link a più zip, uno per
// categoria: conversations, projects, memories, design_chats, frames (le
// pagine e i design salvati come artifact) e light_metadata (account e
// storico dei login, che non entrano nella wiki). Qui ci sono solo funzioni
// pure: dal contenuto dei file alle fonti in markdown per la inbox.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"wizki/i18n"
)

// ClaudeKind è il tipo di un elemento dell'export; è anche la parte del nome
// del file che lo identifica (claude-<kind>-...), uguale in ogni lingua.
type ClaudeKind string

const (
	ClaudeChat    ClaudeKind = "chat"    // conversazione su claude.ai
	ClaudeProject ClaudeKind = "project" // descrizione e istruzioni di un progetto
	ClaudeDoc     ClaudeKind = "doc"     // documento caricato in un progetto
	ClaudeMemory  ClaudeKind = "memory"  // la memoria di Claude sull'utente
	ClaudeDesign  ClaudeKind = "design"  // design (canvas) o chat di design
	ClaudePage    ClaudeKind = "page"    // pagina (documento) salvata come artifact
)

// ClaudeKinds sono i tipi validi, nell'ordine in cui li documenta l'uso.
var ClaudeKinds = []ClaudeKind{ClaudeChat, ClaudeProject, ClaudeDoc, ClaudeMemory, ClaudeDesign, ClaudePage}

// ClaudeItem è un elemento dell'export che diventa una fonte della inbox.
type ClaudeItem struct {
	Kind     ClaudeKind
	ID       string // uuid dell'elemento nell'export
	Title    string
	Created  time.Time
	Updated  time.Time
	Messages int    // messaggi del ramo esportato (solo chat)
	Body     string // la fonte in markdown
}

// ClaudeSkipReason dice perché una parte dell'export non diventa una fonte.
type ClaudeSkipReason int

const (
	SkipEmpty   ClaudeSkipReason = iota // senza contenuto (chat senza messaggi, progetto vuoto)
	SkipAccount                         // dati dell'account (light_metadata)
	SkipInvalid                         // JSON non leggibile
)

// ClaudeSkip è una parte dell'export lasciata fuori, con il motivo.
type ClaudeSkip struct {
	What   string // path nell'export, o titolo dell'elemento
	Reason ClaudeSkipReason
}

// ExportFile è un file dell'export: Name è il path nello zip, preceduto dal
// nome dello zip (es. "conversations-000.zip/conversations.json").
type ExportFile struct {
	Name string
	Data []byte
}

// WantedClaudeFile dice se un file dell'export serve a ParseClaudeExport:
// così chi legge gli zip salta il resto (il runtime degli artifact pesa MB).
func WantedClaudeFile(name string) bool {
	segs := strings.Split(path.Clean(strings.ReplaceAll(name, "\\", "/")), "/")
	base := segs[len(segs)-1]
	parent := ""
	if len(segs) > 1 {
		parent = segs[len(segs)-2]
	}
	switch {
	case base == "conversations.json", base == "users.json", base == "login_history.json":
		return true
	case strings.HasSuffix(base, ".json") && (parent == "projects" || parent == "memories" || parent == "design_chats"):
		return true
	}
	i := indexOf(segs, "artifacts")
	if i < 0 {
		return false
	}
	rest := segs[i+1:]
	switch {
	case len(rest) == 2 && (rest[1] == "artifact.json" || rest[1] == "page.md"):
		return true
	case len(rest) == 5 && rest[1] == "versions" && rest[3] == "project" && isHTML(rest[4]):
		return true
	}
	return false
}

// IsClaudeManifest riconosce il manifest dell'export: contiene solo i link
// (che scadono) agli zip, non i dati.
func IsClaudeManifest(data []byte) bool {
	var m struct {
		DataFiles []struct {
			ExportURL string `json:"export_url"`
		} `json:"data_files"`
	}
	return json.Unmarshal(data, &m) == nil && len(m.DataFiles) > 0 && m.DataFiles[0].ExportURL != ""
}

// ------------------------------------------------------------ formato JSON

type cAttachment struct {
	FileName  string `json:"file_name"`
	Extracted string `json:"extracted_content"`
}

type cBlock struct {
	Type  string          `json:"type"`
	Text  string          `json:"text"`
	Name  string          `json:"name"`
	Title string          `json:"title"`
	Input json.RawMessage `json:"input"`
}

type cMessage struct {
	UUID        string        `json:"uuid"`
	Parent      string        `json:"parent_message_uuid"`
	Sender      string        `json:"sender"`
	Text        string        `json:"text"`
	Created     string        `json:"created_at"`
	Content     []cBlock      `json:"content"`
	Attachments []cAttachment `json:"attachments"`
	Files       []struct {
		FileName string `json:"file_name"`
	} `json:"files"`
}

type cConversation struct {
	UUID     string     `json:"uuid"`
	Name     string     `json:"name"`
	Created  string     `json:"created_at"`
	Updated  string     `json:"updated_at"`
	Messages []cMessage `json:"chat_messages"`
}

type cProject struct {
	UUID        string `json:"uuid"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Prompt      string `json:"prompt_template"`
	Created     string `json:"created_at"`
	Updated     string `json:"updated_at"`
	Docs        []struct {
		UUID     string `json:"uuid"`
		FileName string `json:"filename"`
		Content  string `json:"content"`
		Created  string `json:"created_at"`
	} `json:"docs"`
}

type cMemory struct {
	Conversations string            `json:"conversations_memory"`
	Projects      map[string]string `json:"project_memories"`
	Files         []struct {
		Path    string `json:"path"`
		Content string `json:"content"`
		Updated string `json:"updated_at"`
	} `json:"memory_files"`
}

type cDesignChat struct {
	UUID    string `json:"uuid"`
	Title   string `json:"title"`
	Created string `json:"created_at"`
	Updated string `json:"updated_at"`
	Project struct {
		Name string `json:"name"`
	} `json:"project"`
	Messages []cMessage `json:"messages"`
}

type cArtifact struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"` // "page" (documento) o "artifact" (design)
	Active   string `json:"active_version"`
	Updated  string `json:"updated_at"`
	Versions []struct {
		ID      string `json:"id"`
		Title   string `json:"title"`
		Created string `json:"created_at"`
	} `json:"versions"`
}

// ------------------------------------------------------------------ parse

// ParseClaudeExport trasforma i file dell'export in fonti, ordinate per data
// di creazione (poi tipo e id: l'ordine è stabile, quindi i numeri di
// -list valgono anche per -only). Un elemento presente in più zip conta una
// volta. Restituisce anche ciò che ha lasciato fuori e perché.
func ParseClaudeExport(files []ExportFile) ([]ClaudeItem, []ClaudeSkip) {
	var items []ClaudeItem
	var skips []ClaudeSkip
	projects := map[string]string{} // uuid -> nome, per le memorie di progetto
	var memories []ExportFile
	artifacts := map[string]map[string][]byte{} // cartella dell'artifact -> file relativi

	for _, f := range files {
		segs := strings.Split(f.Name, "/")
		base, parent := segs[len(segs)-1], ""
		if len(segs) > 1 {
			parent = segs[len(segs)-2]
		}
		if i := indexOf(segs, "artifacts"); i >= 0 && len(segs) > i+2 {
			dir := strings.Join(segs[:i+2], "/")
			if artifacts[dir] == nil {
				artifacts[dir] = map[string][]byte{}
			}
			artifacts[dir][strings.Join(segs[i+2:], "/")] = f.Data
			continue
		}
		switch {
		case base == "users.json" || base == "login_history.json":
			skips = append(skips, ClaudeSkip{f.Name, SkipAccount})
		case base == "conversations.json":
			var convs []cConversation
			if json.Unmarshal(f.Data, &convs) != nil {
				skips = append(skips, ClaudeSkip{f.Name, SkipInvalid})
				continue
			}
			empty := 0
			for _, c := range convs {
				if it, ok := chatItem(ClaudeChat, c.UUID, c.Name, c.Created, c.Updated, c.Messages, ""); ok {
					items = append(items, it)
				} else {
					empty++
				}
			}
			if empty > 0 { // centinaia di chat vuote: una riga sola
				skips = append(skips, ClaudeSkip{f.Name + ": " + i18n.T().ClaudeEmptyChats.Count(empty), SkipEmpty})
			}
		case parent == "projects":
			var p cProject
			if json.Unmarshal(f.Data, &p) != nil {
				skips = append(skips, ClaudeSkip{f.Name, SkipInvalid})
				continue
			}
			projects[p.UUID] = p.Name
			pi, docs := projectItems(p)
			if pi.ID == "" && len(docs) == 0 {
				skips = append(skips, ClaudeSkip{f.Name, SkipEmpty})
			}
			if pi.ID != "" {
				items = append(items, pi)
			}
			items = append(items, docs...)
		case parent == "memories":
			memories = append(memories, f) // dopo: servono i nomi dei progetti
		case parent == "design_chats":
			var d cDesignChat
			if json.Unmarshal(f.Data, &d) != nil {
				skips = append(skips, ClaudeSkip{f.Name, SkipInvalid})
				continue
			}
			title := d.Title
			if d.Project.Name != "" && title != "" {
				title = d.Project.Name + " · " + title
			}
			if it, ok := chatItem(ClaudeDesign, d.UUID, title, d.Created, d.Updated, d.Messages, i18n.T().ClaudeDesignChatIntro); ok {
				items = append(items, it)
			} else {
				skips = append(skips, ClaudeSkip{orUntitled(title, d.Created), SkipEmpty})
			}
		}
	}
	for _, f := range memories {
		var m cMemory
		if json.Unmarshal(f.Data, &m) != nil {
			skips = append(skips, ClaudeSkip{f.Name, SkipInvalid})
			continue
		}
		if it, ok := memoryItem(strings.TrimSuffix(path.Base(f.Name), ".json"), m, projects); ok {
			items = append(items, it)
		} else {
			skips = append(skips, ClaudeSkip{f.Name, SkipEmpty})
		}
	}
	dirs := make([]string, 0, len(artifacts))
	for d := range artifacts {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	for _, d := range dirs {
		it, ok, valid := artifactItem(artifacts[d])
		switch {
		case !valid:
			skips = append(skips, ClaudeSkip{d, SkipInvalid})
		case !ok:
			skips = append(skips, ClaudeSkip{d, SkipEmpty})
		default:
			items = append(items, it)
		}
	}
	return sortItems(dedupItems(items)), skips
}

// dedupItems tiene la prima occorrenza di ogni (tipo, id).
func dedupItems(items []ClaudeItem) []ClaudeItem {
	seen := map[string]bool{}
	return Filter(items, func(it ClaudeItem) bool {
		k := string(it.Kind) + "/" + it.ID
		if seen[k] {
			return false
		}
		seen[k] = true
		return true
	})
}

// sortItems ordina per data di creazione, poi tipo e id.
func sortItems(items []ClaudeItem) []ClaudeItem {
	out := append([]ClaudeItem(nil), items...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if !a.Created.Equal(b.Created) {
			return a.Created.Before(b.Created)
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.ID < b.ID
	})
	return out
}

// ActiveBranch restituisce i messaggi del ramo più recente di una chat: dal
// messaggio più recente si risale ai genitori fino alla radice. Le chat in cui
// un messaggio è stato modificato o rigenerato hanno più rami; si esporta
// quello su cui la conversazione è proseguita. Se la catena si interrompe,
// tiene tutti i messaggi nell'ordine dell'export.
func activeBranch(msgs []cMessage) []cMessage {
	if len(msgs) == 0 {
		return nil
	}
	byID := make(map[string]int, len(msgs))
	leaf := 0
	for i, m := range msgs {
		byID[m.UUID] = i
		if parseTime(m.Created).After(parseTime(msgs[leaf].Created)) || (m.Created == msgs[leaf].Created && i > leaf) {
			leaf = i
		}
	}
	var rev []cMessage
	seen := map[string]bool{}
	for i, ok := leaf, true; ok; i, ok = byID[msgs[i].Parent] {
		if seen[msgs[i].UUID] {
			return msgs // ciclo: dati incoerenti
		}
		seen[msgs[i].UUID] = true
		rev = append(rev, msgs[i])
	}
	out := make([]cMessage, len(rev))
	for i, m := range rev {
		out[len(rev)-1-i] = m
	}
	return out
}

// chatItem rende una chat (o una chat di design) in markdown; ok è false se
// non ha messaggi con del testo.
func chatItem(kind ClaudeKind, id, name, created, updated string, msgs []cMessage, intro string) (ClaudeItem, bool) {
	d := i18n.T()
	branch := activeBranch(msgs)
	var turns []string
	firstHuman := ""
	for _, m := range branch {
		body := messageBody(m)
		if body == "" {
			continue
		}
		who := d.ClaudeAssistant
		if m.Sender == "human" {
			who = d.ClaudeUser
			if firstHuman == "" {
				firstHuman = messageText(m)
			}
		}
		// i turni sono di secondo livello: le intestazioni del messaggio scendono sotto
		turns = append(turns, "## "+who+stamp(m.Created)+"\n\n"+demote(demote(body)))
	}
	if len(turns) == 0 {
		return ClaudeItem{}, false
	}
	if intro == "" {
		intro = d.ClaudeChatIntro
	}
	title := strings.TrimSpace(name)
	if title == "" {
		title = titleFrom(firstHuman)
	}
	if title == "" {
		title = orUntitled("", created)
	}
	it := ClaudeItem{Kind: kind, ID: id, Title: title, Created: parseTime(created), Updated: parseTime(updated), Messages: len(turns)}
	if it.Updated.IsZero() {
		it.Updated = it.Created
	}
	meta := []string{
		fmt.Sprintf(d.ClaudeMetaDate, day(it.Created)),
		fmt.Sprintf(d.ClaudeMetaLast, day(parseTime(branch[len(branch)-1].Created))),
		fmt.Sprintf(d.ClaudeMetaMessages, it.Messages),
		fmt.Sprintf(d.ClaudeMetaID, id),
	}
	it.Body = header(title, intro, meta) + strings.Join(turns, "\n\n") + "\n"
	return it, true
}

// messageBody è il testo di un messaggio: i blocchi di testo, una riga per
// ogni strumento usato, immagini e documenti segnati; il ragionamento, i
// risultati degli strumenti e i blocchi iniettati dal sistema restano fuori.
// Gli allegati di testo seguono per intero, i file caricati per nome.
func messageBody(m cMessage) string {
	d := i18n.T()
	var parts []string
	for _, b := range m.Content {
		switch b.Type {
		case "text":
			if t := strings.TrimSpace(b.Text); t != "" {
				parts = append(parts, t)
			}
		case "tool_use":
			line := "> " + fmt.Sprintf(d.ClaudeTool, b.Name)
			if arg := toolArg(b.Input); arg != "" {
				line += ": " + arg
			}
			parts = append(parts, line)
		case "image":
			parts = append(parts, "> "+d.ClaudeImage)
		case "document":
			parts = append(parts, "> "+fmt.Sprintf(d.ClaudeDocument, strings.TrimSpace(b.Title)))
		}
	}
	if len(m.Content) == 0 {
		if t := strings.TrimSpace(m.Text); t != "" {
			parts = append(parts, t)
		}
	}
	for _, a := range m.Attachments {
		if t := strings.TrimSpace(a.Extracted); t != "" {
			parts = append(parts, fmt.Sprintf(d.ClaudeAttachment, a.FileName)+"\n\n"+fence(t))
		}
	}
	if len(m.Files) > 0 {
		names := Map(m.Files, func(f struct {
			FileName string `json:"file_name"`
		}) string {
			return "`" + f.FileName + "`"
		})
		parts = append(parts, "> "+fmt.Sprintf(d.ClaudeFiles, strings.Join(names, ", ")))
	}
	return strings.Join(parts, "\n\n")
}

// messageText è solo il testo scritto di un messaggio (per ricavarne il titolo).
func messageText(m cMessage) string {
	var parts []string
	for _, b := range m.Content {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	if len(m.Content) == 0 {
		parts = append(parts, m.Text)
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

// toolArg riassume l'input di uno strumento con il suo campo più parlante
// (la ricerca, l'URL, il comando...), su una riga e accorciato.
func toolArg(raw json.RawMessage) string {
	var in map[string]any
	if json.Unmarshal(raw, &in) != nil {
		return ""
	}
	for _, k := range []string{"query", "url", "command", "description", "file_path", "path", "title", "pattern"} {
		if s, ok := in[k].(string); ok && strings.TrimSpace(s) != "" {
			return "`" + strings.ReplaceAll(truncate(oneLine(s), 160), "`", "'") + "`"
		}
	}
	return ""
}

// projectItems rende un progetto: una fonte per descrizione e istruzioni
// (se ci sono) e una per ogni documento caricato. pi.ID è vuoto se il
// progetto non ha né descrizione né istruzioni.
func projectItems(p cProject) (pi ClaudeItem, docs []ClaudeItem) {
	d := i18n.T()
	name := strings.TrimSpace(p.Name)
	if name == "" {
		name = d.ClaudeUnnamedProject
	}
	created, updated := parseTime(p.Created), parseTime(p.Updated)
	if desc, prompt := strings.TrimSpace(p.Description), strings.TrimSpace(p.Prompt); desc != "" || prompt != "" {
		var body []string
		if desc != "" {
			body = append(body, "## "+d.ClaudeProjectDescription+"\n\n"+desc)
		}
		if prompt != "" {
			body = append(body, "## "+d.ClaudeProjectPrompt+"\n\n"+prompt)
		}
		title := fmt.Sprintf(d.ClaudeProjectTitle, name)
		meta := []string{fmt.Sprintf(d.ClaudeMetaDate, day(created)), fmt.Sprintf(d.ClaudeMetaID, p.UUID)}
		pi = ClaudeItem{Kind: ClaudeProject, ID: p.UUID, Title: title, Created: created, Updated: updated,
			Body: header(title, d.ClaudeProjectIntro, meta) + strings.Join(body, "\n\n") + "\n"}
	}
	for _, doc := range p.Docs {
		content := strings.TrimSpace(doc.Content)
		if content == "" {
			continue
		}
		title := strings.TrimSpace(doc.FileName)
		if title == "" {
			title = d.ClaudeUnnamedDoc
		}
		c := parseTime(doc.Created)
		if c.IsZero() {
			c = created
		}
		meta := []string{fmt.Sprintf(d.ClaudeMetaDate, day(c)), fmt.Sprintf(d.ClaudeMetaID, doc.UUID)}
		docs = append(docs, ClaudeItem{Kind: ClaudeDoc, ID: doc.UUID, Title: title, Created: c, Updated: c,
			Body: header(title, fmt.Sprintf(d.ClaudeDocIntro, name), meta) + content + "\n"})
	}
	return pi, docs
}

// memoryItem rende la memoria di Claude: quella delle chat fuori dai
// progetti, quella di ogni progetto (con il suo nome) e i file di memoria.
// La data è quella dell'aggiornamento più recente di un file di memoria.
func memoryItem(id string, m cMemory, projects map[string]string) (ClaudeItem, bool) {
	d := i18n.T()
	var parts []string
	if t := strings.TrimSpace(m.Conversations); t != "" {
		parts = append(parts, "## "+d.ClaudeMemoryChats+"\n\n"+demote(t))
	}
	keys := make([]string, 0, len(m.Projects))
	for k := range m.Projects {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return projectName(projects, keys[i]) < projectName(projects, keys[j]) })
	for _, k := range keys {
		if t := strings.TrimSpace(m.Projects[k]); t != "" {
			parts = append(parts, "## "+fmt.Sprintf(d.ClaudeMemoryProject, projectName(projects, k))+"\n\n"+demote(t))
		}
	}
	var latest time.Time
	var files []string
	for _, f := range m.Files {
		if t := parseTime(f.Updated); t.After(latest) {
			latest = t
		}
		if t := strings.TrimSpace(f.Content); t != "" {
			files = append(files, "### `"+f.Path+"`\n\n"+demote(demote(t)))
		}
	}
	if len(files) > 0 {
		parts = append(parts, "## "+d.ClaudeMemoryFiles+"\n\n"+strings.Join(files, "\n\n"))
	}
	if len(parts) == 0 {
		return ClaudeItem{}, false
	}
	meta := []string{fmt.Sprintf(d.ClaudeMetaDate, day(latest))}
	if latest.IsZero() {
		meta = nil
	}
	return ClaudeItem{Kind: ClaudeMemory, ID: id, Title: d.ClaudeMemoryTitle, Created: latest, Updated: latest,
		Body: header(d.ClaudeMemoryTitle, d.ClaudeMemoryIntro, meta) + strings.Join(parts, "\n\n") + "\n"}, true
}

// projectName è il nome del progetto con quell'uuid, o l'uuid se l'export non
// lo contiene.
func projectName(projects map[string]string, id string) string {
	if n := strings.TrimSpace(projects[id]); n != "" {
		return n
	}
	return id
}

// artifactItem rende un artifact: una pagina (page.md, già markdown) o un
// design (gli HTML della versione attiva, convertiti in markdown). valid è
// false se manca o non si legge artifact.json; ok è false se non c'è testo.
func artifactItem(files map[string][]byte) (it ClaudeItem, ok, valid bool) {
	d := i18n.T()
	var a cArtifact
	if json.Unmarshal(files["artifact.json"], &a) != nil || a.ID == "" {
		return ClaudeItem{}, false, false
	}
	title, created := "", ""
	for _, v := range a.Versions {
		if v.ID == a.Active || (a.Active == "" && title == "") {
			title, created = v.Title, v.Created
		}
	}
	if created == "" && len(a.Versions) > 0 {
		created = a.Versions[len(a.Versions)-1].Created
	}
	// la data della fonte è quella della prima versione: l'artifact è nato lì
	for _, v := range a.Versions {
		if parseTime(v.Created).Before(parseTime(created)) {
			created = v.Created
		}
	}
	kind, intro, body := ClaudePage, d.ClaudePageIntro, ""
	if a.Kind == "page" {
		body = cleanPage(string(files["page.md"]), title)
	} else {
		kind, intro = ClaudeDesign, d.ClaudeDesignIntro
		prefix := "versions/" + a.Active + "/project/"
		var names []string
		for n := range files {
			if strings.HasPrefix(n, prefix) && isHTML(n) {
				names = append(names, n)
			}
		}
		sort.Strings(names)
		var parts []string
		for _, n := range names {
			if md := strings.TrimSpace(HTMLToMarkdown(string(files[n]))); md != "" {
				parts = append(parts, md)
			}
		}
		body = strings.Join(parts, "\n\n")
	}
	if body == "" {
		return ClaudeItem{}, false, true
	}
	if strings.TrimSpace(title) == "" {
		title = orUntitled("", created)
	}
	it = ClaudeItem{Kind: kind, ID: a.ID, Title: title, Created: parseTime(created), Updated: parseTime(a.Updated)}
	meta := []string{fmt.Sprintf(d.ClaudeMetaDate, day(it.Created)), fmt.Sprintf(d.ClaudeMetaID, a.ID)}
	if hasH1(body) { // il titolo della fonte deve restare l'unico di primo livello
		body = demote(body)
	}
	it.Body = header(title, intro, meta) + body + "\n"
	return it, true, true
}

// cleanPage toglie da una pagina esportata ciò che ripete la testa della
// fonte: i segnaposto delle schede (<!-- tab: ... -->) e le intestazioni di
// primo livello uguali al titolo. Il codice fra ``` non si tocca.
func cleanPage(md, title string) string {
	var out []string
	code := false
	for _, l := range strings.Split(md, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "```") {
			code = !code
		}
		if !code && (pageTab.MatchString(t) || strings.HasPrefix(t, "# ") && oneLine(t[2:]) == oneLine(title)) {
			continue
		}
		out = append(out, l)
	}
	return strings.TrimSpace(blankLines.ReplaceAllString(strings.Join(out, "\n"), "\n\n"))
}

// pageTab riconosce il segnaposto di una scheda in una pagina esportata.
var pageTab = regexp.MustCompile(`^<!--\s*tab:.*-->$`)

// ------------------------------------------------------------- output

// FileName è il nome della fonte in inbox:
// claude-<tipo>-<AAAA-MM-GG>-<titolo-slug>-<id8>.md. L'id rende il nome
// unico e stabile tra un export e l'altro: così si riconosce un elemento già
// acquisito.
func (it ClaudeItem) FileName() string {
	parts := []string{"claude", string(it.Kind)}
	if !it.Created.IsZero() {
		parts = append(parts, day(it.Created))
	}
	if s := strings.Trim(truncateBytes(Slug(it.Title), 50), "-"); s != "" {
		parts = append(parts, s)
	}
	if id := it.shortID(); id != "" {
		parts = append(parts, id)
	}
	return strings.Join(parts, "-") + ".md"
}

// shortID sono i primi 8 caratteri dell'id, senza trattini, come nel nome del file.
func (it ClaudeItem) shortID() string {
	return truncateBytes(Slug(strings.ReplaceAll(it.ID, "-", "")), 8)
}

// Key identifica l'elemento tra un export e l'altro: tipo e id, senza titolo
// né data. Il titolo può cambiare (una chat rinominata, o che claude.ai
// intitola dopo): il nome del file cambia, la chiave no. Senza id, la chiave
// è il nome del file.
func (it ClaudeItem) Key() string {
	if id := it.shortID(); id != "" {
		return string(it.Kind) + "/" + id
	}
	return it.FileName()
}

// ClaudeKeyOf ricava la chiave (vedi Key) dal nome di una fonte scritta da
// `wizki claude`: claude-<tipo>-...-<id8>.md. ok è false per gli altri file.
func ClaudeKeyOf(name string) (key string, ok bool) {
	stem, isMD := strings.CutSuffix(name, ".md")
	rest, isClaude := strings.CutPrefix(stem, "claude-")
	if !isMD || !isClaude {
		return "", false
	}
	kind, _, _ := strings.Cut(rest, "-")
	if indexOf(Map(ClaudeKinds, func(c ClaudeKind) string { return string(c) }), kind) < 0 {
		return "", false
	}
	i := strings.LastIndex(rest, "-")
	if i <= len(kind) { // niente dopo il tipo: manca l'id
		return "", false
	}
	return kind + "/" + rest[i+1:], true
}

// ParseKinds legge la lista di -kind (es. "chat,doc"); vuota vuol dire tutti.
func ParseKinds(s string) (map[ClaudeKind]bool, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	out := map[ClaudeKind]bool{}
	for _, k := range strings.Split(s, ",") {
		k = strings.TrimSpace(k)
		if indexOf(Map(ClaudeKinds, func(c ClaudeKind) string { return string(c) }), k) < 0 {
			names := Map(ClaudeKinds, func(c ClaudeKind) string { return string(c) })
			return nil, fmt.Errorf(i18n.T().ClaudeBadKind, k, strings.Join(names, ","))
		}
		out[ClaudeKind(k)] = true
	}
	return out, nil
}

// ParseSelection legge la selezione di -only: numeri e intervalli separati da
// virgole (es. "1,4,7-12"), come li numera -list (da 1). max è il numero più
// alto selezionato.
func ParseSelection(s string) (sel func(int) bool, max int, err error) {
	type span struct{ lo, hi int }
	var spans []span
	bad := fmt.Errorf(i18n.T().ClaudeBadSelection, s)
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		lo, hi, isRange := strings.Cut(p, "-")
		a, err := strconv.Atoi(strings.TrimSpace(lo))
		if err != nil || a < 1 {
			return nil, 0, bad
		}
		b := a
		if isRange {
			if b, err = strconv.Atoi(strings.TrimSpace(hi)); err != nil || b < a {
				return nil, 0, bad
			}
		}
		spans = append(spans, span{a, b})
		if b > max {
			max = b
		}
	}
	if len(spans) == 0 {
		return nil, 0, bad
	}
	return func(n int) bool {
		for _, sp := range spans {
			if n >= sp.lo && n <= sp.hi {
				return true
			}
		}
		return false
	}, max, nil
}

// --------------------------------------------------------------- helper

// header è la testa di ogni fonte: titolo, riga di presentazione, metadati.
func header(title, intro string, meta []string) string {
	var b strings.Builder
	b.WriteString("# " + oneLine(title) + "\n\n" + intro + "\n\n")
	for _, m := range meta {
		b.WriteString("- " + m + "\n")
	}
	if len(meta) > 0 {
		b.WriteString("\n")
	}
	b.WriteString("---\n\n")
	return b.String()
}

// titleFrom ricava un titolo dal primo messaggio: la prima riga non vuota,
// senza markup iniziale, accorciata a 60 caratteri sul confine di parola.
func titleFrom(s string) string {
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "#>*-` "))
		if l != "" {
			return truncate(l, 60)
		}
	}
	return ""
}

// orUntitled è il nome, o "Conversazione senza titolo del <data>".
func orUntitled(name, created string) string {
	if n := strings.TrimSpace(name); n != "" {
		return n
	}
	return fmt.Sprintf(i18n.T().ClaudeUntitled, day(parseTime(created)))
}

// demote abbassa di un livello le intestazioni del markdown (# → ##), così il
// titolo della fonte resta l'unico di primo livello. Il codice fra ``` non si tocca.
func demote(s string) string {
	lines := strings.Split(s, "\n")
	code := false
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			code = !code
			continue
		}
		if !code && demotable.MatchString(l) {
			lines[i] = "#" + l
		}
	}
	return strings.Join(lines, "\n")
}

// demotable riconosce un'intestazione markdown che si può ancora abbassare (1-5 #).
var demotable = regexp.MustCompile(`^#{1,5}\s`)

// fence chiude il testo in un blocco di codice più lungo di ogni ``` interno.
func fence(s string) string {
	f := "```"
	for strings.Contains(s, f) {
		f += "`"
	}
	return f + "\n" + s + "\n" + f
}

// stamp è " · AAAA-MM-GG HH:MM" (UTC) per l'intestazione di un messaggio.
func stamp(s string) string {
	t := parseTime(s)
	if t.IsZero() {
		return ""
	}
	return " · " + t.UTC().Format("2006-01-02 15:04")
}

// day è la data AAAA-MM-GG (UTC), o il valore per "data sconosciuta".
func day(t time.Time) string {
	if t.IsZero() {
		return PublishedUnknown()
	}
	return t.UTC().Format("2006-01-02")
}

// parseTime legge le date dell'export (RFC 3339, con o senza frazioni); se
// la data manca o non si legge, restituisce lo zero.
func parseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(s))
	if err != nil {
		return time.Time{}
	}
	return t
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// truncate accorcia a n caratteri, sul confine di parola se possibile, con "…".
func truncate(s string, n int) string {
	s = oneLine(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)[:n]
	cut := string(r)
	if i := strings.LastIndex(cut, " "); i > n/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " .,;:") + "…"
}

// truncateBytes accorcia una stringa ASCII (uno slug) a n byte.
func truncateBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func indexOf(xs []string, x string) int {
	for i, y := range xs {
		if y == x {
			return i
		}
	}
	return -1
}

// SameContent dice se due versioni di una fonte sono uguali, a meno degli a capo finali.
func SameContent(a, b []byte) bool {
	return bytes.Equal(bytes.TrimRight(a, "\n"), bytes.TrimRight(b, "\n"))
}

// hasH1 dice se il markdown ha un'intestazione di primo livello fuori dai blocchi di codice.
func hasH1(md string) bool {
	code := false
	for _, l := range strings.Split(md, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "```") {
			code = !code
			continue
		}
		if !code && strings.HasPrefix(l, "# ") {
			return true
		}
	}
	return false
}
