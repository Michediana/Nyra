import { useOutletContext } from "react-router";

// Tipi speculari a @nyra/protocol (stack.ts), come nelle altre pagine.
export type StackApp = {
  id: string;
  name: string;
  description: string;
  category: "webserver" | "php" | "runtime" | "database";
  /** una sola versione installata alla volta */
  single: boolean;
};

export type StackSupport = "lts" | "stable" | "rolling" | "eol";

export type StackInstance = {
  id: string;
  app: string;
  name: string;
  series: string;
  version: string;
  port: number;
  installed: boolean;
  serviceState: "active" | "inactive" | "failed" | "unknown" | null;
  /** cosa non va nel servizio, null se va tutto bene */
  problem: string | null;
  startedAt: string | null;
  memoryBytes: number | null;
  /** versione a cui si può aggiornare */
  update: string | null;
  support: StackSupport | null;
  supportEndsAt: string | null;
  /** estensioni di PHP aggiunte dal pannello */
  extensions: string[];
};

export type ComposerVersion = {
  version: string;
  update: string | null;
  supportEndsAt: string | null;
};

export type Stack = {
  supported: boolean;
  message: string | null;
  apps: StackApp[];
  instances: StackInstance[];
  checkedAt: string | null;
  checking: boolean;
  checkFailed: string[];
  /** vuoto senza un PHP; due versioni solo se un PHP è troppo vecchio per l'ultima */
  composer: ComposerVersion[];
};

export const formatDate = (date: string) =>
  new Date(`${date}T00:00:00`).toLocaleDateString("it-IT", { dateStyle: "medium" });

/** Chi può raggiungere l'app. PHP non usa porte: risponde su un socket. Node.js
 * non è un servizio: serve sapere dove sono i suoi programmi. */
export function reachability(instance: StackInstance): string | null {
  if (instance.app === "nginx") return "Porte 80 e 443, riceve tutti i siti";
  if (instance.app === "node") return `Programmi in /nyra/server/node/${instance.series}/current/bin`;
  if (instance.app === "lsphp") return "Per i siti con OpenLiteSpeed: parte quando arriva una richiesta";
  if (instance.app === "frankenphp") return "Per i siti con FrankenPHP: ognuno avvia il suo";
  if (instance.port === 0) return null;
  return `Porta ${instance.port}, solo da questo server`;
}

const CATEGORY_ORDER: StackApp["category"][] = ["webserver", "php", "database", "runtime"];

/** Le app installate che sono un servizio: Node.js, LSPHP e FrankenPHP sono
 * solo programmi. */
export function stackServices(stack: Stack): { app: StackApp; instance: StackInstance }[] {
  return stack.instances
    .flatMap((instance) => {
      const app = stack.apps.find((item) => item.id === instance.app);
      return app && instance.installed && instance.serviceState !== null ? [{ app, instance }] : [];
    })
    .sort((a, b) => CATEGORY_ORDER.indexOf(a.app.category) - CATEGORY_ORDER.indexOf(b.app.category));
}

export type ServiceTone = "ok" | "problem" | "stopped" | "pending";

export function serviceStatus(instance: StackInstance): { tone: ServiceTone; label: string } {
  if (instance.serviceState === "failed") return { tone: "problem", label: "In errore" };
  if (instance.problem) return { tone: "problem", label: "Con problemi" };
  if (instance.serviceState === "active") return { tone: "ok", label: "Online" };
  if (instance.serviceState === "inactive") return { tone: "stopped", label: "Offline" };
  return { tone: "pending", label: "In avvio o in arresto" };
}

const ENDING_SOON_DAYS = 90;

/** Avviso sul supporto della serie installata, null se non c'è niente da dire. */
export function supportNotice(
  instance: Pick<StackInstance, "support" | "supportEndsAt">,
): string | null {
  if (instance.support === "eol") return "fuori supporto, non riceve più correzioni di sicurezza";
  if (!instance.supportEndsAt) return null;
  const days = (new Date(`${instance.supportEndsAt}T00:00:00`).getTime() - Date.now()) / 86_400_000;
  return days < ENDING_SOON_DAYS ? `supporto fino al ${formatDate(instance.supportEndsAt)}` : null;
}

export type StackNotice = {
  id: string;
  name: string;
  version: string;
  update: string | null;
  support: string | null;
};

/** Le app che meritano un avviso: da aggiornare o con il supporto finito o in scadenza. */
export function stackNotices(stack: Stack | null): StackNotice[] {
  const instances = (stack?.instances ?? [])
    .map(({ id, name, version, update, ...rest }) => ({
      id,
      name,
      version,
      update,
      support: supportNotice(rest),
    }))
    .filter((notice) => notice.update !== null || notice.support !== null);
  const composer = (stack?.composer ?? [])
    .filter((item) => item.update !== null)
    .map(({ version, update }) => ({
      id: `composer@${version}`,
      name: "Composer",
      version,
      update,
      support: null,
    }));
  return [...instances, ...composer];
}

/** Lo stato delle app lo tiene il layout, così menu e pagine mostrano gli stessi avvisi. */
export type DashboardContext = {
  stack: Stack | null;
  setStack: (stack: Stack) => void;
  /** perché l'ultima lettura non è riuscita: stack è quello di prima */
  stackError: string | null;
  reloadStack: () => Promise<void>;
};

export const useDashboardContext = () => useOutletContext<DashboardContext>();
