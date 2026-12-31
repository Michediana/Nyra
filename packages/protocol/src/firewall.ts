import { z } from "zod";
import { PkgJobId, PkgJobState } from "./catalog.js";

export const Port = z.number().int().min(1).max(65535);

/** Le porte del pannello, sempre aperte. Le aggiunge il server a ogni richiesta:
 * quelle eventualmente mandate dal browser vengono scartate. */
export const PanelPorts = z.array(Port).min(1).max(8);

/** limit: consente, ma ferma chi prova a collegarsi troppe volte. Non c'è con firewalld. */
export const FirewallAction = z.enum(["allow", "deny", "reject", "limit"]);
export type FirewallAction = z.infer<typeof FirewallAction>;

export const FirewallProtocol = z.enum(["tcp", "udp", "any"]);
export type FirewallProtocol = z.infer<typeof FirewallProtocol>;

/** Una porta o un intervallo, "3000:3010". */
export const FirewallPorts = z.string().regex(/^\d{1,5}(:\d{1,5})?$/, "invalid ports");

/** Un indirizzo o una rete: la validità la verifica l'agent. */
export const FirewallSource = z.string().regex(/^[0-9A-Fa-f.:]{2,45}(\/\d{1,3})?$/, "invalid source");

/** Niente apostrofi: UFW non li accetta. */
export const FirewallComment = z.string().regex(/^[\p{L}\p{N}][\p{L}\p{N} .,:()_/@+-]{0,59}$/u, "invalid comment");

export const FirewallRuleId = z.string().regex(/^[0-9a-f]{16}$/, "invalid rule");

export const FirewallRule = z.object({
  id: FirewallRuleId,
  /** Come la scrive UFW, anche con firewalld. */
  text: z.string(),
  /** Aggiunta fuori dal pannello in una forma non interpretata: conta solo text. */
  custom: z.boolean(),
  /** È la porta del pannello: non si può togliere. */
  reserved: z.boolean(),
  action: z.string(),
  protocol: z.string(),
  /** Vuota per tutte le porte. */
  ports: z.string(),
  /** Vuota per chiunque. */
  source: z.string(),
  comment: z.string(),
});
export type FirewallRule = z.infer<typeof FirewallRule>;

/** partial: solo da alcuni indirizzi. unknown: dipende da una regola non interpretata. */
export const FirewallReach = z.enum(["open", "partial", "closed", "unknown"]);
export type FirewallReach = z.infer<typeof FirewallReach>;

export const FirewallStatusResult = z.object({
  supported: z.boolean(),
  message: z.string().nullable(),
  /** Basta installarlo (firewall.install, che aggiunge anche nftables). */
  installable: z.boolean(),
  /** firewalld su RHEL e le sue copie. */
  engine: z.enum(["ufw", "firewalld"]),
  active: z.boolean(),
  /** Ciò che nessuna regola consente viene bloccato. */
  defaultDeny: z.boolean(),
  panelPorts: z.array(z.number().int()),
  /** Nell'ordine in cui valgono: conta la prima che corrisponde. */
  rules: z.array(FirewallRule),
  /** I programmi in ascolto su indirizzi raggiungibili da fuori. */
  listening: z.array(
    z.object({
      port: z.number().int(),
      protocol: z.string(),
      /** Vuoto se non si sa. */
      process: z.string(),
      /** Porta pubblicata da un container, di cui process è il nome. */
      docker: z.boolean(),
      reserved: z.boolean(),
      reach: FirewallReach,
      /** Come sarebbe con il firewall acceso. */
      reachActive: FirewallReach,
    }),
  ),
  /** Porte che si aprono insieme all'attivazione, oltre a quella del pannello. */
  automatic: z.array(z.object({ port: z.number().int(), label: z.string() })),
  docker: z.object({
    installed: z.boolean(),
    /** C'è nftables, che serve a proteggere i container. */
    ready: z.boolean(),
    /** Le regole valgono anche per i container, a firewall acceso. */
    enabled: z.boolean(),
  }),
  /** Modifica in attesa di conferma: allo scadere torna tutto com'era. */
  pending: z.object({ what: z.string(), secondsLeft: z.number().int() }).nullable(),
});
export type FirewallStatusResult = z.infer<typeof FirewallStatusResult>;

export const FirewallJob = z.object({
  id: PkgJobId,
  state: PkgJobState,
  log: z.string(),
  startedAt: z.string(),
  finishedAt: z.string().nullable(),
  error: z.string().nullable(),
});
export type FirewallJob = z.infer<typeof FirewallJob>;
