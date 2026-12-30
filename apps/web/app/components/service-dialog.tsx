import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { Link } from "react-router";
import { PlayIcon, RefreshCwIcon, RotateCcwIcon, SquareIcon, TriangleAlertIcon } from "lucide-react";
import { AppIcon } from "~/components/app-icon";
import { ServiceStatus } from "~/components/service-status";
import {
  StackConfigEditor,
  configDescription,
  useConfigEditors,
} from "~/components/stack-config-dialog";
import { PhpSessionsForm } from "~/components/php-sessions";
import { StackSettingsForm } from "~/components/stack-settings";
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
import { Button } from "~/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "~/components/ui/dialog";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "~/components/ui/tabs";
import { apiFetch } from "~/lib/api";
import { formatBytes, formatElapsed } from "~/lib/format";
import { post } from "~/lib/sites";
import {
  formatDate,
  reachability,
  supportNotice,
  type StackApp,
  type StackInstance,
} from "~/lib/stack";

/** StackStatusResult in @nyra/protocol. */
type Status = {
  service: string;
  autostart: boolean;
  restarts: number | null;
  tasks: number | null;
  program: string;
  config: string;
  data: string;
  logs: string;
  sites: string[];
};

type Action = "start" | "stop" | "restart";

const queryOf = (instance: StackInstance) =>
  new URLSearchParams({ app: instance.app, series: instance.series });

function Facts({ items }: { items: [string, ReactNode][] }) {
  return (
    <dl className="grid gap-x-6 gap-y-3 sm:grid-cols-2">
      {items.map(([label, value]) => (
        <div key={label} className="flex min-w-0 flex-col gap-0.5">
          <dt className="text-xs text-muted-foreground">{label}</dt>
          <dd className="text-sm break-words">{value}</dd>
        </div>
      ))}
    </dl>
  );
}

function Overview({
  app,
  instance,
  status,
  failure,
}: {
  app: StackApp;
  instance: StackInstance;
  status: Status | null;
  failure: string | null;
}) {
  const running = instance.serviceState === "active";
  const notice = supportNotice(instance);
  const facts: [string, ReactNode][] = [
    ["Stato", <ServiceStatus key="status" instance={instance} />],
    ["Attivo da", instance.startedAt ? formatElapsed(instance.startedAt) : "—"],
    ["Memoria usata", instance.memoryBytes !== null ? formatBytes(instance.memoryBytes) : "—"],
    ["Raggiungibile da", reachability(instance) ?? "Socket interno, solo dai siti"],
    [
      "Versione",
      instance.update ? (
        <>
          {instance.version} ·{" "}
          <Link to="/apps" className="text-primary underline-offset-4 hover:underline">
            aggiorna alla {instance.update}
          </Link>
        </>
      ) : (
        instance.version
      ),
    ],
    [
      "Supporto",
      notice ??
        (instance.supportEndsAt ? `fino al ${formatDate(instance.supportEndsAt)}` : "attivo"),
    ],
  ];
  if (status) {
    facts.push(
      ["Avvio insieme al server", status.autostart ? "Sì" : "No"],
      ["Riavvii imprevisti", status.restarts ?? "—"],
    );
    if (running) facts.push(["Processi e thread", status.tasks ?? "—"]);
    facts.push(["Servizio di sistema", <code key="unit" className="text-xs">{status.service}</code>]);
  }
  return (
    <div className="flex flex-col gap-6">
      <Facts items={facts} />
      {failure ? (
        <p role="alert" className="text-sm text-destructive">
          {failure}
        </p>
      ) : null}
      {status && app.category !== "database" ? (
        <section className="flex flex-col gap-2">
          <h3 className="text-sm font-medium">Siti che lo usano</h3>
          {status.sites.length > 0 ? (
            <ul className="flex flex-wrap gap-x-4 gap-y-1 text-sm">
              {status.sites.map((domain) => (
                <li key={domain}>
                  <Link
                    to={`/webserver/${encodeURIComponent(domain)}`}
                    className="text-primary underline-offset-4 hover:underline"
                  >
                    {domain}
                  </Link>
                </li>
              ))}
            </ul>
          ) : (
            <p className="text-sm text-muted-foreground">Nessuno.</p>
          )}
        </section>
      ) : null}
      {app.category === "database" ? (
        <Button variant="outline" size="sm" className="self-start" asChild>
          <Link to="/database">Gestisci database e utenti</Link>
        </Button>
      ) : null}
      {status ? (
        <section className="flex flex-col gap-2">
          <h3 className="text-sm font-medium">Cartelle</h3>
          <Facts
            items={[
              ["Programma", status.program],
              ["Configurazione", status.config],
              ["Dati", status.data],
              ["Log", status.logs],
            ].map(([label, path]) => [
              label!,
              <code key={label} className="text-xs break-all">
                {path}
              </code>,
            ])}
          />
        </section>
      ) : null}
    </div>
  );
}

const LOG_SOURCES = [
  { value: "error", label: "Errori" },
  { value: "service", label: "Avvii e arresti" },
];

function Logs({ instance }: { instance: StackInstance }) {
  const { app, series } = instance;
  const [source, setSource] = useState("error");
  const [logs, setLogs] = useState<string | null>(null);

  const load = useCallback(
    async (signal?: AbortSignal) => {
      const query = new URLSearchParams({ app, series, source, tail: "500" });
      let text: string;
      try {
        const response = await apiFetch(`/api/stack/logs?${query.toString()}`);
        const body = (await response.json()) as { logs?: string; error?: string };
        text = response.ok
          ? body.logs || "Nessuna riga."
          : `errore: ${body.error ?? response.status}`;
      } catch {
        text = "errore di rete durante la lettura dei log";
      }
      if (!signal?.aborted) setLogs(text);
    },
    [app, series, source],
  );
  useEffect(() => {
    const controller = new AbortController();
    setLogs(null);
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);
  // le righe che interessano sono le ultime
  const output = useRef<HTMLPreElement>(null);
  useEffect(() => {
    if (output.current) output.current.scrollTop = output.current.scrollHeight;
  }, [logs]);

  return (
    <>
      <div className="flex flex-wrap items-center gap-2">
        {LOG_SOURCES.map((item) => (
          <Button
            key={item.value}
            size="sm"
            variant={source === item.value ? "secondary" : "ghost"}
            aria-pressed={source === item.value}
            onClick={() => setSource(item.value)}
          >
            {item.label}
          </Button>
        ))}
        <span className="text-xs text-muted-foreground">Ultime 500 righe</span>
        <Button variant="outline" size="sm" className="ml-auto" onClick={() => void load()}>
          <RefreshCwIcon data-icon="inline-start" />
          Aggiorna
        </Button>
      </div>
      <pre
        ref={output}
        tabIndex={0}
        aria-label="Log"
        className="min-h-0 flex-1 overflow-auto rounded-lg bg-muted p-3 font-mono text-xs whitespace-pre-wrap break-all"
      >
        {logs ?? "Caricamento…"}
      </pre>
    </>
  );
}

/** Tutto su un servizio: stato, comandi, configurazione e log. */
export function ServiceDialog({
  app,
  instance,
  isAdmin,
  canOperate,
  initialTab = "overview",
  initialSettings,
  onChanged,
  onClose,
}: {
  app: StackApp;
  /** sempre aggiornata da chi apre la finestra */
  instance: StackInstance;
  isAdmin: boolean;
  canOperate: boolean;
  initialTab?: "overview" | "settings";
  /** impostazioni già scelte, da controllare e salvare */
  initialSettings?: Record<string, string>;
  onChanged: () => Promise<void>;
  onClose: () => void;
}) {
  const [tab, setTab] = useState<string>(initialTab);
  // una volta aperti restano montati, per non perdere le modifiche cambiando scheda
  const [visited, setVisited] = useState<string[]>([initialTab]);
  const editor = useConfigEditors();
  const [status, setStatus] = useState<Status | null>(null);
  const [statusFailure, setStatusFailure] = useState<string | null>(null);
  const [running, setRunning] = useState<Action | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [confirmStop, setConfirmStop] = useState(false);

  const query = queryOf(instance).toString();
  const loadStatus = useCallback(async () => {
    try {
      const response = await apiFetch(`/api/stack/status?${query}`);
      const body = (await response.json().catch(() => null)) as (Status & { error?: string }) | null;
      if (!response.ok || !body) {
        setStatusFailure(body?.error ?? `lettura non riuscita (HTTP ${response.status})`);
        return;
      }
      setStatus(body);
      setStatusFailure(null);
    } catch {
      setStatusFailure("server non raggiungibile");
    }
  }, [query]);
  // startedAt e serviceState cambiano a ogni avvio o arresto
  useEffect(() => void loadStatus(), [loadStatus, instance.serviceState, instance.startedAt]);

  const act = async (action: Action) => {
    setRunning(action);
    setActionError(null);
    const { error } = await post("/api/stack/service", {
      app: instance.app,
      series: instance.series,
      action,
    });
    if (error) setActionError(error);
    await onChanged();
    setRunning(null);
  };

  const close = () => {
    if (editor.busy) return;
    if (editor.dirty && !window.confirm("Chiudere senza salvare le modifiche?")) return;
    onClose();
  };

  const stopped = instance.serviceState === "inactive" || instance.serviceState === "failed";
  const locked = !canOperate || running !== null || editor.busy;

  return (
    <Dialog open onOpenChange={(open) => !open && close()}>
      <DialogContent
        className="flex h-[85vh] flex-col sm:max-w-4xl"
        // nell'editor Esc chiude prima i suoi pannelli, come la ricerca
        onEscapeKeyDown={(event) => tab === "config" && event.preventDefault()}
      >
        <DialogHeader className="flex-row flex-wrap items-center gap-3 pr-8">
          <AppIcon app={app.id} />
          <div className="flex min-w-0 flex-1 basis-48 flex-col gap-1">
            <DialogTitle className="flex flex-wrap items-center gap-x-3 gap-y-1">
              {instance.name}
              <ServiceStatus instance={instance} />
            </DialogTitle>
            <DialogDescription className="max-sm:sr-only">{app.description}</DialogDescription>
          </div>
          <div className="flex gap-2">
            {stopped ? (
              <Button size="sm" disabled={locked} onClick={() => void act("start")}>
                <PlayIcon data-icon="inline-start" />
                {running ? "Avvio…" : "Avvia"}
              </Button>
            ) : (
              <>
                <Button
                  variant="outline"
                  size="sm"
                  disabled={locked}
                  onClick={() => void act("restart")}
                >
                  <RotateCcwIcon data-icon="inline-start" />
                  {running === "restart" ? "Riavvio…" : "Riavvia"}
                </Button>
                <Button
                  variant="outline"
                  size="sm"
                  disabled={locked}
                  onClick={() => setConfirmStop(true)}
                >
                  <SquareIcon data-icon="inline-start" />
                  {running === "stop" ? "Arresto…" : "Ferma"}
                </Button>
              </>
            )}
          </div>
        </DialogHeader>
        {instance.problem || actionError ? (
          <div
            role="alert"
            className="flex shrink-0 items-start gap-2 rounded-lg bg-destructive/10 p-3 text-sm text-destructive"
          >
            <TriangleAlertIcon className="mt-0.5 size-4 shrink-0" />
            <div className="flex min-w-0 flex-col gap-1">
              {instance.problem ? <p>{instance.problem}.</p> : null}
              {actionError ? (
                <p className="max-h-24 overflow-auto break-words">{actionError}</p>
              ) : null}
              {canOperate && tab !== "logs" ? (
                <button
                  type="button"
                  className="cursor-pointer self-start underline underline-offset-4"
                  onClick={() => setTab("logs")}
                >
                  Guarda i log
                </button>
              ) : null}
            </div>
          </div>
        ) : null}
        <Tabs
          value={tab}
          onValueChange={(value) => {
            setTab(value);
            setVisited((current) => (current.includes(value) ? current : [...current, value]));
          }}
          className="min-h-0 flex-1 gap-4"
        >
          <TabsList>
            <TabsTrigger value="overview">Panoramica</TabsTrigger>
            <TabsTrigger value="settings">Impostazioni{editor.settings.dirty ? " •" : ""}</TabsTrigger>
            {app.category === "php" ? (
              <TabsTrigger value="sessions">Sessioni{editor.sessions.dirty ? " •" : ""}</TabsTrigger>
            ) : null}
            {isAdmin ? (
              <TabsTrigger value="config">File{editor.files.dirty ? " •" : ""}</TabsTrigger>
            ) : null}
            {canOperate ? <TabsTrigger value="logs">Log</TabsTrigger> : null}
          </TabsList>
          <TabsContent value="overview" className="min-h-0 overflow-y-auto">
            <Overview app={app} instance={instance} status={status} failure={statusFailure} />
          </TabsContent>
          {visited.includes("settings") ? (
            <TabsContent
              value="settings"
              forceMount
              className="flex min-h-0 flex-col gap-4 data-[state=inactive]:hidden"
            >
              <p className="text-sm text-muted-foreground">{configDescription(app, instance)}</p>
              <StackSettingsForm
                key={editor.revisions.settings}
                app={app}
                instance={instance}
                isAdmin={isAdmin}
                initial={editor.revisions.settings === 0 ? initialSettings : undefined}
                onStateChange={editor.setSettings}
                onSaved={() => {
                  editor.settingsSaved();
                  void onChanged();
                }}
              />
            </TabsContent>
          ) : null}
          {app.category === "php" && visited.includes("sessions") ? (
            <TabsContent
              value="sessions"
              forceMount
              className="flex min-h-0 flex-col gap-4 data-[state=inactive]:hidden"
            >
              <PhpSessionsForm
                instance={instance}
                isAdmin={isAdmin}
                onStateChange={editor.setSessions}
                onSaved={() => void onChanged()}
              />
            </TabsContent>
          ) : null}
          {isAdmin && visited.includes("config") ? (
            <TabsContent
              value="config"
              forceMount
              className="flex min-h-0 flex-col gap-4 data-[state=inactive]:hidden"
            >
              <p className="text-sm text-muted-foreground">{configDescription(app, instance)}</p>
              <StackConfigEditor
                key={editor.revisions.files}
                instance={instance}
                onStateChange={editor.setFiles}
                onSaved={() => {
                  editor.filesSaved();
                  void onChanged();
                }}
              />
            </TabsContent>
          ) : null}
          {canOperate ? (
            <TabsContent value="logs" className="flex min-h-0 flex-col gap-3">
              <Logs instance={instance} />
            </TabsContent>
          ) : null}
        </Tabs>
        <AlertDialog open={confirmStop} onOpenChange={setConfirmStop}>
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>Fermare {instance.name}?</AlertDialogTitle>
              <AlertDialogDescription>
                {app.category === "database"
                  ? "I siti che usano i suoi database smetteranno di funzionare finché non lo riavvii."
                  : !status
                    ? "I siti che lo usano non saranno raggiungibili finché non lo riavvii."
                    : status.sites.length > 0
                      ? `Non saranno raggiungibili finché non lo riavvii: ${status.sites.join(", ")}.`
                      : "Nessun sito lo sta usando."}
                {status?.autostart ? " Riparte comunque se si riavvia il server." : ""}
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>Annulla</AlertDialogCancel>
              <AlertDialogAction variant="destructive" onClick={() => void act("stop")}>
                Ferma
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      </DialogContent>
    </Dialog>
  );
}
