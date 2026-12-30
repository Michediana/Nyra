import { useEffect, useRef, useState } from "react";
import { useFetcher, useRevalidator, useRouteLoaderData } from "react-router";
import {
  DownloadIcon,
  InfoIcon,
  PackageIcon,
  RefreshCwIcon,
  RotateCcwIcon,
  Trash2Icon,
} from "lucide-react";
import { AppIcon } from "~/components/app-icon";
import { ComposerCard } from "~/components/composer-card";
import { StackAppCard } from "~/components/stack-app-card";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "~/components/ui/alert-dialog";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "~/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "~/components/ui/dialog";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "~/components/ui/empty";
import { apiFetch } from "~/lib/api";
import { useDashboardContext, type Stack, type StackApp } from "~/lib/stack";
import { cn } from "~/lib/utils";
import type { clientLoader as dashboardLoader } from "./dashboard";
import type { Route } from "./+types/apps";

// Tipi speculari a @nyra/protocol (catalog.ts): duplicati qui per non
// trascinare zod nel bundle client, come già fatto dal file manager.
type AppCategory = "webserver" | "php" | "database";

type CatalogEntry = {
  id: string;
  name: string;
  family: string;
  familyName: string;
  versionLabel: string | null;
  description: string;
  category: AppCategory;
  serviceName: string | null;
};

/** Voci della stessa family raggruppate in una card sola: la scelta della
 * versione avviene nel dialog di installazione. */
type FamilyGroup = {
  id: string;
  name: string;
  description: string;
  entries: CatalogEntry[];
};

function groupByFamily(entries: CatalogEntry[]): FamilyGroup[] {
  const groups: FamilyGroup[] = [];
  for (const entry of entries) {
    const existing = groups.find((group) => group.id === entry.family);
    if (existing) {
      existing.entries.push(entry);
    } else {
      groups.push({
        id: entry.family,
        name: entry.familyName,
        description: entry.description,
        entries: [entry],
      });
    }
  }
  return groups;
}

type AppStatus = {
  id: string;
  available: boolean;
  installed: boolean;
  installedVersion: string | null;
  candidateVersion: string | null;
  updateAvailable: boolean;
  serviceState: "active" | "inactive" | "failed" | "unknown" | null;
};

type PkgAction = "install" | "upgrade" | "remove";

type PkgJob = {
  id: string;
  appId: string;
  action: PkgAction;
  state: "running" | "success" | "error";
  log: string;
  startedAt: string;
  finishedAt: string | null;
  error: string | null;
};

const CATEGORY_TITLES: Record<StackApp["category"], string> = {
  webserver: "Web server",
  php: "Versioni PHP",
  runtime: "Runtime",
  database: "Database",
};

const CATEGORY_ORDER: StackApp["category"][] = ["webserver", "php", "runtime", "database"];

const ACTION_TITLES: Record<PkgAction, string> = {
  install: "Installazione",
  upgrade: "Aggiornamento",
  remove: "Rimozione",
};

/** Le app installate sotto /nyra. Se non sono disponibili resta il catalogo. */
async function loadStack(): Promise<{ stack: Stack; stackError: string | null }> {
  const response = await apiFetch("/api/stack");
  if (response.ok) return { stack: (await response.json()) as Stack, stackError: null };
  const body = (await response.json().catch(() => null)) as { error?: string } | null;
  return {
    stack: {
      supported: false,
      message: null,
      apps: [],
      instances: [],
      checkedAt: null,
      checking: false,
      checkFailed: [],
      composer: [],
    },
    stackError: body?.error ?? `impossibile leggere le app di Nyra (HTTP ${response.status})`,
  };
}

export async function clientLoader() {
  const [response, stack] = await Promise.all([apiFetch("/api/apps"), loadStack()]);
  if (!response.ok) {
    const body = (await response.json().catch(() => null)) as { error?: string } | null;
    return {
      catalog: [] as CatalogEntry[],
      apps: [] as AppStatus[],
      supported: false,
      platformMessage: null as string | null,
      ...stack,
      error: body?.error ?? `impossibile leggere lo stato delle app (HTTP ${response.status})`,
    };
  }
  const data = (await response.json()) as {
    catalog: CatalogEntry[];
    apps: AppStatus[];
    supported: boolean;
    platformMessage: string | null;
  };
  return { ...data, ...stack, error: null };
}

export async function clientAction({ request }: Route.ClientActionArgs) {
  const formData = await request.formData();
  const intent = formData.get("intent");
  const appId = String(formData.get("appId") ?? "");

  switch (intent) {
    case "apply": {
      const pkgAction = String(formData.get("pkgAction") ?? "") as PkgAction;
      const response = await apiFetch("/api/apps/apply", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ appId, action: pkgAction }),
      });
      const body = (await response.json().catch(() => null)) as
        | { jobId?: string; error?: string }
        | null;
      if (!response.ok || !body?.jobId) {
        return { error: body?.error ?? `operazione fallita (HTTP ${response.status})` };
      }
      return { ok: true as const, jobId: body.jobId, error: null };
    }
    case "restart": {
      const response = await apiFetch("/api/apps/service-restart", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ appId }),
      });
      if (!response.ok) {
        const body = (await response.json().catch(() => null)) as { error?: string } | null;
        return { error: body?.error ?? `riavvio fallito (HTTP ${response.status})` };
      }
      return { ok: true as const, error: null };
    }
    default:
      return { error: "azione sconosciuta" };
  }
}

function InstalledBadges({ entry, status }: { entry: CatalogEntry; status: AppStatus }) {
  return (
    <div className="flex flex-wrap gap-1.5">
      <Badge variant="secondary">
        {entry.versionLabel ? `${entry.versionLabel} · ` : ""}installato{" "}
        {status.installedVersion ?? ""}
      </Badge>
      {status.updateAvailable ? <Badge>Aggiornamento disponibile</Badge> : null}
      {status.serviceState === "active" ? (
        <Badge variant="secondary" className="text-emerald-600 dark:text-emerald-400">
          servizio attivo
        </Badge>
      ) : status.serviceState === "failed" ? (
        <Badge variant="destructive">servizio in errore</Badge>
      ) : status.serviceState === "inactive" ? (
        <Badge variant="outline">servizio fermo</Badge>
      ) : null}
    </div>
  );
}

/** Quando Nyra ha cercato aggiornamenti e cosa ha trovato. */
function UpdateCheck({ stack, canCheck }: { stack: Stack; canCheck: boolean }) {
  const revalidator = useRevalidator();
  const [error, setError] = useState<string | null>(null);
  const updates = [...stack.instances, ...stack.composer].filter((item) => item.update !== null).length;

  // il controllo continua sul server: si rilegge finché non è finito
  useEffect(() => {
    if (!stack.checking) return;
    const interval = setInterval(() => {
      if (revalidator.state === "idle") void revalidator.revalidate();
    }, 2000);
    return () => clearInterval(interval);
  }, [stack.checking, revalidator]);

  const check = async () => {
    setError(null);
    try {
      const response = await apiFetch("/api/stack/check", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: "{}",
      });
      if (!response.ok) {
        const body = (await response.json().catch(() => null)) as { error?: string } | null;
        setError(body?.error ?? `controllo fallito (HTTP ${response.status})`);
        return;
      }
      await revalidator.revalidate();
    } catch {
      setError("server non raggiungibile");
    }
  };

  const failed = stack.checking ? [] : stack.checkFailed;
  return (
    <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border px-4 py-3 text-sm">
      <div className="flex flex-col gap-0.5">
        <span className="font-medium">
          {updates > 0
            ? updates === 1
              ? "1 aggiornamento disponibile"
              : `${updates} aggiornamenti disponibili`
            : stack.checkedAt && failed.length === 0
              ? "Le app installate sono aggiornate"
              : "Aggiornamenti da verificare"}
        </span>
        <span className="text-xs text-muted-foreground">
          {stack.checking
            ? "Controllo in corso…"
            : stack.checkedAt
              ? `Ultimo controllo: ${new Date(stack.checkedAt).toLocaleString("it-IT", { dateStyle: "medium", timeStyle: "short" })}`
              : "Controllo non ancora completato"}
        </span>
        {failed.length > 0 ? (
          <span className="text-xs text-destructive">
            Impossibile leggere le versioni di {failed.join(", ")}
          </span>
        ) : null}
        {error ? <span className="text-xs text-destructive">{error}</span> : null}
      </div>
      <Button
        variant="outline"
        size="sm"
        disabled={!canCheck || stack.checking}
        onClick={() => void check()}
      >
        <RefreshCwIcon data-icon="inline-start" />
        Controlla ora
      </Button>
    </div>
  );
}

export default function Apps({ loaderData }: Route.ComponentProps) {
  const { catalog, apps, supported, platformMessage, stack, stackError, error } = loaderData;

  const { setStack } = useDashboardContext();
  useEffect(() => {
    if (!stackError) setStack(stack);
  }, [stack, stackError, setStack]);

  const dashboardData = useRouteLoaderData<typeof dashboardLoader>("routes/dashboard");
  const role = dashboardData?.user.role;
  const isAdmin = role === "admin";
  const canRestart = role === "admin" || role === "operator";

  const applyFetcher = useFetcher<typeof clientAction>();
  const restartFetcher = useFetcher<typeof clientAction>();
  const revalidator = useRevalidator();

  const [job, setJob] = useState<PkgJob | null>(null);
  const [jobDialogOpen, setJobDialogOpen] = useState(false);
  const [removeTarget, setRemoveTarget] = useState<CatalogEntry | null>(null);
  const [installTarget, setInstallTarget] = useState<FamilyGroup | null>(null);
  const [installVersionId, setInstallVersionId] = useState<string | null>(null);
  const seenJobIdRef = useRef<string | null>(null);
  const logRef = useRef<HTMLPreElement>(null);

  const statusOf = (appId: string) => apps.find((status) => status.id === appId);

  // un'apply riuscita restituisce il jobId: da lì in poi si fa polling
  useEffect(() => {
    const jobId = applyFetcher.data && "jobId" in applyFetcher.data ? applyFetcher.data.jobId : null;
    if (applyFetcher.state === "idle" && jobId && jobId !== seenJobIdRef.current) {
      seenJobIdRef.current = jobId;
      setJob(null);
      setJobDialogOpen(true);
    }
  }, [applyFetcher.state, applyFetcher.data]);

  const jobSettled = job !== null && job.state !== "running";
  const revalidateRef = useRef(revalidator.revalidate);
  useEffect(() => {
    revalidateRef.current = revalidator.revalidate;
  }, [revalidator]);

  // non dipende da job né da revalidator: a ogni risposta si ripartirebbe
  // subito, senza aspettare l'intervallo
  useEffect(() => {
    const jobId = seenJobIdRef.current;
    if (!jobDialogOpen || !jobId || jobSettled) return;

    let cancelled = false;
    const poll = async () => {
      try {
        const response = await fetch(`/api/apps/job/${encodeURIComponent(jobId)}`);
        if (!response.ok || cancelled) return;
        const next = (await response.json()) as PkgJob;
        if (cancelled || !next?.id) return;
        setJob(next);
        if (next.state !== "running") {
          // stato dei pacchetti cambiato: ricarica le card
          void revalidateRef.current();
        }
      } catch {
        // errore transitorio di rete: si ritenta al prossimo giro
      }
    };
    void poll();
    const interval = setInterval(poll, 1500);
    return () => {
      cancelled = true;
      clearInterval(interval);
    };
  }, [jobDialogOpen, jobSettled]);

  // il log del job cresce: tieni la vista ancorata in fondo
  useEffect(() => {
    if (logRef.current) {
      logRef.current.scrollTop = logRef.current.scrollHeight;
    }
  }, [job?.log]);

  const startApply = (appId: string, pkgAction: PkgAction) => {
    applyFetcher.submit({ intent: "apply", appId, pkgAction }, { method: "post" });
  };

  const applyBusy = applyFetcher.state !== "idle" || job?.state === "running";
  const restartingAppId =
    restartFetcher.state !== "idle" ? String(restartFetcher.formData?.get("appId") ?? "") : null;

  const bannerError =
    error ??
    stackError ??
    applyFetcher.data?.error ??
    restartFetcher.data?.error ??
    null;

  const jobCatalogEntry = job ? catalog.find((entry) => entry.id === job.appId) : null;

  return (
    <div className="flex flex-1 flex-col gap-4">
      {platformMessage ? (
        <div className="flex items-start gap-2 rounded-lg border border-amber-500/50 bg-amber-500/10 px-4 py-3 text-sm text-amber-700 dark:text-amber-400">
          <InfoIcon className="mt-0.5 size-4 shrink-0" />
          {platformMessage}
        </div>
      ) : null}

      {bannerError ? (
        <div className="rounded-lg border border-destructive/50 bg-destructive/10 px-4 py-3 text-sm text-destructive">
          {bannerError}
        </div>
      ) : null}

      {stack.instances.some((instance) => instance.installed) ? (
        <UpdateCheck stack={stack} canCheck={canRestart} />
      ) : null}

      {!supported && !error ? (
        <Empty className="flex-1 rounded-xl border border-dashed">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <PackageIcon />
            </EmptyMedia>
            <EmptyTitle>App Store non disponibile</EmptyTitle>
            <EmptyDescription>
              {platformMessage ?? "il gestore pacchetti di questa piattaforma non è supportato"}
            </EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : (
        CATEGORY_ORDER.map((category) => {
          const stackApps = stack.apps.filter((app) => app.category === category);
          // un'app gestita sotto /nyra resta nel catalogo solo se era già
          // installata nel sistema: si può usare e rimuovere, non reinstallare
          const isStackFamily = (family: string) => stackApps.some((app) => app.id === family);
          const entries = catalog.filter(
            (entry) =>
              entry.category === category &&
              (!isStackFamily(entry.family) || statusOf(entry.id)?.installed),
          );
          if (entries.length === 0 && stackApps.length === 0) return null;
          return (
            <section key={category} className="flex flex-col gap-3">
              <h2 className="text-lg font-semibold">{CATEGORY_TITLES[category]}</h2>
              <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
                {stackApps.map((app) => (
                  <StackAppCard
                    key={app.id}
                    app={app}
                    instances={stack.instances.filter((instance) => instance.app === app.id)}
                    isAdmin={isAdmin}
                    canOperate={canRestart}
                  />
                ))}
                {category === "php" && stack.composer.length > 0 ? (
                  <ComposerCard versions={stack.composer} isAdmin={isAdmin} />
                ) : null}
                {groupByFamily(entries).map((family) => {
                  const external = isStackFamily(family.id);
                  const installedEntries = family.entries.filter(
                    (entry) => statusOf(entry.id)?.installed,
                  );
                  const installableEntries = family.entries.filter((entry) => {
                    const status = statusOf(entry.id);
                    return (status?.available ?? true) && !status?.installed;
                  });
                  const anyAvailable = family.entries.some(
                    (entry) => statusOf(entry.id)?.available ?? true,
                  );
                  return (
                    <Card key={family.id} className="flex flex-col">
                      <CardHeader className="flex items-start gap-3">
                        <AppIcon app={family.id} />
                        <div className="flex min-w-0 flex-col gap-1">
                          <CardTitle>
                            {family.name}
                            {external ? " (installato nel sistema)" : ""}
                          </CardTitle>
                          <CardDescription>{family.description}</CardDescription>
                        </div>
                      </CardHeader>
                      <CardContent className="flex flex-1 flex-col gap-3">
                        {!anyAvailable ? (
                          <Badge variant="outline" className="self-start">
                            Non disponibile su questa piattaforma
                          </Badge>
                        ) : installedEntries.length === 0 ? (
                          <Badge variant="outline" className="self-start">
                            Non installato
                          </Badge>
                        ) : (
                          installedEntries.map((entry) => {
                            const status = statusOf(entry.id)!;
                            return (
                              <div key={entry.id} className="flex flex-col gap-1.5">
                                <InstalledBadges entry={entry} status={status} />
                                {status.updateAvailable && status.candidateVersion ? (
                                  <p className="text-xs text-muted-foreground">
                                    Nuova versione: {status.candidateVersion}
                                  </p>
                                ) : null}
                                <div className="flex flex-wrap gap-2">
                                  {status.updateAvailable ? (
                                    <Button
                                      size="sm"
                                      disabled={!isAdmin || applyBusy}
                                      onClick={() => startApply(entry.id, "upgrade")}
                                    >
                                      <RefreshCwIcon data-icon="inline-start" />
                                      Aggiorna
                                    </Button>
                                  ) : null}
                                  {entry.serviceName ? (
                                    <Button
                                      variant="outline"
                                      size="sm"
                                      disabled={!canRestart || restartingAppId !== null}
                                      onClick={() =>
                                        restartFetcher.submit(
                                          { intent: "restart", appId: entry.id },
                                          { method: "post" },
                                        )
                                      }
                                    >
                                      <RotateCcwIcon data-icon="inline-start" />
                                      {restartingAppId === entry.id ? "Riavvio…" : "Riavvia"}
                                    </Button>
                                  ) : null}
                                  <Button
                                    variant="outline"
                                    size="sm"
                                    className="text-destructive"
                                    disabled={!isAdmin || applyBusy}
                                    onClick={() => setRemoveTarget(entry)}
                                  >
                                    <Trash2Icon data-icon="inline-start" />
                                    Rimuovi
                                  </Button>
                                </div>
                              </div>
                            );
                          })
                        )}
                      </CardContent>
                      {installableEntries.length > 0 && !external ? (
                        <CardFooter>
                          <Button
                            size="sm"
                            disabled={!isAdmin || applyBusy}
                            onClick={() => {
                              const first = installableEntries[0];
                              if (!first) return;
                              // i webserver sono mono-versione: si installano al
                              // volo; PHP e database chiedono prima la versione
                              if (category === "webserver") {
                                startApply(first.id, "install");
                              } else {
                                setInstallTarget(family);
                                setInstallVersionId(first.id);
                              }
                            }}
                          >
                            <DownloadIcon data-icon="inline-start" />
                            {installedEntries.length > 0 ? "Installa altra versione" : "Installa"}
                          </Button>
                        </CardFooter>
                      ) : null}
                    </Card>
                  );
                })}
              </div>
            </section>
          );
        })
      )}

      <Dialog
        open={installTarget !== null}
        onOpenChange={(open) => {
          if (!open) {
            setInstallTarget(null);
            setInstallVersionId(null);
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Installa {installTarget?.name}</DialogTitle>
            <DialogDescription>
              Scegli la versione da installare, poi conferma per avviare l&apos;installazione.
            </DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-2" role="radiogroup">
            {installTarget?.entries.map((entry) => {
              const status = statusOf(entry.id);
              const available = status?.available ?? true;
              const alreadyInstalled = status?.installed ?? false;
              const selectable = available && !alreadyInstalled;
              const selected = installVersionId === entry.id;
              return (
                <button
                  key={entry.id}
                  type="button"
                  role="radio"
                  aria-checked={selected}
                  disabled={!selectable}
                  onClick={() => setInstallVersionId(entry.id)}
                  className={cn(
                    "rounded-lg border px-3 py-2 text-left text-sm transition-colors",
                    selected ? "border-primary bg-primary/5" : "hover:bg-muted",
                    !selectable && "cursor-not-allowed opacity-50 hover:bg-transparent",
                  )}
                >
                  <span className="font-medium">{entry.versionLabel ?? entry.name}</span>
                  <span className="block text-xs text-muted-foreground">
                    {alreadyInstalled
                      ? `già installata (${status?.installedVersion ?? ""})`
                      : !available
                        ? "non disponibile su questa piattaforma"
                        : status?.candidateVersion
                          ? `pacchetto ${status.candidateVersion}`
                          : "dal repository ufficiale"}
                  </span>
                </button>
              );
            })}
          </div>
          <DialogFooter>
            <Button
              variant="outline"
              onClick={() => {
                setInstallTarget(null);
                setInstallVersionId(null);
              }}
            >
              Annulla
            </Button>
            <Button
              disabled={!installVersionId || applyBusy}
              onClick={() => {
                if (installVersionId) {
                  startApply(installVersionId, "install");
                  setInstallTarget(null);
                  setInstallVersionId(null);
                }
              }}
            >
              <DownloadIcon data-icon="inline-start" />
              Installa
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={jobDialogOpen}
        onOpenChange={(open) => {
          setJobDialogOpen(open);
          if (!open) {
            setJob(null);
            revalidator.revalidate();
          }
        }}
      >
        <DialogContent className="sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle>
              {job ? ACTION_TITLES[job.action] : "Operazione"} — {jobCatalogEntry?.name ?? "…"}
            </DialogTitle>
            <DialogDescription>
              {!job || job.state === "running"
                ? "Operazione in corso: puoi chiudere questa finestra, il job continua sul server."
                : job.state === "success"
                  ? "Operazione completata."
                  : `Operazione fallita: ${job.error ?? "errore sconosciuto"}`}
            </DialogDescription>
          </DialogHeader>
          <pre
            ref={logRef}
            className="max-h-80 min-h-40 overflow-auto rounded-lg bg-muted p-3 font-mono text-xs whitespace-pre-wrap"
          >
            {job?.log || "In attesa dell'output…"}
          </pre>
          <DialogFooter>
            {job && job.state !== "running" ? (
              <Badge variant={job.state === "success" ? "secondary" : "destructive"}>
                {job.state === "success" ? "completato" : "errore"}
              </Badge>
            ) : null}
            <Button variant="outline" onClick={() => setJobDialogOpen(false)}>
              Chiudi
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <AlertDialog
        open={removeTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRemoveTarget(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Rimuovere {removeTarget?.name}?</AlertDialogTitle>
            <AlertDialogDescription>
              Il pacchetto verrà disinstallato dal sistema. I file di configurazione e i dati
              dei siti non vengono toccati, ma i servizi collegati smetteranno di funzionare.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                if (removeTarget) {
                  startApply(removeTarget.id, "remove");
                  setRemoveTarget(null);
                }
              }}
            >
              Rimuovi
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
