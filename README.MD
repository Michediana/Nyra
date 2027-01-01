# Nyra

Pannello di gestione server (stile Plesk / AAPanel): interfaccia in React, server e system agent in Go. L'agent è separato e privilegiato, ed è l'unico a modificare il sistema operativo.

In produzione girano solo due processi Go, circa 30 MB in totale. Node serve soltanto per sviluppare e compilare l'interfaccia.

## Installazione

Su un server con uno dei [sistemi supportati](#compatibilità-tra-sistemi-operativi), da root:

```bash
curl -fsSL https://github.com/Michediana/Nyra/releases/latest/download/install.sh | sudo bash
```

Alla fine mostra l'indirizzo segreto del pannello, per esempio `https://203.0.113.10:4000/k7m2q9x4t6b3n8za`, e il codice per creare il primo amministratore. Il pannello risponde in HTTPS con un certificato creato da Nyra: il browser avvisa, e l'impronta mostrata dall'installazione permette di riconoscerlo. Gli aggiornamenti si installano dalla pagina Aggiornamenti, o rilanciando lo stesso comando. Come nasce una release: [release/README.md](release/README.md).

### Accesso al pannello

- **Indirizzo segreto**: senza l'ultima parte il pannello risponde 404, pagina di accesso compresa. Si cambia o si toglie dalla pagina Account. Le nuove installazioni lo hanno già; chi aggiorna da una versione precedente alla 0.1.2 lo attiva da lì.
- **Dominio, facoltativo**: con un record DNS verso il server e la porta 80 raggiungibile, Nyra ottiene e rinnova un certificato Let's Encrypt e il browser non avvisa più: `https://pannello.example.com:4000/k7m2q9x4t6b3n8za`. L'indirizzo IP continua a funzionare. Si attiva dalla pagina Account.
- **Tentativi**: 5 errori bloccano per 5 minuti solo chi li ha fatti. Dopo 30 errori da indirizzi diversi, sullo stesso account si entra solo dai browser già usati.
- **Pagina Account**: verifica in due passaggi, cambio password, sessioni aperte e ultimi accessi.

Dal server, con sudo:

| Comando | |
|---|---|
| `nyra info` | indirizzo del pannello, codice di primo accesso se serve ancora, impronta del certificato |
| `nyra address new`, `PERCORSO` o `off` | cambia o toglie l'indirizzo segreto |
| `nyra domain NOME` o `off` | attiva o toglie il dominio |
| `nyra reset-password [USERNAME]` | crea una nuova password e chiude le sessioni |
| `nyra disable-2fa [USERNAME]` | se hai perso telefono e codici di recupero |

## Stack

- **Frontend**: React Router v8 (framework mode, SPA)
- **API server**: Go (1.27.5 o successivo), `net/http`; serve anche la webapp
- **System agent**: Go
- **Validazione**: l'agent usa il JSON Schema generato dagli schemi Zod di `@nyra/protocol`
- **Persistenza**: SQLite (driver in puro Go, senza compilatore C)
- **Job queue**: nell'agent, per operazioni lunghe (install pacchetti, rinnovo certificati)
- **Package manager**: npm (workspaces)
- **Comunicazione server ↔ agent**: Unix socket, protocollo custom length-prefixed

## Struttura del monorepo

```
nyra/
├── apps/
│   ├── web/               # Frontend React Router (SPA)
│   ├── server/             # API e webapp, in Go — NON privilegiato
│   └── agent/               # System agent in Go — privilegiato, parla con l'OS
├── packages/
│   └── protocol/            # Schemi Zod condivisi (Operation, Request, Response)
├── package.json              # root: script e workspace (apps/* e packages/*)
└── tsconfig.base.json           # config TypeScript condivisa
```

### `apps/web`

SPA in React Router v8, framework mode (`clientLoader`/`clientAction`). La build produce solo file statici, che `apps/server` serve insieme alle API. In sviluppo la serve Vite, che inoltra `/api` al server (indirizzo diverso con `NYRA_SERVER_URL`).

### `apps/server`

Scritto in Go. Gira come **utente non privilegiato**, appartenente al gruppo `nyra` (necessario solo per scrivere sul socket dell'agent, nient'altro).

Responsabilità:
- Serve la webapp, le API REST e il WebSocket del terminale, tutto sulla stessa porta
- Gestisce autenticazione, 2FA, sessioni e ruoli, su SQLite
- Legge metriche e processi della macchina. Ogni minuto salva CPU, RAM, carico e dischi per il Monitor risorse: oltre due giorni resta un punto ogni 10 minuti, e per quanto tenerli si sceglie dal pannello
- Inoltra all'agent le operazioni che richiedono privilegi: le route stanno in `agentRoutes` (`internal/api/agent.go`), ognuna con il ruolo minimo e i campi ammessi. I valori li valida l'agent
- **Non esegue mai comandi privilegiati** — ogni azione di questo tipo passa dall'agent. Il terminale, riservato agli admin, apre una shell con l'utenza del server; quello nella pagina di un sito lo apre l'agent, con l'utente del sito

| Variabile | Predefinito | |
|---|---|---|
| `PORT` | `4000` | |
| `NYRA_HOST` | `0.0.0.0` | `127.0.0.1` dietro un reverse proxy; decide anche quali porte il firewall tiene sempre aperte |
| `NYRA_DB_PATH` | `./data/nyra.db` | |
| `NYRA_WEB_DIR` | `../web/build/client` | cartella della webapp compilata |
| `NYRA_AGENT_SOCKET_PATH` | come l'agent | |

Un reverse proxy sulla stessa macchina deve inoltrare i WebSocket e questi header, usati per il controllo dell'origine, i limiti per client e il cookie `Secure`:

```nginx
proxy_set_header Host $host;
proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
proxy_set_header X-Forwarded-Proto $scheme;
```

### `apps/agent`

Processo separato scritto in Go, gira con privilegi elevati (root o capability specifiche su Unix, servizio con account privilegiato su Windows Server). È l'unico componente autorizzato a toccare il sistema operativo.

Responsabilità:
- Ascolta su `/run/nyra/agent.sock` (permessi `0660`, owner `root:nyra`) su Unix, sulla named pipe `\\.\pipe\nyra-agent` su Windows
- Riceve richieste framed (`[4 byte length][JSON payload]`) e le valida con il JSON Schema generato da `@nyra/protocol`
- **Non esegue mai comandi arbitrari**: ogni operazione è un caso esplicito e tipato (es. `service.restart`, `user.create`, `firewall.rule.add`), mai un campo `command: string` passato a una shell
- Usa `os/exec` con argomenti separati (mai una shell) per invocare i binari di sistema (`systemctl`, `useradd`, ecc.), evitando shell injection
- Scrive l'audit log in autonomia (non si fida di log scritti dal server) — timestamp, operazione, esito, identità dell'utente che ha originato la richiesta
- Verifica anche il ruolo minimo richiesto da ogni operazione
- Esegue le operazioni lunghe come job in background, di cui il pannello legge stato e log

#### Compatibilità tra sistemi operativi

| Sistema | x86_64 | ARM64 |
|---|---|---|
| Ubuntu 26.04 LTS | Supportato | Non provato, senza MySQL |
| Ubuntu 24.04 LTS | Supportato | Non provato, senza MySQL |
| Ubuntu 22.04 LTS | Provato in parte | Non provato, senza MySQL |
| Debian 13 | Supportato | Non provato, senza MySQL e MongoDB |
| Debian 12 | Supportato | Non provato, senza MySQL e MongoDB |
| AlmaLinux 9 e 10 | Supportato | Non provato |
| RHEL e Rocky Linux 9 e 10 | Compatibile, provato solo su AlmaLinux | Non provato |

- **Requisiti**: systemd e apt o dnf. Le derivate di Debian e Ubuntu, come Linux Mint e Pop!_OS, non sono supportate.
- **RHEL, AlmaLinux e Rocky Linux**: il firewall è firewalld e SELinux resta attivo. PHP arriva da Remi e ha bisogno di EPEL e del repository CRB, che Nyra attiva installandolo. Vedi [Famiglia RHEL](apps/agent/README.md#famiglia-rhel).
- **Versioni delle app**: sono quelle che i repository ufficiali pubblicano per ogni sistema. Per esempio, su Ubuntu 26.04 e Debian 13 c'è solo MongoDB 9.0.
- **Non supportati**: Ubuntu 20.04 e le versioni non LTS, Debian 11, RHEL 8 e le sue copie, Fedora, CentOS Stream e Amazon Linux.
- **Solo per lo sviluppo**: Windows, dove le installazioni sono simulate, e macOS.

Le differenze tra piattaforme stanno in file separati, scelti in compilazione: `*_unix.go` (`systemctl`, Unix socket) e `*_windows.go` (PowerShell, named pipe). Il gestore pacchetti è apt o dnf su Linux, Homebrew su macOS e simulato su Windows.

Permessi, comandi e istruzioni per aggiungere un'operazione sono in [apps/agent/README.md](apps/agent/README.md).

### `packages/protocol`

Package `@nyra/protocol`, usato solo in sviluppo: `npm run schema -w @nyra/protocol` genera lo schema per l'agent e il catalogo delle app per agent e server. Va rieseguito dopo ogni modifica. Contiene:
- `Operation`: discriminated union Zod di tutte le operazioni che l'agent sa eseguire, con payload tipati e validati (regex su username, range su porte, enum su protocolli, ecc.)
- `Request` / `Response` / `StreamChunk`: tipi dei messaggi scambiati sul socket

Ogni nuova capability dell'agent deve essere dichiarata esplicitamente qui prima di poter essere invocata — è il punto centrale che impedisce l'esecuzione di operazioni non previste.

## Comunicazione server ↔ agent

- **Trasporto**: Unix socket locale (`/run/nyra/agent.sock`) su Unix, named pipe (`\\.\pipe\nyra-agent`) su Windows, nessuna porta di rete esposta. Il path predefinito è definito nell'agent (`internal/transport`) e replicato nel server (`internal/agentclient`), override con `NYRA_AGENT_SOCKET_PATH`
- **Framing**: length-prefixed (4 byte big-endian + payload JSON), per gestire payload multilinea/binari e multiplexare più richieste concorrenti sulla stessa connessione tramite `id` di correlazione
- **Sicurezza**: privilege separation netta — se il server viene compromesso, l'attaccante ottiene solo accesso al socket (operazioni whitelisted e validate), non una shell root

## Principi di sicurezza

1. **Privilege separation**: server non privilegiato, agent privilegiato, comunicazione solo tramite protocollo tipato
2. **Whitelist esplicita**: l'agent esegue solo operazioni dichiarate nello schema `Operation`, mai comandi liberi
3. **No shell injection**: comandi sempre lanciati con argomenti separati, mai interpolazione di stringhe in una shell
4. **Audit log lato agent**: la fonte di verità sulle operazioni eseguite è l'agent stesso, non il server
5. **Identità propagata**: ogni richiesta all'agent porta con sé l'identità dell'utente autenticato che l'ha originata, per un audit log accurato

## Script principali (root `package.json`)

```json
{
  "scripts": {
    "dev": "concurrently \"npm:dev:*\"",
    "dev:web": "npm run dev -w @nyra/web",
    "dev:server": "npm run dev -w @nyra/server",
    "dev:agent": "npm run dev -w @nyra/agent",
    "dev:protocol": "npm run dev -w @nyra/protocol",
    "build": "npm run build --workspaces"
  }
}
```

## Stato del progetto

Setup iniziale del monorepo in corso. Prossimi step:
- [x] Completare scaffold dei quattro package (`web`, `server`, `agent`, `protocol`)
- [x] Definire `tsconfig.base.json` condiviso
- [x] Primo schema del database (utenti, sessioni, audit log)
- [x] Prima operazione end-to-end su `Operation` (es. `service.restart`) per validare il flusso client → server → agent → OS

## Licenza

Nyra è software libero, distribuito con licenza [GNU AGPL 3.0](LICENSE). Chi lo modifica e lo offre ad altri, anche solo attraverso la rete, deve renderne disponibile il codice. I siti ospitati con Nyra non ne sono toccati.
