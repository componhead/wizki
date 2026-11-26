---
description: Acquisisce una fonte dalla inbox nella wiki zk
argument-hint: "[@library/inbox/<file>] [--all] [--yes] [--claude-export <export> [--select]]  (Tab dopo @ per completare; vuoto = scegli dalla inbox)"
allowed-tools: Bash(wizki inbox:*), Bash(wizki extract:*), Bash(wizki claude:*), Bash(wizki index:*), Bash(wizki log:*), Bash(zk -W library:*), Edit(library/**)
---

Argomento ricevuto: `$ARGUMENTS`

Fonti in inbox, nell'ordine di acquisizione (`wizki inbox`):

!`wizki inbox 2>&1`

Opzioni nell'argomento, in qualsiasi posizione:

- `--all` (o `-a`): acquisisci tutte le fonti elencate sopra, una alla volta e
  nell'ordine dato, seguendo "Acquisizione di tutta la inbox" in CLAUDE.md.
  Con `--all` non indicare un file: se c'è anche un file, dimmelo e fermati.
- `--yes` (o `-y`): ingestion diretta, senza domande, seguendo "Ingestion
  diretta" in CLAUDE.md: al punto 5 non fermarti, decidi tu e procedi.
- `--claude-export <export>` (o `-c <export>`): porta nella inbox un export dei
  dati di Claude e acquisisci le fonti che ne escono, seguendo "Export di
  Claude" in CLAUDE.md. `<export>` è la cartella con gli zip scaricati (o uno
  zip, o i file già estratti); togli un eventuale `@` iniziale. Senza
  `<export>`, chiedimelo. Non si combina con un file né con `--all`: se ci
  sono, dimmelo e fermati. Si combina con `--yes`.
- `--select` (o `-s`), solo con `--claude-export`: prima di scrivere nella
  inbox mostrami l'elenco degli elementi dell'export e fammi scegliere quali
  acquisire. Senza `--select` entrano tutti.

Tolte le opzioni (e l'export dopo `--claude-export`), quello che resta è il file.

Se non c'è né un file né `--all` né `--claude-export`, proponimi le fonti elencate sopra come scelta
(AskUserQuestion, la prima marcata come consigliata; se sono più di 4, le prime 4)
e procedi con quella che scelgo. Con `--yes` non chiedere: prendi la prima.
Se la inbox è vuota, dimmelo e fermati.

Se c'è un file, ricavalo: togli un eventuale `@` iniziale e, se non
inizia già con `library/inbox/`, anteponilo. Se il file non esiste, dimmelo e
proponimi le fonti elencate sopra. Non leggere il file direttamente (anche se
allegato con `@`): il testo si ottiene solo con `wizki extract`.

Poi esegui l'ingestion seguendo la sezione "Ingestion di una fonte" di
CLAUDE.md. Senza `--yes`, fermati al punto 5 e attendi la mia conferma su punti
chiave, topic ed entità prima di creare note.
