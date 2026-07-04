# Nyra

Pannello di gestione server (stile Plesk / AAPanel) scritto interamente in Node/TypeScript, con un system agent separato e privilegiato che comunica con il sistema operativo.

## Stack

- **Frontend**: React Router v8 (framework mode, SSR)
- **API server**: Fastify
- **Validazione / tipi**: Zod, condiviso tra server e agent tramite `fastify-type-provider-zod`
- **Persistenza**: SQLite + Drizzle ORM
- **Job queue**: in-process, per operazioni lunghe (install pacchetti, backup, rinnovo certificati)
- **Package manager**: pnpm (workspaces)
- **Comunicazione server ↔ agent**: Unix socket, protocollo custom length-prefixed

## Struttura del monorepo

```
nyra/
├── apps/
│   ├── web/               # Frontend React Router (SSR)
│   ├── server/             # Fastify API — NON privilegiato
│   └── agent/               # System agent — privilegiato, parla con l'OS
├── packages/
│   └── protocol/            # Schemi Zod condivisi (Operation, Request, Response)
├── package.json              # root, con script pnpm --filter
├── pnpm-workspace.yaml         # definisce apps/* e packages/* come workspace
└── tsconfig.base.json           # config TypeScript condivisa
```

### `apps/web`

Frontend in React Router v8, framework mode (loader/action, SSR). Consuma le API REST esposte da `apps/server` e si collega via WebSocket per aggiornamenti in tempo reale (log streaming, stato risorse, progress di operazioni lunghe).

### `apps/server`

Cuore applicativo di Nyra. Gira come **utente non privilegiato**, appartenente al gruppo `nyra` (necessario solo per scrivere sul socket dell'agent, nient'altro).

Responsabilità:
- Espone le API REST e WebSocket verso `apps/web`
- Valida ogni input con Zod (schemi condivisi da `@nyra/protocol` dove applicabile)
- Gestisce autenticazione, sessioni, ruoli
- Legge/scrive su SQLite tramite Drizzle (utenti, configurazioni, cronologia log)
- Gestisce la job queue per operazioni asincrone
- Inoltra le operazioni che richiedono privilegi di sistema all'agent, tramite Unix socket
- **Non esegue mai comandi di sistema direttamente** — ogni azione privilegiata passa dall'agent

### `apps/agent`

Processo separato, gira con privilegi elevati (root o capability specifiche su Unix, servizio con account privilegiato su Windows Server). È l'unico componente autorizzato a toccare il sistema operativo.

Responsabilità:
- Ascolta su `/run/nyra/agent.sock` (permessi `0660`, owner `root:nyra`) su Unix, sulla named pipe `\\.\pipe\nyra-agent` su Windows
- Riceve richieste framed (`[4 byte length][JSON payload]`) e le valida con lo schema `Operation` di `@nyra/protocol`
- **Non esegue mai comandi arbitrari**: ogni operazione è un caso esplicito e tipato (es. `service.restart`, `user.create`, `firewall.rule.add`), mai un campo `command: string` passato a una shell
- Usa `execFile` (mai `exec`) per invocare i binari di sistema (`systemctl`, `useradd`, ecc.), evitando shell injection
- Scrive l'audit log in autonomia (non si fida di log scritti dal server) — timestamp, operazione, esito, identità dell'utente che ha originato la richiesta
- Supporta risposte in streaming (chunk) per operazioni lunghe, propagate dal server al frontend via WebSocket

#### Layer di compatibilità OS (`src/adapters/`)

L'agent non invoca mai binari di sistema direttamente: ogni operazione passa da un **Agent Adapter**, l'interfaccia tipata (`agent-adapter.ts`) che fa da confine tra il protocollo e l'OS. La factory `createAgentAdapter()` seleziona l'implementazione in base a `process.platform`:

- `unix-adapter.ts` — Linux/Unix: `systemctl`, `useradd`, ecc.
- `windows-adapter.ts` — Windows Server: PowerShell (`Restart-Service`), `netsh`, ecc.

Aggiungere il supporto a una nuova operazione significa dichiararla in `@nyra/protocol`, aggiungere il metodo all'interfaccia `AgentAdapter` e implementarlo (o marcarlo `not implemented`) in ogni adapter.

### `packages/protocol`

Package condiviso (`@nyra/protocol`) importato sia da `server` che da `agent`. Contiene:
- `Operation`: discriminated union Zod di tutte le operazioni che l'agent sa eseguire, con payload tipati e validati (regex su username, range su porte, enum su protocolli, ecc.)
- `Request` / `Response` / `StreamChunk`: tipi dei messaggi scambiati sul socket

Ogni nuova capability dell'agent deve essere dichiarata esplicitamente qui prima di poter essere invocata — è il punto centrale che impedisce l'esecuzione di operazioni non previste.

## Comunicazione server ↔ agent

- **Trasporto**: Unix socket locale (`/run/nyra/agent.sock`) su Unix, named pipe (`\\.\pipe\nyra-agent`) su Windows — stessa API `net` di Node, nessuna porta di rete esposta. Il path è centralizzato in `@nyra/protocol` (`defaultSocketPath()`, override con `NYRA_AGENT_SOCKET_PATH`)
- **Framing**: length-prefixed (4 byte big-endian + payload JSON), per gestire payload multilinea/binari e multiplexare più richieste concorrenti sulla stessa connessione tramite `id` di correlazione
- **Sicurezza**: privilege separation netta — se il server viene compromesso, l'attaccante ottiene solo accesso al socket (operazioni whitelisted e validate), non una shell root

## Principi di sicurezza

1. **Privilege separation**: server non privilegiato, agent privilegiato, comunicazione solo tramite protocollo tipato
2. **Whitelist esplicita**: l'agent esegue solo operazioni dichiarate nello schema `Operation`, mai comandi liberi
3. **No shell injection**: uso sistematico di `execFile` con argomenti separati, mai interpolazione di stringhe in una shell
4. **Audit log lato agent**: la fonte di verità sulle operazioni eseguite è l'agent stesso, non il server
5. **Identità propagata**: ogni richiesta all'agent porta con sé l'identità dell'utente autenticato che l'ha originata, per un audit log accurato

## Script principali (root `package.json`)

```json
{
  "scripts": {
    "dev:web": "pnpm --filter @nyra/web dev",
    "dev:server": "pnpm --filter @nyra/server dev",
    "dev:agent": "pnpm --filter @nyra/agent dev",
    "build": "pnpm -r build"
  }
}
```

## Stato del progetto

Setup iniziale del monorepo in corso. Prossimi step:
- [x] Completare scaffold dei quattro package (`web`, `server`, `agent`, `protocol`)
- [x] Definire `tsconfig.base.json` condiviso
- [x] Primo schema Drizzle (utenti, sessioni, audit log)
- [x] Prima operazione end-to-end su `Operation` (es. `service.restart`) per validare il flusso client → server → agent → OS