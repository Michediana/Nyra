import { useCallback, useEffect, useState } from "react";
import { useRevalidator } from "react-router";
import {
  DownloadIcon,
  PlayIcon,
  PuzzleIcon,
  RefreshCwIcon,
  RotateCcwIcon,
  SettingsIcon,
  SquareIcon,
  Trash2Icon,
} from "lucide-react";
import { AppIcon } from "~/components/app-icon";
import { JobLogDialog } from "~/components/job-log-dialog";
import { PhpExtensionsDialog } from "~/components/php-extensions-dialog";
import { StackConfigDialog } from "~/components/stack-config-dialog";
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
import { Checkbox } from "~/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "~/components/ui/dialog";
import { Label } from "~/components/ui/label";
import { apiFetch } from "~/lib/api";
import {
  formatDate,
  reachability,
  supportNotice,
  type StackApp,
  type StackInstance,
  type StackSupport,
} from "~/lib/stack";
import { cn } from "~/lib/utils";

type StackVersion = {
  version: string;
  series: string;
  support: StackSupport;
  supportEndsAt: string | null;
  releasedAt: string | null;
  prerelease: boolean;
};

function compareVersions(a: string, b: string): number {
  const left = a.split(".").map(Number);
  const right = b.split(".").map(Number);
  for (let i = 0; i < Math.max(left.length, right.length); i++) {
    const difference = (left[i] ?? 0) - (right[i] ?? 0);
    if (difference !== 0) return difference;
  }
  return 0;
}

/** La stabile più recente di ogni serie supportata: la scelta consigliata. */
function recommended(versions: StackVersion[]): StackVersion[] {
  const seen = new Set<string>();
  return versions.filter((item) => {
    if (item.prerelease || item.support === "eol" || seen.has(item.series)) return false;
    seen.add(item.series);
    return true;
  });
}

const SUPPORT_LABELS = { lts: "LTS", stable: "stabile", rolling: "supporto breve" };

function SupportBadge({ version }: { version: StackVersion }) {
  if (version.prerelease) return <Badge variant="destructive">versione di prova</Badge>;
  if (version.support === "eol") return <Badge variant="destructive">fuori supporto</Badge>;
  return <Badge variant="outline">{SUPPORT_LABELS[version.support]}</Badge>;
}

function StateBadge({ instance }: { instance: StackInstance }) {
  if (!instance.installed) {
    return (
      <Badge variant="outline">
        {instance.app === "node"
          ? "rimosso, pacchetti globali conservati"
          : "rimosso, dati e configurazione conservati"}
      </Badge>
    );
  }
  switch (instance.serviceState) {
    case "active":
      return (
        <Badge variant="secondary" className="text-emerald-600 dark:text-emerald-400">
          servizio attivo
        </Badge>
      );
    case "failed":
      return <Badge variant="destructive">servizio in errore</Badge>;
    case "inactive":
      return <Badge variant="outline">servizio fermo</Badge>;
    default:
      return null;
  }
}

/** Un'app installata sotto /nyra: più serie possono convivere, tranne per i
 * web server. */
export function StackAppCard({
  app,
  instances,
  isAdmin,
  canOperate,
}: {
  app: StackApp;
  instances: StackInstance[];
  isAdmin: boolean;
  canOperate: boolean;
}) {
  const revalidator = useRevalidator();
  const [versions, setVersions] = useState<StackVersion[] | null>(null);
  const [versionsError, setVersionsError] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [job, setJob] = useState<{ id: string; title: string } | null>(null);
  const [jobOpen, setJobOpen] = useState(false);
  const [installOpen, setInstallOpen] = useState(false);
  const [showAll, setShowAll] = useState(false);
  const [selected, setSelected] = useState<string | null>(null);
  const [configTarget, setConfigTarget] = useState<StackInstance | null>(null);
  const [extensionsTarget, setExtensionsTarget] = useState<StackInstance | null>(null);
  const [removeTarget, setRemoveTarget] = useState<StackInstance | null>(null);
  const [upgradeTarget, setUpgradeTarget] = useState<StackInstance | null>(null);
  const [copyData, setCopyData] = useState(true);
  const [deleteData, setDeleteData] = useState(false);

  const loadVersions = useCallback(async () => {
    setVersionsError(null);
    try {
      const response = await apiFetch(`/api/stack/versions?app=${encodeURIComponent(app.id)}`);
      const body = (await response.json().catch(() => null)) as
        | { versions?: StackVersion[]; error?: string }
        | null;
      if (!response.ok || !body?.versions) {
        setVersionsError(body?.error ?? `impossibile leggere le versioni (HTTP ${response.status})`);
        return;
      }
      setVersions(body.versions);
    } catch {
      setVersionsError("impossibile leggere le versioni: server non raggiungibile");
    }
  }, [app.id]);

  useEffect(() => {
    void loadVersions();
  }, [loadVersions]);

  /** Invia un'operazione; quelle lunghe aprono il log del job. */
  const send = async (operation: string, payload: object, title?: string) => {
    setBusy(true);
    setError(null);
    try {
      const response = await apiFetch(`/api/stack/${operation}`, {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ app: app.id, ...payload }),
      });
      const body = (await response.json().catch(() => null)) as
        | { jobId?: string; error?: string }
        | null;
      if (!response.ok) {
        setError(body?.error ?? `operazione fallita (HTTP ${response.status})`);
        return;
      }
      if (body?.jobId && title) {
        setJob({ id: body.jobId, title });
        setJobOpen(true);
      } else {
        await revalidator.revalidate();
      }
    } catch {
      setError("server non raggiungibile");
    } finally {
      setBusy(false);
    }
  };

  const upgrade = (version: string, options: object = {}) =>
    send("upgrade", { version, ...options }, `Aggiornamento — ${app.name} ${version}`);

  const refresh = useCallback(() => void revalidator.revalidate(), [revalidator]);

  const instanceOf = (series: string) =>
    instances.find((item) => app.single || item.series === series);
  /** Motivo per cui una versione non si può installare, null se si può. */
  const blocked = (item: StackVersion) => {
    const existing = instanceOf(item.series);
    if (existing?.installed) return `già installata la ${existing.version}`;
    if (app.category === "database" && existing && compareVersions(item.version, existing.version) < 0) {
      return `i dati conservati sono della ${existing.version}`;
    }
    return null;
  };

  const openInstall = (series?: string) => {
    const choices = recommended(versions ?? []);
    const available = choices.filter((item) => !blocked(item));
    const first = series
      ? versions?.find((item) => item.series === series && !item.prerelease)
      : (available.find((item) => item.support === "lts") ??
        available.find((item) => item.support === "stable") ??
        available[0]);
    setShowAll(first !== undefined && !choices.includes(first));
    setSelected(first?.version ?? null);
    setInstallOpen(true);
  };

  const listed = versions ? (showAll ? versions : recommended(versions)) : [];

  return (
    <Card className="flex flex-col">
      <CardHeader className="flex items-start gap-3">
        <AppIcon app={app.id} />
        <div className="flex min-w-0 flex-col gap-1">
          <CardTitle>{app.name}</CardTitle>
          <CardDescription>{app.description}</CardDescription>
        </div>
      </CardHeader>
      <CardContent className="flex flex-1 flex-col gap-4">
        {error ? <p className="text-sm text-destructive">{error}</p> : null}
        {instances.length === 0 ? (
          <Badge variant="outline" className="self-start">
            Non installato
          </Badge>
        ) : (
          instances.map((instance) => {
            const { update } = instance;
            const notice = supportNotice(instance);
            const running = instance.serviceState === "active";
            return (
              <div key={instance.id} className="flex flex-col gap-1.5">
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="text-sm font-medium">{instance.name}</span>
                  <Badge variant="secondary">{instance.version}</Badge>
                  <StateBadge instance={instance} />
                </div>
                {instance.installed ? (
                  <p className="text-xs text-muted-foreground">
                    {[reachability(instance), update ? `nuova versione: ${update}` : null]
                      .filter(Boolean)
                      .join(" · ")}
                  </p>
                ) : null}
                {instance.extensions.length > 0 ? (
                  <p className="text-xs text-muted-foreground">
                    Estensioni aggiunte: {instance.extensions.join(", ")}
                  </p>
                ) : null}
                {notice ? (
                  <p
                    className={cn(
                      "text-xs",
                      instance.support === "eol"
                        ? "text-destructive"
                        : "text-amber-700 dark:text-amber-400",
                    )}
                  >
                    Serie {instance.series}: {notice}
                  </p>
                ) : null}
                <div className="flex flex-wrap gap-2">
                  {update ? (
                    <Button
                      size="sm"
                      disabled={!isAdmin || busy}
                      onClick={() => {
                        if (app.category !== "database") {
                          void upgrade(update);
                          return;
                        }
                        setCopyData(true);
                        setUpgradeTarget(instance);
                      }}
                    >
                      <RefreshCwIcon data-icon="inline-start" />
                      Aggiorna
                    </Button>
                  ) : null}
                  {instance.installed && instance.serviceState === null ? null : instance.installed ? (
                    <>
                      <Button
                        variant="outline"
                        size="sm"
                        disabled={!canOperate || busy}
                        onClick={() =>
                          send("service", {
                            series: instance.series,
                            action: running ? "restart" : "start",
                          })
                        }
                      >
                        {running ? (
                          <RotateCcwIcon data-icon="inline-start" />
                        ) : (
                          <PlayIcon data-icon="inline-start" />
                        )}
                        {running ? "Riavvia" : "Avvia"}
                      </Button>
                      {running ? (
                        <Button
                          variant="outline"
                          size="sm"
                          disabled={!canOperate || busy}
                          onClick={() => send("service", { series: instance.series, action: "stop" })}
                        >
                          <SquareIcon data-icon="inline-start" />
                          Ferma
                        </Button>
                      ) : null}
                    </>
                  ) : (
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={!isAdmin || busy || !versions}
                      onClick={() => openInstall(instance.series)}
                    >
                      <DownloadIcon data-icon="inline-start" />
                      Reinstalla
                    </Button>
                  )}
                  {instance.installed && app.category === "php" ? (
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={busy}
                      onClick={() => setExtensionsTarget(instance)}
                    >
                      <PuzzleIcon data-icon="inline-start" />
                      Estensioni
                    </Button>
                  ) : null}
                  {instance.installed && app.category !== "runtime" ? (
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={!isAdmin || busy}
                      onClick={() => setConfigTarget(instance)}
                    >
                      <SettingsIcon data-icon="inline-start" />
                      Configurazione
                    </Button>
                  ) : null}
                  <Button
                    variant="outline"
                    size="sm"
                    className="text-destructive"
                    disabled={!isAdmin || busy}
                    onClick={() => {
                      // se il programma non c'è più, restano solo i dati da eliminare
                      setDeleteData(!instance.installed);
                      setRemoveTarget(instance);
                    }}
                  >
                    <Trash2Icon data-icon="inline-start" />
                    {instance.installed ? "Rimuovi" : "Elimina i dati"}
                  </Button>
                </div>
              </div>
            );
          })
        )}
      </CardContent>
      {/* con una sola versione, da installata non resta altro da offrire */}
      {versionsError || !app.single || instances.length === 0 ? (
        <CardFooter className="flex flex-col items-start gap-2">
          {versionsError ? (
            <>
              <p className="text-sm text-destructive">{versionsError}</p>
              <Button variant="outline" size="sm" onClick={() => void loadVersions()}>
                <RefreshCwIcon data-icon="inline-start" />
                Riprova
              </Button>
            </>
          ) : (
            <Button size="sm" disabled={!isAdmin || busy || !versions} onClick={() => openInstall()}>
              <DownloadIcon data-icon="inline-start" />
              {!versions
                ? "Leggo le versioni…"
                : instances.length > 0
                  ? "Installa altra versione"
                  : "Installa"}
            </Button>
          )}
        </CardFooter>
      ) : null}

      {configTarget ? (
        <StackConfigDialog
          app={app}
          instance={configTarget}
          onClose={() => {
            setConfigTarget(null);
            refresh();
          }}
        />
      ) : null}

      {extensionsTarget ? (
        <PhpExtensionsDialog
          app={app.id}
          series={extensionsTarget.series}
          name={extensionsTarget.name}
          isAdmin={isAdmin}
          onChanged={refresh}
          onClose={() => setExtensionsTarget(null)}
        />
      ) : null}

      <Dialog open={installOpen} onOpenChange={setInstallOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Installa {app.name}</DialogTitle>
            <DialogDescription>
              Versioni pubblicate per questo sistema.{" "}
              {app.single
                ? "Se ne può installare una alla volta."
                : app.category === "database"
                  ? "Serie diverse possono funzionare insieme, ognuna con i propri dati e la propria porta."
                  : app.category === "runtime"
                    ? "Serie diverse possono stare insieme: ogni app usa la sua."
                    : "Serie diverse possono funzionare insieme: ogni sito sceglie la sua."}
            </DialogDescription>
          </DialogHeader>
          <div className="flex max-h-80 flex-col gap-2 overflow-y-auto" role="radiogroup">
            {listed.length === 0 ? (
              <p className="text-sm text-muted-foreground">
                {versions?.length === 0
                  ? "Nessuna versione pubblicata per questo sistema."
                  : "Nessuna versione consigliata: mostra tutte le versioni."}
              </p>
            ) : null}
            {listed.map((item) => {
              const reason = blocked(item);
              return (
                <button
                  key={item.version}
                  type="button"
                  role="radio"
                  aria-checked={selected === item.version}
                  disabled={reason !== null}
                  onClick={() => setSelected(item.version)}
                  className={cn(
                    "shrink-0 rounded-lg border px-3 py-2 text-left text-sm transition-colors",
                    selected === item.version ? "border-primary bg-primary/5" : "hover:bg-muted",
                    reason && "cursor-not-allowed opacity-50 hover:bg-transparent",
                  )}
                >
                  <span className="flex flex-wrap items-center gap-2 font-medium">
                    {item.version}
                    <SupportBadge version={item} />
                  </span>
                  <span className="block text-xs text-muted-foreground">
                    {reason ??
                      [
                        item.releasedAt ? `pubblicata il ${formatDate(item.releasedAt)}` : null,
                        item.supportEndsAt ? `supporto fino al ${formatDate(item.supportEndsAt)}` : null,
                      ]
                        .filter(Boolean)
                        .join(" · ")}
                  </span>
                </button>
              );
            })}
          </div>
          <Label className="font-normal">
            <Checkbox checked={showAll} onCheckedChange={(value) => setShowAll(value === true)} />
            Mostra tutte le versioni, anche fuori supporto e di prova
          </Label>
          <DialogFooter>
            <Button variant="outline" onClick={() => setInstallOpen(false)}>
              Annulla
            </Button>
            <Button
              disabled={busy || !listed.some((item) => item.version === selected && !blocked(item))}
              onClick={() => {
                setInstallOpen(false);
                void send(
                  "install",
                  { version: selected },
                  `Installazione — ${app.name} ${selected ?? ""}`,
                );
              }}
            >
              <DownloadIcon data-icon="inline-start" />
              Installa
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
            <AlertDialogTitle>
              {removeTarget?.installed
                ? `Rimuovere ${removeTarget.name}?`
                : `Eliminare i dati di ${removeTarget?.name ?? ""}?`}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {app.category === "runtime"
                ? removeTarget?.installed
                  ? "Le app che usano questa versione non potranno più ripartire. I pacchetti globali di npm restano sul server e si ritrovano reinstallando la stessa serie."
                  : "I pacchetti globali di npm verranno eliminati. Non si può annullare."
                : removeTarget?.installed
                  ? "Il servizio verrà fermato e il programma rimosso. Dati e configurazione restano sul server e si ritrovano reinstallando la stessa app."
                  : `${app.category === "database" ? "Tutti i database, la" : "La"} configurazione e i log verranno eliminati. Non si può annullare.`}
            </AlertDialogDescription>
          </AlertDialogHeader>
          {removeTarget?.installed ? (
            <Label className="font-normal">
              <Checkbox
                checked={deleteData}
                onCheckedChange={(value) => setDeleteData(value === true)}
              />
              {app.category === "database"
                ? "Elimina anche tutti i database, senza possibilità di recupero"
                : app.category === "runtime"
                  ? "Elimina anche i pacchetti globali di npm, senza possibilità di recupero"
                  : "Elimina anche configurazione e log, senza possibilità di recupero"}
            </Label>
          ) : null}
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                if (!removeTarget) return;
                void send(
                  "remove",
                  { series: removeTarget.series, deleteData },
                  `Rimozione — ${removeTarget.name}`,
                );
                setRemoveTarget(null);
              }}
            >
              {deleteData ? "Elimina tutto" : "Rimuovi"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog
        open={upgradeTarget !== null}
        onOpenChange={(open) => {
          if (!open) setUpgradeTarget(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              Aggiornare {upgradeTarget?.name} alla {upgradeTarget?.update}?
            </AlertDialogTitle>
            <AlertDialogDescription>
              Il database si ferma per il tempo dell&apos;aggiornamento e della copia dei dati. La
              copia serve solo a tornare indietro se l&apos;aggiornamento fallisce: poi viene
              eliminata. Per conservarne una usa la pagina Backup.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <Label className="font-normal">
            <Checkbox checked={copyData} onCheckedChange={(value) => setCopyData(value === true)} />
            Copia i dati prima di aggiornare (consigliato)
          </Label>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                if (upgradeTarget?.update) void upgrade(upgradeTarget.update, { copyData });
                setUpgradeTarget(null);
              }}
            >
              Aggiorna
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <JobLogDialog
        open={jobOpen}
        onOpenChange={setJobOpen}
        jobId={job?.id ?? null}
        title={job?.title ?? ""}
        pollPath="/api/stack/job"
        onSettled={refresh}
      />
    </Card>
  );
}
