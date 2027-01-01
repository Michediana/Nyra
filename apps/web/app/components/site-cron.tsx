import { useCallback, useEffect, useState } from "react";
import {
  PencilIcon,
  PlayIcon,
  PlusIcon,
  RefreshCwIcon,
  ScrollTextIcon,
  SquareIcon,
  Trash2Icon,
} from "lucide-react";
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
  CardAction,
  CardContent,
  CardDescription,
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
import { Textarea } from "~/components/ui/textarea";
import { readJson } from "~/lib/read";
import { post, siteUrl, type Site } from "~/lib/sites";

type CronJob = {
  id: string;
  name: string;
  schedule: string;
  command: string | null;
  enabled: boolean;
  running: boolean;
  nextRunAt: string | null;
  lastStartedAt: string | null;
  lastFinishedAt: string | null;
  lastSuccess: boolean | null;
  lastError: string;
};

/** SiteCronListResult in @nyra/protocol. */
type CronData = { problem: string | null; timezone: string; jobs: CronJob[] };

const PRESETS = [
  { value: "* * * * *", label: "Ogni minuto" },
  { value: "*/5 * * * *", label: "Ogni 5 minuti" },
  { value: "*/15 * * * *", label: "Ogni 15 minuti" },
  { value: "0 * * * *", label: "Ogni ora" },
  { value: "0 3 * * *", label: "Ogni giorno alle 3:00" },
  { value: "0 3 * * 1", label: "Ogni lunedì alle 3:00" },
  { value: "0 3 1 * *", label: "Il primo del mese alle 3:00" },
];
const FIELDS = ["Minuto", "Ora", "Giorno", "Mese", "Giorno sett."];
const CUSTOM = "custom";

const EXAMPLES: Record<Site["kind"], string> = {
  php: "php cron.php",
  node: "node scripts/pulizia.js",
  static: "./aggiorna.sh",
  proxy: "",
};

const when = (iso: string) =>
  new Date(iso).toLocaleString("it-IT", { dateStyle: "medium", timeStyle: "short" });

function duration(job: CronJob): string {
  if (!job.lastStartedAt || !job.lastFinishedAt) return "";
  const seconds = Math.round((Date.parse(job.lastFinishedAt) - Date.parse(job.lastStartedAt)) / 1000);
  if (seconds < 1) return " in meno di un secondo";
  return seconds < 120 ? ` in ${seconds} s` : ` in ${Math.round(seconds / 60)} min`;
}

function lastRun(job: CronJob): string {
  if (job.running) return job.lastStartedAt ? `In corso dalle ${when(job.lastStartedAt)}` : "In corso";
  if (!job.lastStartedAt) return "Mai eseguita";
  const at = `Ultima volta: ${when(job.lastStartedAt)}`;
  if (job.lastSuccess === null) return `${at}, interrotta`;
  if (job.lastSuccess) return `${at}, riuscita${duration(job)}`;
  if (job.lastError === "timeout") return `${at}, interrotta dopo 24 ore`;
  return `${at}, non riuscita (${/^\d+$/.test(job.lastError) ? `codice ${job.lastError}` : job.lastError})`;
}

function CronDialog({
  site,
  job,
  timezone,
  onClose,
  onSaved,
}: {
  site: Site;
  /** null: se ne crea una */
  job: CronJob | null;
  timezone: string;
  onClose: () => void;
  onSaved: (warning: string | null) => void;
}) {
  const [name, setName] = useState(job?.name ?? "");
  const [fields, setFields] = useState(() => {
    const parts = (job?.schedule ?? "*/5 * * * *").split(" ");
    return parts.length === 5 ? parts : null;
  });
  // una scorciatoia come @daily resta com'è finché non si sceglie altro
  const [custom, setCustom] = useState(!PRESETS.some((item) => item.value === (job?.schedule ?? "*/5 * * * *")));
  const [command, setCommand] = useState(job?.command ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const schedule = fields ? fields.join(" ") : (job?.schedule ?? "");
  const valid = name.trim() !== "" && command.trim() !== "" && (!fields || fields.every((field) => field !== ""));

  const save = async () => {
    setBusy(true);
    const result = await post("/api/sites/cron", {
      domain: site.domain,
      ...(job ? { id: job.id } : {}),
      name: name.trim(),
      schedule,
      command: command.replace(/\r\n/g, "\n"),
      enabled: job?.enabled ?? true,
    });
    setBusy(false);
    setError(result.error);
    if (!result.error) onSaved(result.warning);
  };

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent>
        <form
          className="flex min-w-0 flex-col gap-4"
          onSubmit={(event) => {
            event.preventDefault();
            if (valid && !busy) void save();
          }}
        >
          <DialogHeader>
            <DialogTitle>{job ? `Modifica ${job.name}` : "Nuova attività"}</DialogTitle>
            <DialogDescription>
              Parte dalla cartella del sito, con il suo utente e la sua versione di PHP o Node.js.
            </DialogDescription>
          </DialogHeader>
          <fieldset disabled={busy} className="flex min-w-0 flex-col gap-4">
            <div className="flex flex-col gap-2">
              <Label htmlFor="cron-name">Nome</Label>
              <Input
                id="cron-name"
                autoComplete="off"
                maxLength={64}
                placeholder="es. Invio newsletter"
                value={name}
                onChange={(event) => setName(event.target.value)}
              />
            </div>
            <div className="flex flex-col gap-2">
              <Label htmlFor="cron-preset">Quando</Label>
              <Select
                value={custom ? CUSTOM : schedule}
                onValueChange={(value) => {
                  setCustom(value === CUSTOM);
                  if (value !== CUSTOM) setFields(value.split(" "));
                  else if (!fields) setFields(["0", "0", "*", "*", "*"]);
                }}
              >
                <SelectTrigger id="cron-preset" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {PRESETS.map((item) => (
                      <SelectItem key={item.value} value={item.value}>{item.label}</SelectItem>
                    ))}
                    <SelectItem value={CUSTOM}>Personalizzato</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
              {fields ? (
                <div className="grid grid-cols-5 gap-2">
                  {FIELDS.map((label, index) => (
                    <div key={label} className="flex min-w-0 flex-col gap-1">
                      <Input
                        id={`cron-field-${index}`}
                        className="px-2 text-center font-mono"
                        autoComplete="off"
                        spellCheck={false}
                        value={fields[index]}
                        onChange={(event) => {
                          // incollando un orario intero si riempiono tutti i campi
                          const parts = event.target.value.trim().split(/\s+/);
                          setCustom(true);
                          setFields(
                            parts.length === 5
                              ? parts
                              : fields.map((field, i) => (i === index ? event.target.value.replace(/\s/g, "") : field)),
                          );
                        }}
                      />
                      <Label htmlFor={`cron-field-${index}`} className="justify-center text-center text-xs font-normal text-muted-foreground">
                        {label}
                      </Label>
                    </div>
                  ))}
                </div>
              ) : (
                <p className="font-mono text-sm">{schedule}</p>
              )}
              <p className="text-xs text-muted-foreground">
                Come in un crontab: <code>*</code> per tutti, <code>*/10</code> ogni dieci,{" "}
                <code>1,15</code> un elenco, <code>1-5</code> un intervallo (nei giorni della settimana, da
                lunedì a venerdì). Vale l&apos;ora del server, {timezone}.
              </p>
            </div>
            <div className="flex flex-col gap-2">
              <Label htmlFor="cron-command">Comando</Label>
              <Textarea
                id="cron-command"
                className="font-mono text-xs"
                autoComplete="off"
                spellCheck={false}
                maxLength={8192}
                placeholder={EXAMPLES[site.kind]}
                value={command}
                onChange={(event) => setCommand(event.target.value)}
              />
              <p className="text-xs text-muted-foreground">
                Anche più righe. Per aprire una pagina: <code>curl -fsS {siteUrl(site)}/cron</code>.
                Ciò che scrive finisce nel suo log.
              </p>
            </div>
            {error ? (
              <p role="alert" className="text-sm whitespace-pre-wrap text-destructive">{error}</p>
            ) : null}
          </fieldset>
          <DialogFooter>
            <Button type="button" variant="outline" disabled={busy} onClick={onClose}>Annulla</Button>
            <Button type="submit" disabled={!valid || busy}>{busy ? "Salvo…" : "Salva"}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function LogDialog({ site, job, onClose }: { site: Site; job: CronJob; onClose: () => void }) {
  const [text, setText] = useState<string | null>(null);
  const load = useCallback(async () => {
    const query = new URLSearchParams({ domain: site.domain, id: job.id, tail: "500" });
    const { data, error } = await readJson<{ logs: string }>(`/api/sites/cron/logs?${query.toString()}`);
    setText(data ? data.logs || "Nessuna riga." : `errore: ${error}`);
  }, [site.domain, job.id]);
  useEffect(() => void load(), [load]);
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle>Log di {job.name}</DialogTitle>
          <DialogDescription>Ultime 500 righe, di tutte le esecuzioni.</DialogDescription>
        </DialogHeader>
        <pre className="max-h-[60vh] min-h-40 overflow-auto rounded-lg bg-muted p-3 font-mono text-xs break-all whitespace-pre-wrap">
          {text ?? "Caricamento…"}
        </pre>
        <DialogFooter>
          <Button variant="outline" onClick={() => void load()}>
            <RefreshCwIcon data-icon="inline-start" />
            Aggiorna
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

export function SiteCron({
  site,
  isAdmin,
  canOperate,
}: {
  site: Site;
  isAdmin: boolean;
  canOperate: boolean;
}) {
  const [data, setData] = useState<CronData | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<{ text: string; failed: boolean } | null>(null);
  const [busy, setBusy] = useState(false);
  const [editing, setEditing] = useState<CronJob | "new" | null>(null);
  const [deleting, setDeleting] = useState<CronJob | null>(null);
  const [reading, setReading] = useState<CronJob | null>(null);

  const load = useCallback(async () => {
    const read = await readJson<CronData>(`/api/sites/cron?domain=${encodeURIComponent(site.domain)}`);
    setError(read.error);
    if (read.data) setData(read.data);
  }, [site.domain]);
  const running = data?.jobs.some((job) => job.running) ?? false;
  useEffect(() => {
    void load();
    const interval = setInterval(() => {
      if (!document.hidden) void load();
    }, running ? 2000 : 10_000);
    return () => clearInterval(interval);
  }, [load, running, site.enabled]);

  const send = async (path: string, payload: object) => {
    setBusy(true);
    const result = await post(path, { domain: site.domain, ...payload });
    const text = result.error ?? result.warning;
    setNotice(text ? { text, failed: result.error !== null } : null);
    await load();
    setBusy(false);
  };

  if (!data) {
    return error ? (
      <p role="alert" className="text-sm text-destructive">{error}</p>
    ) : (
      <p className="text-sm text-muted-foreground">Leggo le attività…</p>
    );
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>Cron</CardTitle>
        <CardDescription>
          {data.problem ??
            "Comandi che partono da soli a orari fissi. Se un'esecuzione è ancora in corso, quella dopo si salta."}
        </CardDescription>
        {data.problem || !isAdmin ? null : (
          <CardAction>
            <Button size="sm" disabled={busy} onClick={() => setEditing("new")}>
              <PlusIcon data-icon="inline-start" />
              Nuova attività
            </Button>
          </CardAction>
        )}
      </CardHeader>
      {data.problem ? null : (
        <CardContent className="flex flex-col gap-4">
          {error ? <p role="alert" className="text-sm text-destructive">{error}</p> : null}
          {notice ? (
            <p
              role={notice.failed ? "alert" : "status"}
              className={`text-sm whitespace-pre-wrap ${notice.failed ? "text-destructive" : "text-muted-foreground"}`}
            >
              {notice.text}
            </p>
          ) : null}
          {!site.enabled && data.jobs.length > 0 ? (
            <p className="text-sm text-muted-foreground">
              Il sito è sospeso: le attività ripartiranno quando lo riattivi.
            </p>
          ) : null}
          {data.jobs.length === 0 ? (
            <p className="text-sm text-muted-foreground">Nessuna attività.</p>
          ) : (
            <ul className="flex flex-col divide-y rounded-lg border">
              {data.jobs.map((job) => (
                <li key={job.id} className="flex flex-wrap items-center gap-3 px-4 py-3">
                  {isAdmin ? (
                    <Switch
                      aria-label={`${job.name} attiva`}
                      checked={job.enabled}
                      disabled={busy}
                      onCheckedChange={(enabled) =>
                        void send("/api/sites/cron", {
                          id: job.id,
                          name: job.name,
                          schedule: job.schedule,
                          command: job.command,
                          enabled,
                        })
                      }
                    />
                  ) : null}
                  <div className="flex min-w-0 flex-1 basis-64 flex-col gap-1">
                    <span className="flex flex-wrap items-center gap-2 text-sm font-medium">
                      <span className="break-all">{job.name}</span>
                      <Badge variant="outline" className="font-mono">{job.schedule}</Badge>
                      {job.enabled ? null : <Badge variant="secondary">spenta</Badge>}
                      {job.lastSuccess === false && !job.running ? (
                        <Badge variant="destructive">non riuscita</Badge>
                      ) : null}
                    </span>
                    {job.command ? (
                      <code className="line-clamp-2 text-xs break-all whitespace-pre-wrap text-muted-foreground">
                        {job.command}
                      </code>
                    ) : null}
                    <span className="text-xs text-muted-foreground">
                      {lastRun(job)}
                      {job.nextRunAt ? ` · Prossima: ${when(job.nextRunAt)}` : ""}
                    </span>
                  </div>
                  {canOperate ? (
                    <div className="flex gap-1">
                      <Button
                        variant="ghost"
                        size="icon-sm"
                        disabled={busy || (!site.enabled && !job.running)}
                        aria-label={job.running ? `Interrompi ${job.name}` : `Esegui ora ${job.name}`}
                        title={job.running ? "Interrompi" : "Esegui ora"}
                        onClick={() => void send("/api/sites/cron/run", { id: job.id, running: !job.running })}
                      >
                        {job.running ? <SquareIcon /> : <PlayIcon />}
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon-sm"
                        aria-label={`Log di ${job.name}`}
                        title="Log"
                        onClick={() => setReading(job)}
                      >
                        <ScrollTextIcon />
                      </Button>
                      {isAdmin ? (
                        <>
                          <Button
                            variant="ghost"
                            size="icon-sm"
                            disabled={busy}
                            aria-label={`Modifica ${job.name}`}
                            title="Modifica"
                            onClick={() => setEditing(job)}
                          >
                            <PencilIcon />
                          </Button>
                          <Button
                            variant="ghost"
                            size="icon-sm"
                            className="text-destructive"
                            disabled={busy}
                            aria-label={`Elimina ${job.name}`}
                            title="Elimina"
                            onClick={() => setDeleting(job)}
                          >
                            <Trash2Icon />
                          </Button>
                        </>
                      ) : null}
                    </div>
                  ) : null}
                </li>
              ))}
            </ul>
          )}
        </CardContent>
      )}
      {editing ? (
        <CronDialog
          site={site}
          job={editing === "new" ? null : editing}
          timezone={data.timezone}
          onClose={() => setEditing(null)}
          onSaved={(warning) => {
            setEditing(null);
            setNotice(warning ? { text: warning, failed: false } : null);
            void load();
          }}
        />
      ) : null}
      {reading ? <LogDialog site={site} job={reading} onClose={() => setReading(null)} /> : null}
      <AlertDialog open={deleting !== null} onOpenChange={(open) => !open && setDeleting(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Eliminare {deleting?.name}?</AlertDialogTitle>
            <AlertDialogDescription>
              Non partirà più. Se è in corso viene interrotta.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                if (deleting) void send("/api/sites/cron/delete", { id: deleting.id });
              }}
            >
              Elimina
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Card>
  );
}
