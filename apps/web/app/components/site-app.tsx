import { useCallback, useEffect, useState } from "react";
import {
  EyeIcon,
  EyeOffIcon,
  FileInputIcon,
  HammerIcon,
  PlayIcon,
  PlusIcon,
  RotateCwIcon,
  SquareIcon,
  XIcon,
} from "lucide-react";
import { JobLogDialog } from "~/components/job-log-dialog";
import { SiteLogs } from "~/components/site-logs";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "~/components/ui/card";
import { Checkbox } from "~/components/ui/checkbox";
import { Input } from "~/components/ui/input";
import { Label } from "~/components/ui/label";
import { Skeleton } from "~/components/ui/skeleton";
import { Switch } from "~/components/ui/switch";
import { Textarea } from "~/components/ui/textarea";
import { apiFetch } from "~/lib/api";
import { parseEnv, variableProblem, type AppVariable } from "~/lib/env";
import { formatBytes, formatElapsed } from "~/lib/format";
import { post, type PostResult, type Site, type SiteAppState } from "~/lib/sites";
import { cn } from "~/lib/utils";

/** SiteAppStatusResult e SiteAppReadResult in @nyra/protocol. */
type Project = {
  framework: string | null;
  manager: string;
  start: string | null;
  install: string;
  build: string | null;
  installed: boolean;
  engine: string | null;
};
type Status = {
  state: SiteAppState;
  stopped: boolean;
  memoryBytes: number | null;
  memoryMb: number | null;
  startedAt: string | null;
  restarts: number;
  failure: string | null;
  restarting: boolean;
  lastRestart: { at: string; error: string | null; warning: string | null } | null;
  project: Project | null;
};
type Settings = {
  simpleRestart: boolean;
  memoryMb: number | null;
  env: AppVariable[];
  reserved: string[];
};

async function read<T>(path: string, domain: string): Promise<{ data: T | null; error: string | null }> {
  try {
    const response = await apiFetch(`${path}?${new URLSearchParams({ domain }).toString()}`);
    const body = (await response.json().catch(() => null)) as (T & { error?: string }) | null;
    if (response.ok && body) return { data: body, error: null };
    return { data: null, error: body?.error ?? `HTTP ${response.status}` };
  } catch {
    return { data: null, error: "server non raggiungibile" };
  }
}

function Outcome({ result }: { result: PostResult | null }) {
  if (result?.error) {
    return (
      <p role="alert" className="text-sm break-words whitespace-pre-wrap text-destructive">
        {result.error}
      </p>
    );
  }
  return result?.warning ? (
    <p role="status" className="text-sm break-words whitespace-pre-wrap text-amber-700 dark:text-amber-400">
      {result.warning}
    </p>
  ) : null;
}

const STATES: Record<SiteAppState, string> = {
  active: "accesa",
  inactive: "ferma",
  failed: "in errore",
  unknown: "sconosciuto",
};

function Fact({ label, value, hint }: { label: string; value: string; hint?: string }) {
  return (
    <div className="flex flex-col gap-0.5">
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className="text-sm font-medium tabular-nums">{value}</dd>
      {hint ? <dd className="text-xs text-muted-foreground">{hint}</dd> : null}
    </div>
  );
}

function StatusCard({
  site,
  status,
  canOperate,
  onChanged,
}: {
  site: Site;
  status: Status;
  canOperate: boolean;
  onChanged: () => Promise<void>;
}) {
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<PostResult | null>(null);
  const run = async (action: string, payload: object) => {
    setBusy(true);
    setResult(null);
    const next = await post(`/api/sites/${action}`, { domain: site.domain, ...payload });
    await onChanged();
    setResult(next);
    setBusy(false);
  };
  const last = status.lastRestart;
  const problem = last && !status.restarting && !busy ? (last.error ?? last.warning) : null;

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex flex-wrap items-center gap-2">
          App
          <Badge variant={status.state === "failed" ? "destructive" : status.state === "active" ? "secondary" : "outline"}>
            {STATES[status.state]}
          </Badge>
          {status.restarting ? <Badge variant="outline">riavvio in corso…</Badge> : null}
        </CardTitle>
        <CardDescription>
          {!site.enabled
            ? "Il sito è sospeso: riattivalo per avviare l'app."
            : status.stopped
              ? "L'hai fermata tu: i visitatori ricevono un errore finché non la riavvii."
              : "Se si ferma riparte da sola, anche dopo un riavvio del server."}
        </CardDescription>
        <CardAction className="flex flex-wrap justify-end gap-2">
          {status.stopped ? (
            <Button
              size="sm"
              disabled={!canOperate || busy || !site.enabled}
              onClick={() => void run("app/power", { running: true })}
            >
              <PlayIcon data-icon="inline-start" />
              Avvia
            </Button>
          ) : (
            <>
              <Button
                variant="outline"
                size="sm"
                disabled={!canOperate || busy || !site.enabled}
                onClick={() => void run("restart", {})}
              >
                <RotateCwIcon data-icon="inline-start" className={cn(busy && "animate-spin")} />
                Riavvia
              </Button>
              <Button
                variant="outline"
                size="sm"
                disabled={!canOperate || busy || !site.enabled}
                onClick={() => void run("app/power", { running: false })}
              >
                <SquareIcon data-icon="inline-start" />
                Ferma
              </Button>
            </>
          )}
        </CardAction>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <dl className="grid grid-cols-2 gap-4 sm:grid-cols-4">
          <Fact
            label="RAM"
            value={status.memoryBytes === null ? "—" : formatBytes(status.memoryBytes)}
            hint={status.memoryMb === null ? "senza limite" : `limite ${formatBytes(status.memoryMb * 1024 * 1024)}`}
          />
          <Fact label="Accesa da" value={status.startedAt ? formatElapsed(status.startedAt) : "—"} />
          <Fact label="Ripartita da sola" value={status.restarts === 1 ? "1 volta" : `${status.restarts} volte`} />
          <Fact label="Porta" value={String(site.proxyPort ?? "—")} hint="può cambiare a ogni riavvio" />
        </dl>
        {status.failure ? (
          <p role="alert" className="text-sm text-destructive">
            {status.failure}
          </p>
        ) : null}
        {result?.error || result?.warning ? (
          <Outcome result={result} />
        ) : problem ? (
          <div
            className={cn(
              "flex flex-col gap-1 rounded-lg border px-4 py-3 text-sm",
              last?.error
                ? "border-destructive/50 bg-destructive/10 text-destructive"
                : "border-amber-500/50 bg-amber-500/10 text-amber-700 dark:text-amber-400",
            )}
          >
            <span className="font-medium">
              Ultimo riavvio, {new Date(last?.at ?? "").toLocaleString("it-IT", { dateStyle: "short", timeStyle: "short" })}
            </span>
            <span className="break-words whitespace-pre-wrap">{problem}</span>
          </div>
        ) : null}
      </CardContent>
    </Card>
  );
}

function ProjectCard({
  site,
  project,
  isAdmin,
  onChanged,
}: {
  site: Site;
  project: Project | null;
  isAdmin: boolean;
  onChanged: () => Promise<void>;
}) {
  const [install, setInstall] = useState(true);
  const [build, setBuild] = useState(true);
  // finché non si scrive nel campo segue il package.json, che può arrivare dopo
  const [typed, setTyped] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [jobId, setJobId] = useState<string | null>(null);
  const [open, setOpen] = useState(false);
  const current = site.startCommand ?? "";
  const command = typed ?? project?.start ?? current;

  const prepare = async () => {
    setBusy(true);
    const started = await post("/api/sites/app/prepare", {
      domain: site.domain,
      install,
      build: build && project?.build !== null,
      startCommand: command.trim() === current ? null : command.trim(),
    });
    setError(started.error);
    if (started.jobId) {
      setJobId(started.jobId);
      setOpen(true);
    }
    setBusy(false);
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle>Prepara e avvia</CardTitle>
        <CardDescription>
          {project ? (
            <>
              {project.framework
                ? `Nel package.json Nyra ha riconosciuto ${project.framework}.`
                : "Nyra ha letto il package.json."}{" "}
              Intanto il sito resta online: la versione nuova prende il posto di quella accesa solo
              quando risponde.
            </>
          ) : (
            "Carica i file del progetto nella cartella del sito, dal file manager o da Git: quando c'è un package.json Nyra propone i comandi da usare."
          )}
        </CardDescription>
      </CardHeader>
      {project ? (
        <form
          className="contents"
          onSubmit={(event) => {
            event.preventDefault();
            void prepare();
          }}
        >
          <CardContent>
            <fieldset disabled={!isAdmin || busy} className="flex min-w-0 flex-col gap-4">
              <Label className="items-start font-normal">
                <Checkbox checked={install} onCheckedChange={(value) => setInstall(value === true)} />
                <span className="flex min-w-0 flex-col gap-1">
                  Installa le dipendenze{project.installed ? "" : " (mancano)"}
                  <code className="text-xs break-all text-muted-foreground">{project.install}</code>
                </span>
              </Label>
              {project.build ? (
                <Label className="items-start font-normal">
                  <Checkbox checked={build} onCheckedChange={(value) => setBuild(value === true)} />
                  <span className="flex min-w-0 flex-col gap-1">
                    Compila
                    <code className="text-xs break-all text-muted-foreground">{project.build}</code>
                  </span>
                </Label>
              ) : null}
              <div className="flex flex-col gap-2">
                <Label htmlFor="app-start">Comando di avvio</Label>
                <Input
                  id="app-start"
                  className="font-mono"
                  autoComplete="off"
                  spellCheck={false}
                  value={command}
                  onChange={(event) => setTyped(event.target.value)}
                />
                {command.trim() !== current ? (
                  <p className="text-xs text-muted-foreground">
                    {typed === null ? "Consigliato da Nyra. " : ""}Adesso è <code>{current}</code>.
                  </p>
                ) : null}
              </div>
              {project.engine ? (
                <p className="text-xs text-muted-foreground">
                  Il progetto chiede Node.js {project.engine}; il sito usa la serie {site.nodeVersion},
                  che si cambia nella scheda Generale.
                </p>
              ) : null}
            </fieldset>
          </CardContent>
          <CardFooter className="flex flex-wrap items-center gap-3">
            <Button type="submit" disabled={!isAdmin || busy || command.trim() === ""}>
              <HammerIcon data-icon="inline-start" />
              Prepara e avvia
            </Button>
            {error ? (
              <p role="alert" className="text-sm whitespace-pre-wrap text-destructive">
                {error}
              </p>
            ) : null}
          </CardFooter>
          <JobLogDialog
            open={open}
            onOpenChange={setOpen}
            jobId={jobId}
            title={`Preparo ${site.domain}`}
            pollPath="/api/sites/job"
            onSettled={() => {
              setTyped(null);
              void onChanged();
            }}
          />
        </form>
      ) : null}
    </Card>
  );
}

function SettingsForm({
  site,
  saved,
  isAdmin,
  usedBytes,
  onSaved,
}: {
  site: Site;
  saved: Settings;
  isAdmin: boolean;
  usedBytes: number | null;
  onSaved: () => Promise<void>;
}) {
  const [env, setEnv] = useState(saved.env);
  const [memory, setMemory] = useState(saved.memoryMb?.toString() ?? "");
  const [smooth, setSmooth] = useState(!saved.simpleRestart);
  const [visible, setVisible] = useState(false);
  const [pasting, setPasting] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<PostResult | null>(null);

  const rows = env.filter((row) => row.name.trim() !== "" || row.value !== "");
  const problems = env.map((row) =>
    row.name.trim() === "" && row.value === "" ? null : variableProblem(row.name, env, saved.reserved),
  );
  const limit = memory.trim() === "" ? null : Number(memory);
  const memoryProblem =
    limit === null || (Number.isInteger(limit) && limit >= 64 && limit <= 1_048_576)
      ? null
      : "Un numero intero, almeno 64.";
  const settings = { simpleRestart: !smooth, memoryMb: limit, env: rows };
  const changed =
    JSON.stringify(settings) !==
    JSON.stringify({ simpleRestart: saved.simpleRestart, memoryMb: saved.memoryMb, env: saved.env });

  const set = (index: number, change: Partial<AppVariable>) =>
    setEnv(env.map((row, i) => (i === index ? { ...row, ...change } : row)));

  /** Aggiunge le variabili di un .env, sostituendo quelle con lo stesso nome. */
  const merge = (text: string) => {
    const read = parseEnv(text);
    const added = read.filter((row) => !saved.reserved.includes(row.name));
    const skipped = read.filter((row) => saved.reserved.includes(row.name)).map((row) => row.name);
    const next = rows.map((row) => added.find((item) => item.name === row.name) ?? row);
    setEnv([...next, ...added.filter((item) => !rows.some((row) => row.name === item.name))]);
    setNotice(
      (added.length === 1 ? "1 variabile letta" : `${added.length} variabili lette`) +
        (skipped.length > 0 ? `; saltate ${skipped.join(", ")}, che decide Nyra` : "") +
        (added.length > 0 ? ". Controlla e salva." : "."),
    );
  };

  const save = async () => {
    setBusy(true);
    const next = await post("/api/sites/app/settings", { domain: site.domain, ...settings });
    setResult(next);
    if (!next.error) {
      setNotice(null);
      await onSaved();
    }
    setBusy(false);
  };

  return (
    <Card>
      <form
        className="contents"
        onSubmit={(event) => {
          event.preventDefault();
          void save();
        }}
      >
        <CardHeader>
          <CardTitle>Variabili d&apos;ambiente e limiti</CardTitle>
          <CardDescription>
            Password e chiavi: l&apos;app le legge da <code>process.env</code>, e sono fuori dalla
            cartella del sito. Salvando, l&apos;app si riavvia.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <fieldset disabled={!isAdmin || busy} className="flex min-w-0 flex-col gap-6">
            <div className="flex flex-col gap-3">
              {env.length > 0 ? (
                <ul className="flex flex-col gap-3">
                  {env.map((row, index) => (
                    <li key={index} className="flex flex-col gap-1">
                      <div className="flex flex-wrap items-start gap-2 sm:flex-nowrap">
                        <Input
                          aria-label={`Nome della variabile ${index + 1}`}
                          aria-invalid={problems[index] !== null}
                          className="min-w-0 flex-1 font-mono sm:max-w-64"
                          placeholder="NOME"
                          autoComplete="off"
                          spellCheck={false}
                          value={row.name}
                          onChange={(event) => set(index, { name: event.target.value })}
                          onPaste={(event) => {
                            const text = event.clipboardData.getData("text");
                            if (row.name !== "" || parseEnv(text).length === 0) return;
                            event.preventDefault();
                            merge(text);
                          }}
                        />
                        <Textarea
                          aria-label={`Valore di ${row.name || `variabile ${index + 1}`}`}
                          className={cn(
                            "order-last min-h-9 min-w-0 basis-full font-mono break-all sm:order-none sm:flex-1 sm:basis-0",
                            // con le password coperte si può lavorare con qualcuno accanto
                            !visible && "[-webkit-text-security:disc]",
                          )}
                          rows={1}
                          placeholder="valore"
                          autoComplete="off"
                          spellCheck={false}
                          value={row.value}
                          onChange={(event) => set(index, { value: event.target.value })}
                        />
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon"
                          aria-label={`Togli ${row.name || `variabile ${index + 1}`}`}
                          onClick={() => setEnv(env.filter((_, i) => i !== index))}
                        >
                          <XIcon />
                        </Button>
                      </div>
                      {problems[index] ? (
                        <p className="text-xs text-destructive">{problems[index]}</p>
                      ) : null}
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="text-sm text-muted-foreground">Nessuna variabile.</p>
              )}
              <div className="flex flex-wrap gap-2">
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => setEnv([...env, { name: "", value: "" }])}
                >
                  <PlusIcon data-icon="inline-start" />
                  Aggiungi
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => setPasting(pasting === null ? "" : null)}
                >
                  <FileInputIcon data-icon="inline-start" />
                  Incolla un .env
                </Button>
                {env.length > 0 ? (
                  <Button type="button" variant="ghost" size="sm" onClick={() => setVisible(!visible)}>
                    {visible ? <EyeOffIcon data-icon="inline-start" /> : <EyeIcon data-icon="inline-start" />}
                    {visible ? "Nascondi i valori" : "Mostra i valori"}
                  </Button>
                ) : null}
              </div>
              {pasting !== null ? (
                <div className="flex flex-col gap-2">
                  <Textarea
                    aria-label="Contenuto del file .env"
                    className="min-h-28 font-mono"
                    placeholder={"DATABASE_URL=postgres://…\nAPI_KEY=…"}
                    autoComplete="off"
                    spellCheck={false}
                    value={pasting}
                    onChange={(event) => setPasting(event.target.value)}
                  />
                  <Button
                    type="button"
                    size="sm"
                    variant="secondary"
                    className="self-start"
                    disabled={pasting.trim() === ""}
                    onClick={() => {
                      merge(pasting);
                      setPasting(null);
                    }}
                  >
                    Leggi le variabili
                  </Button>
                </div>
              ) : null}
              {notice ? (
                <p role="status" className="text-xs text-muted-foreground">
                  {notice}
                </p>
              ) : null}
            </div>

            <div className="flex flex-col gap-2">
              <Label htmlFor="app-memory">Limite di memoria (MB)</Label>
              <Input
                id="app-memory"
                className="max-w-48"
                inputMode="numeric"
                autoComplete="off"
                placeholder="senza limite"
                aria-invalid={memoryProblem !== null}
                value={memory}
                onChange={(event) => setMemory(event.target.value)}
              />
              <p className={cn("text-xs", memoryProblem ? "text-destructive" : "text-muted-foreground")}>
                {memoryProblem ??
                  `Se lo supera si riavvia solo questa app, invece di mettere in difficoltà tutto il server.${
                    usedBytes === null ? "" : ` Adesso usa ${formatBytes(usedBytes)}: lascia un buon margine.`
                  }`}
              </p>
            </div>

            <Label className="items-start font-normal">
              <Switch checked={smooth} onCheckedChange={setSmooth} />
              <span className="flex min-w-0 flex-col gap-1">
                Riavvia senza interruzioni
                <span className="text-xs text-muted-foreground">
                  La versione nuova parte accanto a quella accesa e prende il suo posto quando risponde.
                  Per qualche secondo ci sono due copie: spegnilo se l&apos;app esegue lavori a orario
                  o usa una porta fissa.
                </span>
              </span>
            </Label>
          </fieldset>
        </CardContent>
        <CardFooter className="flex flex-wrap items-center gap-3">
          <Button
            type="submit"
            disabled={!isAdmin || busy || !changed || memoryProblem !== null || problems.some(Boolean)}
          >
            {busy ? "Salvo e riavvio…" : "Salva"}
          </Button>
          <Outcome result={result} />
          {result && !result.error && !result.warning && !busy && !changed ? (
            <p role="status" className="text-sm text-muted-foreground">
              Salvato.
            </p>
          ) : null}
        </CardFooter>
      </form>
    </Card>
  );
}

export function SiteApp({
  site,
  isAdmin,
  canOperate,
  active,
  onChanged,
}: {
  site: Site;
  isAdmin: boolean;
  canOperate: boolean;
  /** La scheda è quella aperta: da nascosta non chiede niente al server. */
  active: boolean;
  onChanged: () => Promise<void>;
}) {
  const { domain } = site;
  const [status, setStatus] = useState<Status | null>(null);
  const [settings, setSettings] = useState<Settings | null>(null);
  const [error, setError] = useState<string | null>(null);

  const loadStatus = useCallback(async () => {
    const next = await read<Status>("/api/sites/app", domain);
    if (next.data) setStatus(next.data);
    setError(next.error);
  }, [domain]);
  const loadSettings = useCallback(async () => {
    if (!isAdmin) return;
    const next = await read<Settings>("/api/sites/app/settings", domain);
    if (next.data) setSettings(next.data);
    else setError(next.error);
  }, [domain, isAdmin]);

  const opened = settings !== null;
  useEffect(() => {
    if (active && !opened) void loadSettings();
  }, [active, opened, loadSettings]);
  const restarting = status?.restarting ?? false;
  useEffect(() => {
    if (!active) return;
    void loadStatus();
    const interval = setInterval(
      () => {
        if (!document.hidden) void loadStatus();
      },
      restarting ? 1500 : 5000,
    );
    return () => clearInterval(interval);
  }, [active, loadStatus, restarting]);

  const changed = async () => {
    await Promise.all([loadStatus(), onChanged()]);
  };

  return (
    <div className="flex flex-col gap-4">
      {error ? (
        <p role="alert" className="text-sm text-destructive">
          Stato dell&apos;app non disponibile: {error}
        </p>
      ) : null}
      {status ? (
        <>
          <StatusCard site={site} status={status} canOperate={canOperate} onChanged={changed} />
          <ProjectCard site={site} project={status.project} isAdmin={isAdmin} onChanged={changed} />
        </>
      ) : error ? null : (
        <Skeleton className="h-48 rounded-xl" />
      )}
      {settings ? (
        <SettingsForm
          site={site}
          saved={settings}
          isAdmin={isAdmin}
          usedBytes={status?.memoryBytes ?? null}
          onSaved={async () => {
            await Promise.all([loadSettings(), changed()]);
          }}
        />
      ) : null}
      {/* si rilegge da sé quando l'app riparte */}
      <SiteLogs key={status?.startedAt ?? ""} site={site} only="app" />
    </div>
  );
}
