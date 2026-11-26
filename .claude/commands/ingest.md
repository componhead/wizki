---
description: Acquisisce una fonte dalla inbox nella wiki zk
argument-hint: "[@library/inbox/<file>] [--all] [--yes]  (Tab dopo @ per completare; vuoto = scegli dalla inbox)"
allowed-tools: Bash(wizki inbox:*), Bash(wizki extract:*), Bash(wizki index:*), Bash(wizki log:*), Bash(zk -W library:*), Edit(library/**)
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

Tolte le opzioni, quello che resta è il file.

Se non c'è né un file né `--all`, proponimi le fonti elencate sopra come scelta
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
