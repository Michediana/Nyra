import { useCallback, useEffect, useMemo, useState, type ReactNode } from "react";
import { Link } from "react-router";
import { Button } from "~/components/ui/button";
import { DialogFooter } from "~/components/ui/dialog";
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
import { jobLog, type ConfigEditorState } from "~/components/stack-config-dialog";
import { apiFetch } from "~/lib/api";
import { waitJob } from "~/lib/databases";
import { formatBytes } from "~/lib/format";
import { LEVEL_TITLE, readMemory, type MemoryEstimate } from "~/lib/memory";
import { post } from "~/lib/sites";
import type { StackApp, StackInstance } from "~/lib/stack";
import { cn } from "~/lib/utils";

/** StackSetting in @nyra/protocol. */
export type Setting = {
  key: string;
  group: string;
  label: string;
  hint: string;
  kind: "size" | "number" | "switch" | "choice" | "timezone" | "functions";
  unit: string;
  min: number;
  max: number;
  zero: string;
  options: { value: string; label: string }[];
  directive: string;
  default: string;
  value: string | null;
  raw: string | null;
  overridden: string | null;
};

type Settings = { file: string; version: string; settings: Setting[] };

/** Eseguono comandi del sistema: un sito violato le usa per prime. */
export const RISKY = ["exec", "passthru", "popen", "proc_open", "shell_exec", "system"];

export const functionList = (value: string) =>
  value
    .split(",")
    .map((name) => name.trim())
    .filter(Boolean);

/** Perché il valore non va bene, null se va bene. */
export function problemOf(setting: Setting, value: string): string | null {
  if (setting.kind === "timezone") return value.trim() ? null : "Scrivi un fuso orario.";
  if (setting.kind === "functions") {
    return functionList(value).every((name) => /^[A-Za-z_]\w*$/.test(name))
      ? null
      : "Scrivi solo nomi di funzioni separati da virgole.";
  }
  if (setting.kind !== "size" && setting.kind !== "number") return null;
  const number = Number(value);
  if (value.trim() !== "" && Number.isInteger(number)) {
    if (number >= setting.min && number <= setting.max) return null;
    if (number === 0 && setting.zero) return null;
  }
  const range = `Un numero intero da ${setting.min.toLocaleString("it-IT")} a ${setting.max.toLocaleString("it-IT")}`;
  return setting.zero ? `${range}, oppure 0: ${setting.zero}.` : `${range}.`;
}

/** Un valore come si legge nel modulo. */
export function valueText(setting: Setting, value: string): string {
  if (setting.kind === "switch") return value === "on" ? "acceso" : "spento";
  const option = setting.options.find((item) => item.value === value);
  if (option) return option.label;
  if (value === "0" && setting.zero) return setting.zero;
  if (value === "") return "nessuna";
  return `${value} ${setting.unit}`.trim();
}

export function TimezoneList({ id }: { id: string }) {
  return (
    <datalist id={id}>
      {["UTC", ...Intl.supportedValuesOf("timeZone")].map((zone) => (
        <option key={zone} value={zone} />
      ))}
    </datalist>
  );
}

function SettingField({
  setting,
  value,
  problem,
  disabled,
  onChange,
}: {
  setting: Setting;
  /** null: nel file c'è un valore che il modulo non sa mostrare */
  value: string | null;
  problem: string | null;
  disabled: boolean;
  onChange: (value: string) => void;
}) {
  const id = `setting-${setting.key}`;
  const described = { id, disabled, "aria-describedby": `${id}-hint` };
  let control: ReactNode;
  if (setting.kind === "switch") {
    control = (
      <Switch
        {...described}
        checked={value === "on"}
        onCheckedChange={(checked) => onChange(checked ? "on" : "off")}
      />
    );
  } else if (setting.kind === "choice") {
    control = (
      <Select value={value ?? ""} disabled={disabled} onValueChange={onChange}>
        <SelectTrigger id={id} aria-describedby={`${id}-hint`} className="w-full">
          <SelectValue placeholder={setting.raw ?? ""} />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            {setting.options.map((option) => (
              <SelectItem key={option.value} value={option.value}>
                {option.label}
              </SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>
    );
  } else if (setting.kind === "functions") {
    const chosen = functionList(value ?? "");
    const missing = RISKY.filter((name) => !chosen.includes(name));
    control = (
      <div className="flex flex-col items-start gap-2">
        <Textarea
          {...described}
          className="min-h-16 font-mono"
          spellCheck={false}
          autoComplete="off"
          placeholder={setting.raw || "Nessuna"}
          value={value ?? ""}
          aria-invalid={problem !== null}
          onChange={(event) => onChange(event.target.value)}
        />
        {missing.length > 0 && !disabled ? (
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => onChange([...chosen, ...missing].join(","))}
          >
            Aggiungi quelle che eseguono comandi
          </Button>
        ) : null}
      </div>
    );
  } else {
    const timezone = setting.kind === "timezone";
    control = (
      <div className="flex items-center gap-2">
        <Input
          {...described}
          className={timezone ? "max-w-64" : "max-w-36"}
          inputMode={timezone ? undefined : "numeric"}
          list={timezone ? `${id}-list` : undefined}
          autoComplete="off"
          placeholder={setting.raw ?? undefined}
          value={value ?? ""}
          aria-invalid={problem !== null}
          onChange={(event) => onChange(event.target.value)}
        />
        <span className="text-sm text-muted-foreground">
          {value === "0" && setting.zero ? setting.zero : setting.unit}
        </span>
        {timezone ? (
          <TimezoneList id={`${id}-list`} />
        ) : null}
      </div>
    );
  }
  return (
    <div className={cn("flex min-w-0 flex-col gap-2", setting.kind === "functions" && "sm:col-span-2")}>
      <Label htmlFor={id}>{setting.label}</Label>
      {control}
      <p
        id={`${id}-hint`}
        className={cn("text-xs", problem ? "text-destructive" : "text-muted-foreground")}
      >
        {problem ?? setting.hint}
      </p>
      <p className="text-xs text-muted-foreground">
        <code>{setting.directive}</code>
        {setting.raw === null ? " · non è nel file, " : " · "}predefinito: {valueText(setting, setting.default)}
      </p>
      {value === null && setting.raw !== null ? (
        <p className="text-xs text-amber-700 dark:text-amber-400">
          Nel file c&apos;è scritto <code>{setting.raw}</code>: resta così finché non scegli un
          altro valore.
        </p>
      ) : null}
      {setting.overridden ? (
        <p className="text-xs text-amber-700 dark:text-amber-400">
          Vale il valore impostato con un comando SQL, salvato in {setting.overridden}, non questo.
        </p>
      ) : null}
    </div>
  );
}

const LEVEL_TEXT = {
  ok: "text-muted-foreground",
  tight: "text-amber-700 dark:text-amber-400",
  over: "text-destructive",
};

/** Cosa succede alla RAM del server con i valori scelti. */
function MemoryPreview({ estimate, changed }: { estimate: MemoryEstimate; changed: boolean }) {
  return (
    <div role="status" className="flex shrink-0 flex-col gap-1 rounded-lg bg-muted p-3 text-sm">
      <p className={cn("font-medium", estimate.level !== "ok" && LEVEL_TEXT[estimate.level])}>
        {LEVEL_TITLE[estimate.level]}
      </p>
      <p className="text-xs text-muted-foreground">
        {changed ? "Con questi valori tutto il server userebbe" : "Tutto il server può usare"} circa{" "}
        {formatBytes(estimate.steadyBytes)} normalmente e {formatBytes(estimate.peakBytes)} nel caso
        peggiore, su {formatBytes(estimate.totalBytes)}.{" "}
        <Link to="/memory" className="text-primary underline-offset-4 hover:underline">
          Vedi la stima
        </Link>
      </p>
    </div>
  );
}

/** Le impostazioni più usate di un'app: riempie una colonna flex di altezza definita. */
export function StackSettingsForm({
  app,
  instance,
  isAdmin,
  initial,
  onStateChange,
  onSaved,
  actions,
}: {
  app: StackApp;
  instance: StackInstance;
  isAdmin: boolean;
  /** valori già scelti all'apertura, ancora da salvare */
  initial?: Record<string, string>;
  /** va passata una funzione stabile */
  onStateChange: (state: ConfigEditorState) => void;
  onSaved?: () => void;
  actions?: ReactNode;
}) {
  const [data, setData] = useState<Settings | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const [draft, setDraft] = useState<Record<string, string>>(initial ?? {});
  const [query, setQuery] = useState("");
  const [busy, setBusy] = useState(false);
  const [outcome, setOutcome] = useState<{ ok: boolean; text: string } | null>(null);
  const [estimate, setEstimate] = useState<MemoryEstimate | null>(null);

  const load = useCallback(async () => {
    try {
      const query = new URLSearchParams({ app: instance.app, series: instance.series });
      const response = await apiFetch(`/api/stack/settings?${query.toString()}`);
      const body = (await response.json().catch(() => null)) as
        | (Settings & { error?: string })
        | null;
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

  const changes = useMemo(
    () =>
      Object.fromEntries(
        (data?.settings ?? []).flatMap((setting) => {
          const value = draft[setting.key];
          return value !== undefined && value !== setting.value ? [[setting.key, value]] : [];
        }),
      ) as Record<string, string>,
    [data, draft],
  );
  const problems = Object.fromEntries(
    (data?.settings ?? []).map((setting) => {
      const value = changes[setting.key];
      return [setting.key, value === undefined ? null : problemOf(setting, value)];
    }),
  );
  const dirty = Object.keys(changes).length > 0;
  const invalid = Object.values(problems).some((problem) => problem !== null);
  useEffect(() => onStateChange({ dirty, busy }), [onStateChange, dirty, busy]);

  // la stima segue ciò che si scrive, senza una richiesta per ogni tasto
  const wanted = JSON.stringify(changes);
  useEffect(() => {
    if (!data || invalid) return;
    const controller = new AbortController();
    const timer = setTimeout(async () => {
      const values = JSON.parse(wanted) as Record<string, string>;
      const result = await readMemory(
        { app: instance.app, series: instance.series, values },
        controller.signal,
      );
      if (!controller.signal.aborted) setEstimate(result.estimate);
    }, 350);
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [data, invalid, wanted, instance.app, instance.series]);

  const save = async () => {
    if (!data) return;
    setBusy(true);
    setOutcome(null);
    const started = await post("/api/stack/settings", {
      app: instance.app,
      series: instance.series,
      values: changes,
      version: data.version,
    });
    const error = started.error ?? (started.jobId ? await waitJob(started.jobId) : null);
    const log = started.jobId ? await jobLog(started.jobId) : "";
    if (error) {
      setOutcome({ ok: false, text: log || error });
    } else {
      const warnings = log.split("\n").filter((line) => line.startsWith("attenzione: "));
      if (await load()) setDraft({});
      setOutcome({
        ok: true,
        text: [
          instance.serviceState === "inactive"
            ? "Salvato: varrà al prossimo avvio."
            : "Salvato: le nuove impostazioni sono attive.",
          ...warnings,
        ].join("\n"),
      });
    }
    setBusy(false);
    onSaved?.();
  };

  if (!data) {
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
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  const shown = data.settings.filter((setting) => {
    // un valore sbagliato resta in vista: blocca il salvataggio
    if (problems[setting.key]) return true;
    const text = [setting.group, setting.label, setting.directive, setting.hint].join(" ").toLowerCase();
    return words.every((word) => text.includes(word));
  });
  const groups = [...new Set(shown.map((setting) => setting.group))];
  return (
    <>
      <form
        id="stack-settings"
        className="flex min-h-0 flex-1 flex-col gap-6 overflow-y-auto px-1 pb-1"
        onSubmit={(event) => {
          event.preventDefault();
          if (dirty && !invalid && !busy) void save();
        }}
      >
        {app.category === "php" ? (
          <p className="text-sm text-muted-foreground">
            Valgono per tutti i siti con {instance.name} che non hanno un limite loro, nella scheda
            PHP del sito. Le direttive che non trovi qui si scrivono nella scheda File.
          </p>
        ) : null}
        {data.settings.length > 15 ? (
          <Input
            type="search"
            aria-label="Cerca un'impostazione"
            placeholder="Cerca per nome o direttiva, ad esempio opcache"
            className="shrink-0"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === "Enter") event.preventDefault(); // non deve salvare
            }}
          />
        ) : null}
        {shown.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            Nessuna impostazione trovata. Puoi scrivere la direttiva nella scheda File.
          </p>
        ) : null}
        {failure ? (
          <p role="alert" className="text-sm text-destructive">
            {failure}
          </p>
        ) : null}
        {groups.map((group) => (
          <section key={group} className="flex flex-col gap-4">
            <h3 className="text-sm font-medium">{group}</h3>
            <div className="grid gap-x-6 gap-y-5 sm:grid-cols-2">
              {shown
                .filter((setting) => setting.group === group)
                .map((setting) => (
                  <SettingField
                    key={setting.key}
                    setting={setting}
                    value={draft[setting.key] ?? setting.value}
                    problem={problems[setting.key] ?? null}
                    disabled={!isAdmin || busy}
                    onChange={(value) => {
                      setOutcome(null);
                      setDraft((current) => ({ ...current, [setting.key]: value }));
                    }}
                  />
                ))}
            </div>
          </section>
        ))}
      </form>
      {estimate ? <MemoryPreview estimate={estimate} changed={dirty} /> : null}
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
        {dirty ? (
          <Button variant="outline" className="sm:mr-auto" disabled={busy} onClick={() => setDraft({})}>
            Annulla le modifiche
          </Button>
        ) : null}
        {actions}
        {isAdmin ? (
          <Button type="submit" form="stack-settings" disabled={!dirty || invalid || busy}>
            {busy ? "Verifico e applico…" : "Salva e applica"}
          </Button>
        ) : null}
      </DialogFooter>
    </>
  );
}
