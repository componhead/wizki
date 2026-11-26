package core

import (
	"strings"
	"testing"
)

// claudeConvs è un conversations.json minimo: una chat senza nome con un
// messaggio rigenerato (due rami), strumenti, ragionamento, allegati e file;
// una chat con nome; una chat vuota.
const claudeConvs = `[
 {"uuid":"aaaaaaaa-1111-2222-3333-444444444444","name":"","created_at":"2026-08-20T10:00:00Z","updated_at":"2026-08-21T10:00:00Z",
  "chat_messages":[
   {"uuid":"h1","parent_message_uuid":"00000000-0000-4000-8000-000000000000","sender":"human","created_at":"2026-08-20T10:00:00Z",
    "content":[{"type":"text","text":"Come si fa il pane con la pasta madre?\nSeconda riga"}],
    "attachments":[{"file_name":"ricetta.txt","extracted_content":"farina ` + "```" + ` acqua"}],
    "files":[{"file_name":"foto.jpg"}]},
   {"uuid":"a1","parent_message_uuid":"h1","sender":"assistant","created_at":"2026-08-20T10:01:00Z",
    "content":[{"type":"thinking","thinking":"SEGRETO"},{"type":"tool_use","name":"web_search","input":{"query":"pasta madre\nrinfresco"}},
     {"type":"tool_result","content":[{"type":"text","text":"RISULTATO"}]},{"type":"text","text":"# Risposta\n\nServe tempo.\n` + "```" + `\n# non è un titolo\n` + "```" + `"}]},
   {"uuid":"h2","parent_message_uuid":"a1","sender":"human","created_at":"2026-08-20T10:02:00Z","content":[{"type":"text","text":"RAMO VECCHIO"}]},
   {"uuid":"h2b","parent_message_uuid":"a1","sender":"human","created_at":"2026-08-20T10:03:00Z","content":[{"type":"text","text":"E il lievito?"}]},
   {"uuid":"a2b","parent_message_uuid":"h2b","sender":"assistant","created_at":"2026-08-20T10:04:00Z",
    "content":[{"type":"injected_prompt_block","prompt":"INIETTATO"},{"type":"text","text":"Meno."},{"type":"image","file_uuid":"x"}]}
  ]},
 {"uuid":"bbbbbbbb-0000-0000-0000-000000000000","name":"Chat con nome","created_at":"2026-08-19T09:00:00Z","updated_at":"2026-08-19T09:00:00Z",
  "chat_messages":[{"uuid":"m1","parent_message_uuid":"00000000-0000-4000-8000-000000000000","sender":"human","text":"solo text","content":[],"created_at":"2026-08-19T09:00:00Z"}]},
 {"uuid":"cccccccc","name":"","created_at":"2026-08-18T09:00:00Z","chat_messages":[
  {"uuid":"e1","sender":"human","text":"","content":[],"created_at":"2026-08-18T09:00:00Z"}]}
]`

// TestParseClaudeChat: ramo più recente, titolo dal primo messaggio, niente
// ragionamento, risultati o blocchi iniettati; intestazioni abbassate (non nel
// codice); allegati in un blocco di codice più lungo dei loro ```.
func TestParseClaudeChat(t *testing.T) {
	items, skips := ParseClaudeExport([]ExportFile{{Name: "c.zip/conversations.json", Data: []byte(claudeConvs)}})
	if len(items) != 2 {
		t.Fatalf("attese 2 chat, trovate %d", len(items))
	}
	named, chat := items[0], items[1] // ordinate per data
	if named.Title != "Chat con nome" || !strings.Contains(named.Body, "solo text") {
		t.Errorf("chat con nome: %q\n%s", named.Title, named.Body)
	}
	if chat.Title != "Come si fa il pane con la pasta madre?" || chat.Messages != 4 {
		t.Errorf("titolo %q, messaggi %d", chat.Title, chat.Messages)
	}
	for _, out := range []string{"RAMO VECCHIO", "SEGRETO", "RISULTATO", "INIETTATO"} {
		if strings.Contains(chat.Body, out) {
			t.Errorf("il corpo non deve contenere %q", out)
		}
	}
	for _, in := range []string{
		"# Come si fa il pane con la pasta madre?\n",
		"- Data: 2026-08-20\n", "- Messaggi: 4\n",
		"## Utente · 2026-08-20 10:00\n",
		"> _strumento web_search_: `pasta madre rinfresco`",
		"### Risposta", "```\n# non è un titolo\n```",
		"Allegato `ricetta.txt`:\n\n````\nfarina ``` acqua\n````",
		"> File caricati: `foto.jpg`", "> _[immagine]_", "E il lievito?",
	} {
		if !strings.Contains(chat.Body, in) {
			t.Errorf("manca %q in\n%s", in, chat.Body)
		}
	}
	if got := chat.FileName(); got != "claude-chat-2026-08-20-come-si-fa-il-pane-con-la-pasta-madre-aaaaaaaa.md" {
		t.Errorf("FileName = %q", got)
	}
	if len(skips) != 1 || skips[0].Reason != SkipEmpty || !strings.Contains(skips[0].What, "1 conversazione senza messaggi") {
		t.Errorf("skips = %+v", skips)
	}
}

// TestParseClaudeAltro: progetti (descrizione e documenti; vuoti scartati),
// memoria con i nomi dei progetti, pagine ripulite, design dalla versione
// attiva, dati dell'account scartati, doppioni tra parti dell'export.
func TestParseClaudeAltro(t *testing.T) {
	files := []ExportFile{
		{Name: "p.zip/projects/p1.json", Data: []byte(`{"uuid":"p1","name":"Cucina","description":"Ricette","prompt_template":"","created_at":"2026-08-01T00:00:00+00:00",
			"docs":[{"uuid":"d1","filename":"pane.md","content":"# Pane\nfarina","created_at":"2026-08-02T00:00:00+00:00"},{"uuid":"d2","filename":"vuoto.md","content":" "}]}`)},
		{Name: "p.zip/projects/p2.json", Data: []byte(`{"uuid":"p2","name":"","description":"","prompt_template":"","docs":[]}`)},
		{Name: "m.zip/memories/acc.json", Data: []byte(`{"conversations_memory":"Ama il pane.","project_memories":{"p1":"**Contesto**"},
			"memory_files":[{"path":"/profile.md","content":"# Profilo","updated_at":"2026-11-20T00:00:00Z"}]}`)},
		{Name: "f.zip/artifacts/a1/artifact.json", Data: []byte(`{"id":"a1","kind":"page","active_version":"v1","versions":[{"id":"v1","title":"Guida","created_at":"2026-09-01T00:00:00+00:00"}]}`)},
		{Name: "f.zip/artifacts/a1/page.md", Data: []byte("# Guida\n\n<!-- tab: Guida -->\n\n# Guida\n\n## Parte\n\ntesto")},
		{Name: "f.zip/artifacts/a2/artifact.json", Data: []byte(`{"id":"a2","kind":"artifact","active_version":"v2","versions":[{"id":"v2","title":"Poster","created_at":"2026-10-02T00:00:00+00:00"},{"id":"v1","title":"Poster","created_at":"2026-10-01T00:00:00+00:00"}]}`)},
		{Name: "f.zip/artifacts/a2/versions/v2/project/Main.dc.html", Data: []byte("<h1>Nuovo</h1><p>attuale</p>")},
		{Name: "f.zip/artifacts/a2/versions/v1/project/Main.dc.html", Data: []byte("<h1>Vecchio</h1>")},
		{Name: "l.zip/users.json", Data: []byte(`[]`)},
		{Name: "p2.zip/projects/p1.json", Data: []byte(`{"uuid":"p1","name":"Cucina","description":"Ricette"}`)},
	}
	items, skips := ParseClaudeExport(files)
	byKind := map[ClaudeKind][]ClaudeItem{}
	for _, it := range items {
		byKind[it.Kind] = append(byKind[it.Kind], it)
	}
	if len(byKind[ClaudeProject]) != 1 || byKind[ClaudeProject][0].Title != "Progetto Claude: Cucina" {
		t.Errorf("progetti: %+v", byKind[ClaudeProject])
	}
	if docs := byKind[ClaudeDoc]; len(docs) != 1 || !strings.Contains(docs[0].Body, "«Cucina»") || !strings.Contains(docs[0].Body, "# Pane\nfarina") {
		t.Errorf("documenti: %+v", docs)
	}
	mem := byKind[ClaudeMemory]
	if len(mem) != 1 || !strings.Contains(mem[0].Body, "## Progetto Cucina\n\n**Contesto**") ||
		!strings.Contains(mem[0].Body, "### `/profile.md`\n\n### Profilo") || mem[0].FileName() != "claude-memory-2026-11-20-memoria-di-claude-acc.md" {
		t.Errorf("memoria: %s\n%s", mem[0].FileName(), mem[0].Body)
	}
	page := byKind[ClaudePage]
	if len(page) != 1 || strings.Count(page[0].Body, "Guida") != 1 || !strings.Contains(page[0].Body, "## Parte\n\ntesto") {
		t.Errorf("pagina:\n%s", page[0].Body)
	}
	design := byKind[ClaudeDesign]
	if len(design) != 1 || !strings.Contains(design[0].Body, "## Nuovo") || strings.Contains(design[0].Body, "Vecchio") || design[0].Created.Day() != 1 {
		t.Errorf("design:\n%+v", design)
	}
	reasons := map[ClaudeSkipReason]int{}
	for _, s := range skips {
		reasons[s.Reason]++
	}
	if reasons[SkipAccount] != 1 || reasons[SkipEmpty] != 1 {
		t.Errorf("skips = %+v", skips)
	}
}

// TestClaudeOrdineStabile: stesso export, stesso ordine (i numeri di -list
// valgono per -only), anche con le date uguali.
func TestClaudeOrdineStabile(t *testing.T) {
	f := []ExportFile{{Name: "conversations.json", Data: []byte(`[
		{"uuid":"b","name":"B","created_at":"2026-01-01T00:00:00Z","chat_messages":[{"uuid":"1","sender":"human","text":"x","created_at":"2026-01-01T00:00:00Z"}]},
		{"uuid":"a","name":"A","created_at":"2026-01-01T00:00:00Z","chat_messages":[{"uuid":"2","sender":"human","text":"y","created_at":"2026-01-01T00:00:00Z"}]}]`)}}
	items, _ := ParseClaudeExport(f)
	if len(items) != 2 || items[0].ID != "a" || items[1].ID != "b" {
		t.Errorf("ordine: %+v", items)
	}
}

// TestParseSelection: numeri e intervalli; il massimo; gli errori.
func TestParseSelection(t *testing.T) {
	sel, max, err := ParseSelection("1, 4,7-9")
	if err != nil || max != 9 {
		t.Fatalf("err %v, max %d", err, max)
	}
	for n, want := range map[int]bool{1: true, 2: false, 4: true, 7: true, 8: true, 9: true, 10: false} {
		if sel(n) != want {
			t.Errorf("sel(%d) = %v", n, !want)
		}
	}
	for _, bad := range []string{"", "0", "a", "5-2", "3-x", ","} {
		if _, _, err := ParseSelection(bad); err == nil {
			t.Errorf("ParseSelection(%q) dovrebbe fallire", bad)
		}
	}
}

// TestParseKinds: tipi validi, vuoto = tutti, tipo ignoto = errore.
func TestParseKinds(t *testing.T) {
	if k, err := ParseKinds(""); err != nil || k != nil {
		t.Errorf("vuoto: %v %v", k, err)
	}
	if k, err := ParseKinds("chat, doc"); err != nil || !k[ClaudeChat] || !k[ClaudeDoc] || k[ClaudePage] {
		t.Errorf("chat,doc: %v %v", k, err)
	}
	if _, err := ParseKinds("chat,foo"); err == nil {
		t.Error("foo dovrebbe fallire")
	}
}

// TestWantedClaudeFile: solo i file che servono, non il runtime degli artifact.
func TestWantedClaudeFile(t *testing.T) {
	want := []string{"conversations.json", "x/projects/a.json", "memories/m.json", "design_chats/d.json",
		"artifacts/a/artifact.json", "artifacts/a/page.md", "artifacts/a/versions/v/project/Main.dc.html", "users.json"}
	not := []string{"artifacts/a/versions/v/artifact-type/app.js", "artifacts/a/versions/v/index.html",
		"artifacts/a/versions/v/SKILL.md", "artifacts/a/comments.json", "projects/a.txt", "altro.json"}
	for _, n := range want {
		if !WantedClaudeFile(n) {
			t.Errorf("%s dovrebbe servire", n)
		}
	}
	for _, n := range not {
		if WantedClaudeFile(n) {
			t.Errorf("%s non dovrebbe servire", n)
		}
	}
}

// TestIsClaudeManifest: il manifest ha i link agli zip; i dati no.
func TestIsClaudeManifest(t *testing.T) {
	if !IsClaudeManifest([]byte(`{"data_files":[{"export_url":"https://x","filename":"a.zip"}]}`)) {
		t.Error("manifest non riconosciuto")
	}
	if IsClaudeManifest([]byte(`[{"uuid":"x"}]`)) || IsClaudeManifest([]byte(`nope`)) {
		t.Error("falso positivo")
	}
}

// TestClaudeKey: la chiave dipende da tipo e id, non dal titolo; ClaudeKeyOf
// la ritrova dal nome del file, e scarta i file che non sono di `wizki claude`.
func TestClaudeKey(t *testing.T) {
	a := ClaudeItem{Kind: ClaudeChat, ID: "deadbeef-0000-4000", Title: "Pane"}
	b := a
	b.Title = "Pane fatto in casa"
	if a.Key() != b.Key() || a.FileName() == b.FileName() {
		t.Errorf("chiavi %q %q, nomi %q %q", a.Key(), b.Key(), a.FileName(), b.FileName())
	}
	if key, ok := ClaudeKeyOf(b.FileName()); !ok || key != a.Key() {
		t.Errorf("ClaudeKeyOf(%q) = %q, %v", b.FileName(), key, ok)
	}
	for _, name := range []string{"circolare.md", "claude-foto-2026-01-01-x-12345678.md", "claude-chat.md", "claude-chat-deadbeef.txt"} {
		if key, ok := ClaudeKeyOf(name); ok {
			t.Errorf("ClaudeKeyOf(%q) = %q, dovrebbe fallire", name, key)
		}
	}
}
