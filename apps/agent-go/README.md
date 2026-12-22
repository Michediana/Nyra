# Agent in Go

Sostituto di `apps/agent`, in corso di migrazione. Stesso socket, stesso protocollo, stesso audit log: il server non distingue tra i due.

**Per ora l'agent predefinito resta quello Node.** `pnpm dev` non avvia questo.

## Stato

Portate tutte le operazioni dell'agent Node: servizi, file manager, siti, Docker, pacchetti e database. `user.create` e `firewall.rule.add` rispondono `not implemented`, come in Node.

## Ruoli

Ogni operazione ha un ruolo minimo, indicato in `handlers` (`internal/agent/agent.go`). L'agent lo verifica anche se lo ha già fatto il server, ma si fida del ruolo dichiarato: chi compromette il server può dichiararsi admin.

## Permessi del file manager

A differenza dell'agent Node, qui il ruolo viene controllato:

| Ruolo | Cosa può usare |
|---|---|
| admin | tutto sotto `NYRA_FS_ROOT` (predefinito `/`, `C:\` su Windows) e i volumi Docker |
| operator, viewer | solo `NYRA_WWW_ROOT` (predefinito `/var/www` su Linux, `~/.nyra/www` altrove), niente volumi |

- Il limite passa da `os.Root`, che rifiuta anche i symlink diretti fuori dalla cartella.
- Le cartelle superiori mostrano ai ruoli limitati solo il passo successivo, così da `/` si arriva a `/var/www`.
- I viewer possono solo elencare e leggere.

## Siti: differenze dall'agent Node

- I percorsi dei certificati manuali devono essere assoluti e senza spazi o caratteri speciali, perché finiscono in `nginx.conf`.
- Con Let's Encrypt i percorsi indicati dal client vengono ignorati anche alla creazione.
- Le modifiche ai siti vengono eseguite una alla volta.

## Docker: differenze dall'agent Node

- I viewer non possono leggere i file compose.
- Eliminare un progetto toglie solo il file compose: i dati nella stessa cartella (es. `./data`) restano.
- I file compose vengono salvati con permessi `0600`, perché contengono spesso password.
- I log di un container mantengono l'ordine tra stdout e stderr, e sono limitati all'ultimo MiB.
- Scrivere un file compose equivale a essere root (può montare l'intero disco): solo gli admin possono farlo.

## Pacchetti e database: differenze dall'agent Node

- Chiavi e script dei repository vengono scaricati in una cartella temporanea privata, non in percorsi fissi di `/tmp`.
- Se un'installazione fallisce, il file del repository aggiunto torna com'era: uno rotto bloccherebbe quelle successive.
- MongoDB: la chiave arriva da `pgp.mongodb.com` (il vecchio indirizzo dà 404) e la 7.0 non è disponibile su Ubuntu 24.04, per cui non viene pubblicata.
- Se Redis richiede una password, il pannello mostra l'errore invece di un elenco vuoto.
- Il catalogo (`internal/packages/catalog.json`) è generato da `catalog.ts`. Le ricette di installazione sono in `recipes.go` (apt) e `brew.go` (Homebrew): una nuova app va aggiunta anche lì.

## Comandi

Da `apps/agent-go`:

```sh
go run .                # avvia l'agent (ferma prima quello Node: usano lo stesso socket)
go build -o nyra-agent .
go test ./contract      # test di contratto contro l'agent Go
NYRA_TEST_DOCKER=1 go test ./contract   # anche con il Docker vero (crea e rimuove risorse nyra-test-*)
NYRA_TEST_PACKAGES=redis,nginx go test ./contract   # installa davvero: solo da root in una macchina usa e getta
```

Gli stessi test contro l'agent Node, dopo `pnpm --filter @nyra/agent build`:

```sh
NYRA_AGENT_KIND=node NYRA_AGENT_CMD='["node","../../agent/dist/index.js"]' go test ./contract
```

Con un gestore di versioni che sostituisce `node` con uno shim (es. nvmd) indica il percorso del vero eseguibile, altrimenti i processi restano aperti dopo i test.

## Aggiungere un'operazione

1. Dichiarala in `@nyra/protocol`, rigenera lo schema e aggiungi i test in `contract/`.
2. Scrivi l'operazione e registrala in `handlers` con il suo ruolo minimo.
3. Leggi i campi con i metodi di `Operation.Payload`: non decodificare la richiesta in una struct, perché `encoding/json` ignora maiuscole e minuscole nei nomi e aggirerebbe la validazione.

Su Windows i test sui symlink vengono saltati senza la Modalità sviluppatore; su Linux girano tutti.

## Schema

`internal/protocol/agent-request.schema.json` e `internal/packages/catalog.json` sono generati da `@nyra/protocol`. Dopo una modifica a schemi o catalogo:

```sh
pnpm --filter @nyra/protocol schema
```

I `.refine()` di Zod **non** finiscono nello schema: quelli di `FsPath`, `FsName` e `SiteSettings` sono riscritti in `internal/protocol/refine.go`: se cambiano in Zod, vanno aggiornati anche lì. Lo stesso vale per i `.default()`: i campi omessi arrivano assenti.
