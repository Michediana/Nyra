import { useCallback, useEffect, useState, type ReactNode } from "react";
import {
  ExternalLinkIcon,
  HammerIcon,
  PlayIcon,
  RefreshCwIcon,
  RotateCwIcon,
  SaveIcon,
  ScrollTextIcon,
  SquareIcon,
  Trash2Icon,
} from "lucide-react";
import { CodeEditor } from "~/components/code-editor";
import { JobLogDialog } from "~/components/job-log-dialog";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "~/components/ui/card";
import { Checkbox } from "~/components/ui/checkbox";
import { Input } from "~/components/ui/input";
import { Label } from "~/components/ui/label";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select";
import { Switch } from "~/components/ui/switch";
import { apiFetch } from "~/lib/api";
import { formatBytes } from "~/lib/format";
import {
  laravelFound,
  laravelWarnings,
  numberOrNull,
  queueProblem,
  readLaravel,
  type LaravelCommand,
  type LaravelData,
  type LaravelEnv,
  type LaravelFailed,
  type LaravelQueue,
} from "~/lib/laravel";
import { post, publicDirAllowed, siteUrl, type PostResult, type Site } from "~/lib/sites";

type Reload = () => Promise<void>;

function Problem({ text }: { text: string | null }) {
  return text ? (
    <p role="alert" className="text-sm break-words whitespace-pre-wrap text-destructive">
      {text}
    </p>
  ) : null;
}

function Warning({ children }: { children: ReactNode }) {
  return (
    <div role="status" className="text-sm break-words whitespace-pre-wrap text-amber-700 dark:text-amber-400">
      {children}
    </div>
  );
}

function Output({ children }: { children: string }) {
  return (
    <pre className="max-h-[50vh] overflow-auto rounded-lg bg-muted p-3 font-mono text-xs whitespace-pre">
      {children}
    </pre>
  );
}

function Overview({
  site,
  data,
  canOperate,
  isAdmin,
  reload,
  usePublicDir,
}: {
  site: Site;
  data: LaravelData;
  canOperate: boolean;
  isAdmin: boolean;
  reload: Reload;
  usePublicDir: (dir: string) => Promise<PostResult>;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const publicDir = data.path ? `${data.path}/public` : "public";
  const exposed = publicDirAllowed(site.engine) && site.publicDir !== publicDir;
  const { maintenance } = data;

  const act = async (run: () => Promise<PostResult>) => {
    setBusy(true);
    setError((await run()).error);
    await reload();
    setBusy(false);
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex flex-wrap items-center gap-2">
          Laravel {data.version ?? ""}
          {data.env.name ? <Badge variant="outline">{data.env.name}</Badge> : null}
          {maintenance.enabled ? <Badge variant="destructive">in manutenzione</Badge> : null}
        </CardTitle>
        <CardDescription>
          {data.path ? `Progetto in ${data.path}, con` : "Usa"} PHP {data.phpVersion}.
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        {exposed ? (
          <Warning>
            <p>
              Il sito espone {site.publicDir || "tutta la cartella"} invece di {publicDir}: Laravel non
              funziona come dovrebbe e file come .env potrebbero essere raggiungibili.
            </p>
            <Button
              variant="outline"
              size="sm"
              className="mt-2"
              disabled={!isAdmin || busy}
              onClick={() => void act(() => usePublicDir(publicDir))}
            >
              Usa {publicDir} come cartella pubblica
            </Button>
          </Warning>
        ) : null}
        {laravelWarnings(data).map((text) => (
          <Warning key={text}>{text}</Warning>
        ))}
        <div className="flex flex-col gap-1">
          <Label className="font-normal">
            <Switch
              checked={maintenance.enabled}
              disabled={!canOperate || busy || !maintenance.supported || data.version === null}
              onCheckedChange={(enabled) =>
                void act(() => post("/api/sites/laravel/maintenance", { domain: site.domain, enabled }))
              }
            />
            Modalità manutenzione
          </Label>
          <p className="text-xs text-muted-foreground">
            {!maintenance.supported
              ? "Lo stato è nella cache di Laravel (APP_MAINTENANCE_DRIVER): usa i comandi down e up."
              : maintenance.enabled
                ? "I visitatori ricevono un errore 503 e le code sono in pausa."
                : "Accendendola i visitatori ricevono un errore 503 e le code vanno in pausa."}
          </p>
          {maintenance.enabled && maintenance.secret ? (
            <a
              href={`${siteUrl(site)}/${encodeURIComponent(maintenance.secret)}`}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1 self-start text-sm font-medium underline underline-offset-4"
            >
              Apri il sito lo stesso
              <ExternalLinkIcon className="size-3" />
            </a>
          ) : null}
        </div>
        <Problem text={error} />
      </CardContent>
    </Card>
  );
}

const QUICK: Array<{ command: string; label: string }> = [
  { command: "migrate --force", label: "Migra il database" },
  { command: "optimize", label: "Crea le cache" },
  { command: "optimize:clear", label: "Svuota le cache" },
  { command: "storage:link", label: "Collega storage" },
];

function Commands({ site, data, reload }: { site: Site; data: LaravelData; reload: Reload }) {
  const [command, setCommand] = useState("");
  const [known, setKnown] = useState<LaravelCommand[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [jobId, setJobId] = useState<string | null>(null);
  const [open, setOpen] = useState(false);
  const running = data.jobId;
  const locked = busy || running !== null || data.version === null;

  const loadKnown = async () => {
    if (known || data.version === null) return;
    setKnown([]); // una volta sola: senza elenco si scrive lo stesso
    const result = await readLaravel<{ commands: LaravelCommand[] }>("commands", site.domain);
    setKnown(result.data?.commands ?? null);
  };
  const run = async (task: "artisan" | "assets", text = "") => {
    setBusy(true);
    const started = await post("/api/sites/laravel/run", { domain: site.domain, task, command: text });
    setError(started.error);
    if (started.jobId) {
      setJobId(started.jobId);
      setOpen(true);
    }
    await reload();
    setBusy(false);
  };
  const typed = command.trim().replace(/^(php\s+)?artisan\s+/, "");
  const match = known?.find((item) => item.name === typed.split(/\s/)[0]);

  return (
    <Card>
      <CardHeader>
        <CardTitle>Comandi</CardTitle>
        <CardDescription>
          Artisan gira con l&apos;utente del sito e non può fare domande: in produzione migrate e simili
          vogliono --force.
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <form
          className="flex flex-col gap-2"
          onSubmit={(event) => {
            event.preventDefault();
            if (typed && !locked) void run("artisan", typed);
          }}
        >
          <Label htmlFor="artisan">php artisan</Label>
          <div className="flex gap-2">
            <Input
              id="artisan"
              list="artisan-commands"
              className="min-w-0 flex-1 font-mono"
              autoComplete="off"
              spellCheck={false}
              maxLength={1000}
              placeholder="migrate:status"
              value={command}
              onFocus={() => void loadKnown()}
              onChange={(event) => setCommand(event.target.value)}
            />
            <datalist id="artisan-commands">
              {known?.map((item) => (
                <option key={item.name} value={item.name}>
                  {item.description}
                </option>
              ))}
            </datalist>
            <Button type="submit" disabled={locked || !typed}>
              <PlayIcon data-icon="inline-start" />
              Esegui
            </Button>
          </div>
          {match ? (
            <p className="text-xs break-words text-muted-foreground">
              {match.description} <code>{match.usage}</code>
            </p>
          ) : null}
        </form>
        <div className="flex flex-wrap gap-2">
          {QUICK.map((item) => (
            <Button
              key={item.command}
              variant="outline"
              size="sm"
              title={`php artisan ${item.command}`}
              disabled={locked}
              onClick={() => void run("artisan", item.command)}
            >
              {item.label}
            </Button>
          ))}
          {data.assets ? (
            <Button
              variant="outline"
              size="sm"
              title={`${data.assets.install}, poi ${data.assets.build}`}
              disabled={busy || running !== null}
              onClick={() => void run("assets")}
            >
              <HammerIcon data-icon="inline-start" />
              Compila CSS e JavaScript
            </Button>
          ) : null}
        </div>
        {running ? (
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-sm text-muted-foreground">Un comando è in corso.</span>
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                setJobId(running);
                setOpen(true);
              }}
            >
              <ScrollTextIcon data-icon="inline-start" />
              Apri il log
            </Button>
            <Button
              variant="outline"
              size="sm"
              onClick={() =>
                void post("/api/sites/laravel/cancel", { jobId: running }).then((result) => {
                  setError(result.error);
                  return reload();
                })
              }
            >
              <SquareIcon data-icon="inline-start" />
              Interrompi
            </Button>
          </div>
        ) : null}
        <Problem text={error} />
      </CardContent>
      <JobLogDialog
        open={open}
        onOpenChange={setOpen}
        jobId={jobId}
        title={`Laravel — ${site.domain}`}
        pollPath="/api/sites/laravel/job"
        onSettled={() => void reload()}
      />
    </Card>
  );
}

type SaveServices = (change: { scheduler?: boolean; queue?: LaravelQueue }) => Promise<PostResult>;

function Scheduler({
  site,
  data,
  canOperate,
  isAdmin,
  save,
}: {
  site: Site;
  data: LaravelData;
  canOperate: boolean;
  isAdmin: boolean;
  save: SaveServices;
}) {
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<PostResult | null>(null);
  const [tasks, setTasks] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const { scheduler } = data;

  const show = async () => {
    setBusy(true);
    const read = await readLaravel<{ schedule: string }>("schedule", site.domain);
    setTasks(read.data ? read.data.schedule || "Nessuna attività nel codice." : null);
    setError(read.error);
    setBusy(false);
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle>Attività pianificate</CardTitle>
        <CardDescription>
          Ogni minuto Nyra esegue schedule:run, senza tenere acceso niente. Le attività si scrivono nel
          codice del progetto.
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <div className="flex flex-col gap-1">
          <Label className="font-normal">
            <Switch
              checked={scheduler.enabled}
              disabled={!isAdmin || busy}
              onCheckedChange={(enabled) => {
                setBusy(true);
                void save({ scheduler: enabled }).then((saved) => {
                  setResult(saved);
                  setBusy(false);
                });
              }}
            />
            Esegui le attività pianificate
          </Label>
          {scheduler.enabled ? (
            <p className="text-xs text-muted-foreground">
              {scheduler.lastRunAt
                ? `Ultima esecuzione: ${new Date(scheduler.lastRunAt).toLocaleString("it-IT")}.`
                : scheduler.active
                  ? "La prima parte entro un minuto."
                  : "Ferme: il sito è sospeso."}
            </p>
          ) : null}
        </div>
        {result?.warning ? <Warning>{result.warning}</Warning> : null}
        <Button
          variant="outline"
          size="sm"
          className="self-start"
          disabled={!canOperate || busy || data.version === null}
          onClick={() => void show()}
        >
          {tasks === null ? "Mostra le attività" : "Aggiorna l'elenco"}
        </Button>
        {tasks === null ? null : <Output>{tasks}</Output>}
        <Problem text={result?.error ?? error} />
      </CardContent>
    </Card>
  );
}

const QUEUE_STATES: Record<LaravelData["queue"]["state"], string> = {
  running: "al lavoro",
  waiting: "in attesa",
  failed: "in errore",
  stopped: "ferma",
};

function NumberField({
  id,
  label,
  hint,
  value,
  onChange,
  placeholder,
}: {
  id: string;
  label: string;
  hint: string;
  value: number | null;
  onChange: (value: number | null) => void;
  placeholder?: string;
}) {
  return (
    <div className="flex flex-col gap-2">
      <Label htmlFor={id}>{label}</Label>
      <Input
        id={id}
        type="number"
        min={0}
        placeholder={placeholder}
        value={value ?? ""}
        onChange={(event) => onChange(numberOrNull(event.target.value))}
      />
      <p className="text-xs text-muted-foreground">{hint}</p>
    </div>
  );
}

function Queue({
  site,
  data,
  canOperate,
  isAdmin,
  save,
}: {
  site: Site;
  data: LaravelData;
  canOperate: boolean;
  isAdmin: boolean;
  save: SaveServices;
}) {
  const { state, memoryBytes, ...saved } = data.queue;
  const [draft, setDraft] = useState<LaravelQueue | null>(null); // null se non ci sono modifiche
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<PostResult | null>(null);
  const value = draft ?? saved;
  const change = (part: Partial<LaravelQueue>) => setDraft({ ...value, ...part });
  const problem = queueProblem(value);

  const store = async (queue: LaravelQueue) => {
    setBusy(true);
    const next = await save({ queue });
    setResult(next);
    if (!next.error) setDraft(null);
    setBusy(false);
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex flex-wrap items-center gap-2">
          Code
          {saved.enabled ? (
            <Badge variant={state === "failed" ? "destructive" : state === "running" ? "secondary" : "outline"}>
              {QUEUE_STATES[state]}
              {memoryBytes === null ? "" : ` · ${formatBytes(memoryBytes)}`}
            </Badge>
          ) : null}
        </CardTitle>
        <CardDescription>
          {data.horizon
            ? "Il progetto usa Horizon: Nyra lo tiene acceso, e worker e code si regolano nella sua configurazione."
            : "Esegue i job in coda, con qualsiasi connessione: database, Redis o altre."}
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <Label className="font-normal">
          <Switch
            checked={saved.enabled}
            disabled={!isAdmin || busy || problem !== null}
            onCheckedChange={(enabled) => void store({ ...(value as LaravelQueue), enabled })}
          />
          {data.horizon ? "Tieni acceso Horizon" : "Esegui i job in coda"}
        </Label>
        {data.env.queueConnection === "sync" ? (
          <Warning>
            In .env c&apos;è QUEUE_CONNECTION=sync: i job partono subito, dentro la pagina, e in coda non
            arriva niente. Scegli ad esempio database.
          </Warning>
        ) : null}
        {data.horizon || !saved.enabled ? null : (
          <fieldset disabled={!isAdmin || busy} className="flex flex-col gap-4">
            <div className="grid gap-4 sm:grid-cols-2">
              <div className="flex flex-col gap-2">
                <Label htmlFor="queue-mode">Quando</Label>
                <Select
                  value={value.mode}
                  onValueChange={(mode) => change({ mode: mode as LaravelQueue["mode"] })}
                >
                  <SelectTrigger id="queue-mode" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value="demand">Ogni minuto</SelectItem>
                      <SelectItem value="always">Sempre acceso</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
                <p className="text-xs text-muted-foreground">
                  {value.mode === "demand"
                    ? "Un job può aspettare fino a un minuto; a coda vuota non occupa RAM."
                    : "I job partono subito, ma il worker occupa sempre RAM."}
                </p>
              </div>
              <div className="flex flex-col gap-2">
                <Label htmlFor="queue-names">Code</Label>
                <Input
                  id="queue-names"
                  autoComplete="off"
                  spellCheck={false}
                  placeholder="quella predefinita"
                  value={value.queues}
                  onChange={(event) => change({ queues: event.target.value })}
                />
                <p className="text-xs text-muted-foreground">
                  Separate da virgole, dalla più urgente: high,default.
                </p>
              </div>
              <NumberField
                id="queue-tries"
                label="Tentativi"
                hint="Poi il job finisce tra i falliti. 0 per nessun limite."
                value={value.tries}
                onChange={(tries) => change({ tries })}
              />
              <NumberField
                id="queue-timeout"
                label="Durata massima di un job (secondi)"
                hint="Sempre meno del retry_after della connessione, di solito 90, o il job può partire due volte. 0 per nessun limite."
                value={value.timeout}
                onChange={(timeout) => change({ timeout })}
              />
              <NumberField
                id="queue-memory"
                label="Memoria (MB)"
                hint="Oltre questa il worker finisce il job e riparte."
                value={value.memoryMb}
                onChange={(memoryMb) => change({ memoryMb })}
              />
              <NumberField
                id="queue-jobs"
                label="Riparti dopo quanti job"
                hint="Utile se il codice perde memoria."
                placeholder="mai"
                value={value.maxJobs}
                onChange={(maxJobs) => change({ maxJobs })}
              />
              <NumberField
                id="queue-time"
                label="Riparti dopo quanti secondi"
                hint="Non interrompe mai un job a metà."
                placeholder="mai"
                value={value.maxTime}
                onChange={(maxTime) => change({ maxTime })}
              />
            </div>
            {draft ? (
              <div className="flex flex-wrap items-center gap-2">
                <Button size="sm" disabled={problem !== null} onClick={() => void store(value as LaravelQueue)}>
                  <SaveIcon data-icon="inline-start" />
                  Salva
                </Button>
                <Button variant="outline" size="sm" onClick={() => setDraft(null)}>
                  Annulla
                </Button>
                {problem ? <p className="text-sm text-destructive">{problem}</p> : null}
              </div>
            ) : null}
          </fieldset>
        )}
        {result?.warning ? <Warning>{result.warning}</Warning> : null}
        <Problem text={result?.error ?? null} />
        {saved.enabled ? (
          <p className="text-xs text-muted-foreground">
            Dopo un deploy da Git, Composer o una modifica di .env Nyra fa ripartire il worker, senza
            interrompere il job in corso.
          </p>
        ) : null}
        <FailedJobs site={site} canOperate={canOperate && data.version !== null} />
      </CardContent>
    </Card>
  );
}

function FailedJobs({ site, canOperate }: { site: Site; canOperate: boolean }) {
  const [list, setList] = useState<LaravelFailed | null>(null);
  const [selected, setSelected] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [flushing, setFlushing] = useState(false);

  const load = async () => {
    setBusy(true);
    const read = await readLaravel<LaravelFailed>("failed", site.domain);
    if (read.data) setList(read.data);
    setError(read.error);
    setSelected([]);
    setFlushing(false);
    setBusy(false);
  };
  const run = async (action: string, ids: string[] = []) => {
    setBusy(true);
    const done = await post("/api/sites/laravel/failed", { domain: site.domain, action, ids });
    await load();
    if (done.error) setError(done.error);
  };

  if (!list) {
    return (
      <>
        <Button variant="outline" size="sm" className="self-start" disabled={!canOperate || busy} onClick={() => void load()}>
          {busy ? "Leggo…" : "Mostra job in attesa e falliti"}
        </Button>
        <Problem text={error} />
      </>
    );
  }
  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2 text-sm">
        {list.pending.map((item) => (
          <Badge key={item.queue} variant="outline">
            {item.queue}: {item.size < 0 ? "non leggibile" : `${item.size} in attesa`}
          </Badge>
        ))}
        <Badge variant={list.total > 0 ? "destructive" : "outline"}>
          {list.total === 1 ? "1 fallito" : `${list.total} falliti`}
        </Badge>
        <Button variant="outline" size="sm" disabled={busy} onClick={() => void load()}>
          <RefreshCwIcon data-icon="inline-start" />
          Aggiorna
        </Button>
      </div>
      {list.jobs.length > 0 ? (
        <>
          <ul className="flex max-h-96 flex-col divide-y overflow-auto rounded-lg border">
            {list.jobs.map((job) => (
              <li key={job.id}>
                <Label className="items-start gap-3 px-4 py-3 font-normal">
                  <Checkbox
                    className="mt-0.5"
                    checked={selected.includes(job.id)}
                    disabled={!canOperate || busy}
                    onCheckedChange={(on) =>
                      setSelected(on === true ? [...selected, job.id] : selected.filter((id) => id !== job.id))
                    }
                  />
                  <span className="flex min-w-0 flex-1 flex-col gap-1">
                    <span className="font-mono text-sm break-all">{job.name}</span>
                    <span className="text-xs text-muted-foreground">
                      {job.connection}/{job.queue} · {job.failedAt}
                    </span>
                    <span className="text-xs break-words text-destructive">{job.error}</span>
                  </span>
                </Label>
              </li>
            ))}
          </ul>
          {list.total > list.jobs.length ? (
            <p className="text-xs text-muted-foreground">Sono mostrati i primi {list.jobs.length}.</p>
          ) : null}
          <div className="flex flex-wrap gap-2">
            <Button
              size="sm"
              variant="outline"
              disabled={!canOperate || busy}
              onClick={() => void (selected.length > 0 ? run("retry", selected) : run("retry-all"))}
            >
              <RotateCwIcon data-icon="inline-start" />
              {selected.length > 0 ? `Riprova (${selected.length})` : "Riprova tutti"}
            </Button>
            <Button
              size="sm"
              variant={flushing ? "destructive" : "outline"}
              disabled={!canOperate || busy}
              onClick={() => {
                if (selected.length > 0) void run("forget", selected);
                else if (flushing) void run("flush");
                else setFlushing(true);
              }}
            >
              <Trash2Icon data-icon="inline-start" />
              {selected.length > 0
                ? `Elimina (${selected.length})`
                : flushing
                  ? `Conferma: elimina tutti i ${list.total}`
                  : "Elimina tutti"}
            </Button>
          </div>
        </>
      ) : null}
      <Problem text={error} />
    </div>
  );
}

function EnvEditor({ site, reload }: { site: Site; reload: Reload }) {
  const [env, setEnv] = useState<LaravelEnv | null>(null);
  const [content, setContent] = useState("");
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<{ error: string | null; warning: string | null; saved: boolean } | null>(null);

  const load = async () => {
    setBusy(true);
    const read = await readLaravel<LaravelEnv>("env", site.domain);
    if (read.data) {
      setEnv(read.data);
      setContent(read.data.content);
    }
    setResult(read.error ? { error: read.error, warning: null, saved: false } : null);
    setBusy(false);
  };
  const save = async () => {
    if (!env) return;
    setBusy(true);
    const saved = await post("/api/sites/laravel/env", { domain: site.domain, content, revision: env.revision });
    if (!saved.error) {
      const read = await readLaravel<LaravelEnv>("env", site.domain);
      if (read.data) {
        setEnv(read.data);
        setContent(read.data.content);
      }
      await reload();
    }
    setResult({ error: saved.error, warning: saved.warning, saved: !saved.error });
    setBusy(false);
  };
  const dirty = env !== null && (content !== env.content || !env.exists);

  return (
    <Card>
      <CardHeader>
        <CardTitle>File .env</CardTitle>
        <CardDescription>
          Se la configurazione è in cache, salvando Nyra la rigenera: altrimenti le modifiche non
          avrebbero effetto.
        </CardDescription>
        {env ? (
          <CardAction>
            <Button variant="outline" size="sm" disabled={busy} onClick={() => void load()}>
              <RefreshCwIcon data-icon="inline-start" />
              Ricarica
            </Button>
          </CardAction>
        ) : null}
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        {env ? (
          <>
            {env.exists ? null : (
              <Warning>
                Il file non c&apos;è ancora{env.content ? ": questo è .env.example" : ""}. Dopo averlo
                salvato esegui key:generate.
              </Warning>
            )}
            <div className="h-96 overflow-hidden rounded-lg border">
              <CodeEditor
                path={`laravel/${site.domain}/env.ini`}
                label="File .env"
                value={content}
                onChange={setContent}
                readOnly={busy}
              />
            </div>
            <Button size="sm" className="self-start" disabled={busy || !dirty} onClick={() => void save()}>
              <SaveIcon data-icon="inline-start" />
              {busy ? "Salvo…" : "Salva"}
            </Button>
          </>
        ) : (
          <Button variant="outline" size="sm" className="self-start" disabled={busy} onClick={() => void load()}>
            Modifica .env
          </Button>
        )}
        {result?.warning ? <Warning>{result.warning}</Warning> : null}
        {result?.saved && !result.warning && !dirty ? (
          <p role="status" className="text-sm text-muted-foreground">
            Salvato.
          </p>
        ) : null}
        <Problem text={result?.error ?? null} />
      </CardContent>
    </Card>
  );
}

const SERVICE_LOGS = { "@scheduler": "Attività pianificate", "@queue": "Code" } as const;

function Logs({ site, data }: { site: Site; data: LaravelData }) {
  const [chosen, setChosen] = useState("");
  const [files, setFiles] = useState<string[]>([]);
  const [logs, setLogs] = useState<string | null>(null);

  const load = useCallback(
    async (signal?: AbortSignal) => {
      const service = chosen.startsWith("@");
      const read = await readLaravel<{ logs: string; files: string[] }>("logs", site.domain, {
        source: service ? chosen.slice(1) : "app",
        tail: "500",
        ...(service || !chosen ? {} : { file: chosen }),
      });
      if (signal?.aborted) return;
      setLogs(read.data ? read.data.logs || "Nessuna riga." : `errore: ${read.error}`);
      if (read.data && !service) setFiles(read.data.files);
    },
    [site.domain, chosen],
  );
  useEffect(() => {
    const controller = new AbortController();
    setLogs(null);
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);

  const services = [
    ...(data.scheduler.enabled ? (["@scheduler"] as const) : []),
    ...(data.queue.enabled ? (["@queue"] as const) : []),
  ];
  const value = chosen || files[0] || "";
  return (
    <Card>
      <CardHeader>
        <CardTitle>Log</CardTitle>
        <CardDescription>Ultime 500 righe.</CardDescription>
        <CardAction className="flex flex-wrap justify-end gap-2">
          {files.length + services.length > 1 ? (
            <Select value={value} onValueChange={setChosen}>
              <SelectTrigger size="sm" aria-label="Quale log">
                <SelectValue placeholder="Scegli" />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {files.map((name) => (
                    <SelectItem key={name} value={name}>
                      {name}
                    </SelectItem>
                  ))}
                  {services.map((name) => (
                    <SelectItem key={name} value={name}>
                      {SERVICE_LOGS[name]}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          ) : null}
          <Button variant="outline" size="sm" onClick={() => void load()}>
            <RefreshCwIcon data-icon="inline-start" />
            Aggiorna
          </Button>
        </CardAction>
      </CardHeader>
      <CardContent>
        <pre className="max-h-[60vh] min-h-40 overflow-auto rounded-lg bg-muted p-3 font-mono text-xs break-all whitespace-pre-wrap">
          {logs ?? "Caricamento…"}
        </pre>
      </CardContent>
    </Card>
  );
}

/** Lo stato del progetto, per sapere anche se mostrare la scheda. */
export function useLaravel(site: Site, active: boolean) {
  const [data, setData] = useState<LaravelData | null>(null);
  const reload = useCallback(async () => {
    if (site.kind !== "php") return;
    const read = await apiFetch(`/api/sites/laravel?domain=${encodeURIComponent(site.domain)}`)
      .then(async (response) => (response.ok ? ((await response.json()) as LaravelData) : null))
      .catch(() => null);
    if (read) setData(read);
  }, [site.domain, site.kind]);
  // la versione di PHP e il web server si cambiano da un'altra scheda
  useEffect(() => void reload(), [reload, site.phpVersion, site.engine, site.enabled]);
  useEffect(() => {
    // aperta, segue code e comandi; altrimenti aspetta che un deploy porti il progetto
    const interval = setInterval(() => void reload(), active ? 5000 : 30_000);
    return () => clearInterval(interval);
  }, [reload, active]);
  return { data, reload, found: site.kind === "php" && data !== null && laravelFound(data) };
}

export function SiteLaravel({
  site,
  data,
  reload,
  isAdmin,
  canOperate,
  usePublicDir,
}: {
  site: Site;
  data: LaravelData;
  reload: Reload;
  isAdmin: boolean;
  canOperate: boolean;
  usePublicDir: (dir: string) => Promise<PostResult>;
}) {
  const save: SaveServices = async (change) => {
    const { state: _state, memoryBytes: _memory, ...queue } = data.queue;
    const saved = await post("/api/sites/laravel", {
      domain: site.domain,
      scheduler: data.scheduler.enabled,
      queue,
      ...change,
    });
    await reload();
    return saved;
  };
  const services = { site, data, canOperate, isAdmin, save };
  return (
    <div className="flex flex-col gap-4">
      {data.path === null ? (
        <Warning>
          Il progetto Laravel non c&apos;è più, ma attività o code sono ancora accese: spegnile, oppure
          pubblicalo di nuovo.
        </Warning>
      ) : (
        <>
          <Overview
            site={site}
            data={data}
            canOperate={canOperate}
            isAdmin={isAdmin}
            reload={reload}
            usePublicDir={usePublicDir}
          />
          {isAdmin ? <Commands site={site} data={data} reload={reload} /> : null}
        </>
      )}
      <Scheduler {...services} />
      <Queue {...services} />
      {data.path === null ? null : (
        <>
          {isAdmin ? <EnvEditor site={site} reload={reload} /> : null}
          <Logs site={site} data={data} />
        </>
      )}
    </div>
  );
}
