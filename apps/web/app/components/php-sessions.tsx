import { useCallback, useEffect, useState, type ReactNode } from "react";
import { DatabaseIcon, HardDriveIcon, MemoryStickIcon, type LucideIcon } from "lucide-react";
import { jobLog, type ConfigEditorState } from "~/components/stack-config-dialog";
import { Button } from "~/components/ui/button";
import { DialogFooter } from "~/components/ui/dialog";
import { Label } from "~/components/ui/label";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select";
import { apiFetch } from "~/lib/api";
import { waitJob } from "~/lib/databases";
import { post } from "~/lib/sites";
import type { StackInstance } from "~/lib/stack";
import { cn } from "~/lib/utils";

/** StackSessionsResult in @nyra/protocol. */
type Store = "disk" | "memory" | "redis";
type Data = {
  store: Store;
  redis: string | null;
  sites: string[];
  custom: string[];
  choices: { series: string; name: string; active: boolean }[];
  memoryMb: number;
};

const stores: { id: Store; name: string; icon: LucideIcon; text: (data: Data) => string }[] = [
  {
    id: "disk",
    name: "Disco",
    icon: HardDriveIcon,
    text: () =>
      "Un file per ogni visitatore. Le sessioni restano anche riavviando il server, senza occupare RAM. Va bene per la maggior parte dei siti.",
  },
  {
    id: "memory",
    name: "Memoria (RAM)",
    icon: MemoryStickIcon,
    text: (data) =>
      `Come sul disco, ma in RAM: niente scritture su disco e nessun programma in più. Riavviando il server i visitatori devono accedere di nuovo. Occupa solo quanto serve, fino a ${data.memoryMb} MB per tutti i siti insieme.`,
  },
  {
    id: "redis",
    name: "Redis",
    icon: DatabaseIcon,
    text: () =>
      "In memoria, ma Redis le salva anche su disco a intervalli, quindi di solito restano dopo un riavvio. Quelle scadute si cancellano da sole. Se Redis si ferma, i siti che usano le sessioni danno errore.",
  },
];

/** Dove una versione di PHP tiene le sessioni: riempie una colonna flex di altezza definita. */
export function PhpSessionsForm({
  instance,
  isAdmin,
  onStateChange,
  onSaved,
  actions,
}: {
  instance: StackInstance;
  isAdmin: boolean;
  /** va passata una funzione stabile */
  onStateChange: (state: ConfigEditorState) => void;
  onSaved?: () => void;
  actions?: ReactNode;
}) {
  const [data, setData] = useState<Data | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const [draft, setDraft] = useState<{ store: Store; redis: string | null } | null>(null);
  const [busy, setBusy] = useState(false);
  const [outcome, setOutcome] = useState<{ ok: boolean; text: string } | null>(null);

  const load = useCallback(async () => {
    try {
      const query = new URLSearchParams({ app: instance.app, series: instance.series });
      const response = await apiFetch(`/api/stack/sessions?${query.toString()}`);
      const body = (await response.json().catch(() => null)) as (Data & { error?: string }) | null;
      if (!response.ok || !body) {
        setFailure(body?.error ?? `lettura non riuscita (HTTP ${response.status})`);
        return false;
      }
      setData(body);
      setFailure(null);
      return true;
    } catch {
      setFailure("server non raggiungibile");
      return false;
    }
  }, [instance.app, instance.series]);
  useEffect(() => void load(), [load]);

  const chosen = draft ?? data;
  const dirty =
    data !== null &&
    chosen !== null &&
    (chosen.store !== data.store || (chosen.store === "redis" && chosen.redis !== data.redis));
  useEffect(() => onStateChange({ dirty, busy }), [onStateChange, dirty, busy]);

  const choose = (store: Store, redis: string | null) => {
    setOutcome(null);
    setDraft({ store, redis: store === "redis" ? redis : null });
  };

  const save = async () => {
    if (!chosen) return;
    setBusy(true);
    setOutcome(null);
    const started = await post("/api/stack/sessions", {
      app: instance.app,
      series: instance.series,
      store: chosen.store,
      redis: chosen.store === "redis" ? chosen.redis : null,
    });
    const error = started.error ?? (started.jobId ? await waitJob(started.jobId) : null);
    const log = started.jobId ? await jobLog(started.jobId) : "";
    if (error) {
      setOutcome({ ok: false, text: log || error });
    } else {
      const warnings = log.split("\n").filter((line) => line.startsWith("attenzione: "));
      if (await load()) setDraft(null);
      setOutcome({ ok: true, text: ["Salvato: le nuove sessioni vanno lì.", ...warnings].join("\n") });
    }
    setBusy(false);
    onSaved?.();
  };

  if (!data || !chosen) {
    return (
      <>
        <p
          role={failure ? "alert" : undefined}
          className={cn("flex-1 text-sm", failure ? "text-destructive" : "text-muted-foreground")}
        >
          {failure ?? "Leggo le impostazioni…"}
        </p>
        {actions ? <DialogFooter>{actions}</DialogFooter> : null}
      </>
    );
  }
  const usable = data.choices.find((item) => item.active) ?? null;
  const locked = !isAdmin || busy;
  return (
    <>
      <div className="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto px-1 pb-1 text-sm">
        <p className="text-muted-foreground">
          Le sessioni sono i dati che un sito conserva per ogni visitatore, come l&apos;accesso o il
          carrello. La scelta vale per tutti i siti con {instance.name}, e ogni sito può leggere solo
          le sue.
        </p>
        <fieldset disabled={locked} className="flex min-w-0 flex-col gap-3">
          <legend className="sr-only">Dove tenere le sessioni</legend>
          {stores.map(({ id, name, icon: Icon, text }) => {
            const missing = id === "redis" && usable === null && data.store !== "redis";
            return (
              <label
                key={id}
                className={cn(
                  "flex items-start gap-3 rounded-lg border p-4 has-checked:border-primary has-checked:bg-primary/5 has-focus-visible:ring-2 has-focus-visible:ring-ring",
                  locked || missing ? "opacity-60" : "cursor-pointer hover:bg-muted/50",
                )}
              >
                <input
                  type="radio"
                  name="session-store"
                  value={id}
                  checked={chosen.store === id}
                  disabled={missing}
                  onChange={() =>
                    choose(id, data.redis ?? usable?.series ?? null)
                  }
                  className="mt-1 accent-primary"
                />
                <Icon className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
                <span className="flex min-w-0 flex-col gap-1">
                  <span className="font-medium">{name}</span>
                  <span className="text-muted-foreground">{text(data)}</span>
                  {missing ? (
                    <span>
                      {data.choices.length > 0
                        ? "Redis è installato ma fermo: avvialo per poterlo scegliere."
                        : "Installa Redis dall'App Store per poterlo scegliere."}
                    </span>
                  ) : null}
                </span>
              </label>
            );
          })}
        </fieldset>
        {chosen.store === "redis" && data.choices.length > 0 ? (
          <div className="flex flex-col gap-2">
            <Label htmlFor="session-redis">Versione di Redis</Label>
            <Select
              value={chosen.redis ?? ""}
              disabled={locked}
              onValueChange={(series) => choose("redis", series)}
            >
              <SelectTrigger id="session-redis" className="w-full sm:w-64">
                <SelectValue placeholder="Scegli" />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {data.choices.map((item) => (
                    <SelectItem key={item.series} value={item.series} disabled={!item.active}>
                      {item.name}
                      {item.active ? "" : " (fermo)"}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
            <p className="text-xs text-muted-foreground">
              Se in Redis hai impostato un limite di memoria che elimina i dati meno usati, quando si
              riempie può eliminare anche delle sessioni.
            </p>
          </div>
        ) : null}
        {dirty && data.sites.length > 0 ? (
          <p className="rounded-lg border border-amber-500/50 bg-amber-500/10 px-4 py-3 text-amber-700 dark:text-amber-400">
            Le sessioni aperte non si spostano: salvando, i visitatori di {data.sites.join(", ")}{" "}
            dovranno accedere di nuovo, e un carrello non salvato può andare perso.
          </p>
        ) : null}
        <ul className="flex list-disc flex-col gap-1 pl-5 text-xs text-muted-foreground">
          <li>
            Dopo quanto scadono si decide in Impostazioni, alla voce «Durata delle sessioni».
          </li>
          <li>
            Vale per le sessioni gestite da PHP. Le applicazioni che le gestiscono da sé, come
            WordPress e Laravel, continuano a usare le loro impostazioni.
          </li>
          {data.custom.length > 0 ? (
            <li>
              Non seguono questa scelta, perché ne hanno una scritta nella loro configurazione:{" "}
              {data.custom.join(", ")}.
            </li>
          ) : null}
        </ul>
        {failure ? (
          <p role="alert" className="text-destructive">
            {failure}
          </p>
        ) : null}
      </div>
      {outcome ? (
        <pre
          role={outcome.ok ? "status" : "alert"}
          className={cn(
            "max-h-32 shrink-0 overflow-auto rounded-lg bg-muted p-3 font-mono text-xs whitespace-pre-wrap",
            outcome.ok ? "text-muted-foreground" : "text-destructive",
          )}
        >
          {outcome.text}
        </pre>
      ) : null}
      <DialogFooter>
        {actions}
        {isAdmin ? (
          <Button
            disabled={!dirty || busy || (chosen.store === "redis" && chosen.redis === null)}
            onClick={() => void save()}
          >
            {busy ? "Verifico e applico…" : "Salva e applica"}
          </Button>
        ) : null}
      </DialogFooter>
    </>
  );
}
