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
  /** versione a cui si può aggiornare */
  update: string | null;
  support: StackSupport | null;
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
};

export const formatDate = (date: string) =>
  new Date(`${date}T00:00:00`).toLocaleDateString("it-IT", { dateStyle: "medium" });

const ENDING_SOON_DAYS = 90;

/** Avviso sul supporto della serie installata, null se non c'è niente da dire. */
export function supportNotice(instance: StackInstance): string | null {
  if (instance.support === "eol") return "fuori supporto, non riceve più correzioni di sicurezza";
  if (!instance.supportEndsAt) return null;
  const days = (new Date(`${instance.supportEndsAt}T00:00:00`).getTime() - Date.now()) / 86_400_000;
  return days < ENDING_SOON_DAYS ? `supporto fino al ${formatDate(instance.supportEndsAt)}` : null;
}

/** Le istanze che meritano un avviso: da aggiornare o con il supporto finito o in scadenza. */
export function stackNotices(stack: Stack | null): StackInstance[] {
  return (stack?.instances ?? []).filter(
    (instance) => instance.update !== null || supportNotice(instance) !== null,
  );
}

/** Lo stato delle app lo tiene il layout, così menu e pagine mostrano gli stessi avvisi. */
export type DashboardContext = {
  stack: Stack | null;
  setStack: (stack: Stack) => void;
};

export const useDashboardContext = () => useOutletContext<DashboardContext>();
