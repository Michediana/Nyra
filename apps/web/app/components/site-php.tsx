import { useCallback, useEffect, useState, type ReactNode } from "react";
import { PhpExtensionsDialog } from "~/components/php-extensions-dialog";
import {
  functionList,
  problemOf,
  RISKY,
  TimezoneList,
  valueText,
  type Setting,
} from "~/components/stack-settings";
import { Button } from "~/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "~/components/ui/card";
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
import { Textarea } from "~/components/ui/textarea";
import { apiFetch } from "~/lib/api";
import { ownPhp, post, type PostResult, type Site } from "~/lib/sites";
import { cn } from "~/lib/utils";

/** SitePhpSettings e SitePhpResult in @nyra/protocol. */
type NumberField = "memoryMb" | "executionSeconds" | "uploadMb" | "inputVars" | "processes";
type Settings = Record<NumberField, number | null> & { displayErrors: boolean | null };
type Other = Record<string, string>;
type SitePhpData = {
  supported: boolean;
  settings: Settings & { other: Other };
  defaults: Settings;
  overridden: string[];
  /** le altre impostazioni, con il valore che vale per tutti i siti */
  catalog: Setting[];
};

const FIELDS: Array<{
  name: NumberField;
  label: string;
  unit: string;
  min: number;
  max: number;
  hint: string;
}> = [
  {
    name: "memoryMb", label: "Memoria", unit: "MB", min: 32, max: 65536,
    hint: "memory_limit: quanta ne può usare ogni richiesta.",
  },
  {
    name: "executionSeconds", label: "Durata massima", unit: "secondi", min: 1, max: 3600,
    hint: "max_execution_time. Anche i web server aspettano almeno così, e comunque mai meno di 5 minuti.",
  },
  {
    name: "uploadMb", label: "Dimensione dei caricamenti", unit: "MB", min: 1, max: 2000,
    hint: "upload_max_filesize e post_max_size, più il limite di nginx.",
  },
  {
    name: "inputVars", label: "Campi per modulo", unit: "campi", min: 100, max: 1_000_000,
    hint: "max_input_vars: serve alto per moduli enormi, come le traduzioni di PrestaShop.",
  },
  {
    name: "processes", label: "Richieste insieme", unit: "processi", min: 1, max: 500,
    hint: "Le altre aspettano. Ognuna può arrivare a usare tutta la memoria indicata sopra.",
  },
];

const PRESTASHOP: Partial<Record<NumberField, string>> = {
  memoryMb: "512", executionSeconds: "300", uploadMb: "128", inputVars: "20000",
};

type Form = Record<NumberField, string> & { displayErrors: "default" | "on" | "off" };

const toForm = (settings: Settings): Form => ({
  ...(Object.fromEntries(
    FIELDS.map(({ name }) => [name, settings[name]?.toString() ?? ""]),
  ) as Record<NumberField, string>),
  displayErrors: settings.displayErrors === null ? "default" : settings.displayErrors ? "on" : "off",
});

const COMMON = "common"; // un menu non può avere una voce senza valore

/** Un'impostazione del catalogo per questo sito; "" lascia il valore comune. */
function OtherField({ setting, value, problem, overridden, disabled, onChange }: {
  setting: Setting;
  value: string;
  problem: string | null;
  overridden: ReactNode;
  disabled: boolean;
  onChange: (value: string) => void;
}) {
  const id = `php-${setting.key}`;
  const common = setting.value === null ? (setting.raw ?? "") : valueText(setting, setting.value);
  const described = { id, disabled, "aria-describedby": `${id}-hint` };
  const functions = setting.kind === "functions";
  let control: ReactNode;
  if (setting.kind === "switch" || setting.kind === "choice") {
    const options =
      setting.kind === "choice"
        ? setting.options
        : [{ value: "on", label: "Acceso" }, { value: "off", label: "Spento" }];
    control = (
      <Select
        value={value || COMMON}
        disabled={disabled}
        onValueChange={(next) => onChange(next === COMMON ? "" : next)}
      >
        <SelectTrigger id={id} aria-describedby={`${id}-hint`} className="w-full max-w-80">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            <SelectItem value={COMMON}>Predefinito ({common})</SelectItem>
            {options.map((option) => (
              <SelectItem key={option.value} value={option.value}>
                {option.label}
              </SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>
    );
  } else if (functions) {
    const everywhere = functionList(setting.value ?? "");
    const chosen = functionList(value);
    const missing = RISKY.filter((name) => !everywhere.includes(name) && !chosen.includes(name));
    control = (
      <div className="flex flex-col items-start gap-2">
        <Textarea
          {...described}
          className="min-h-16 font-mono"
          spellCheck={false}
          autoComplete="off"
          placeholder="Nessuna in più"
          value={value}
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
          className={timezone ? "max-w-64" : "max-w-40"}
          inputMode={timezone ? undefined : "numeric"}
          list={timezone ? `${id}-list` : undefined}
          autoComplete="off"
          placeholder={setting.value ?? setting.raw ?? undefined}
          value={value}
          aria-invalid={problem !== null}
          onChange={(event) => onChange(event.target.value)}
        />
        <span className="text-sm text-muted-foreground">
          {(value || setting.value) === "0" && setting.zero ? setting.zero : setting.unit}
        </span>
        {timezone ? <TimezoneList id={`${id}-list`} /> : null}
      </div>
    );
  }
  return (
    <div className={cn("flex min-w-0 flex-col gap-2", functions && "sm:col-span-2")}>
      <Label htmlFor={id}>{setting.label}</Label>
      {control}
      <p
        id={`${id}-hint`}
        className={cn("text-xs", problem ? "text-destructive" : "text-muted-foreground")}
      >
        {problem ?? `${setting.directive}: ${setting.hint}`}
      </p>
      {functions && setting.value ? (
        <p className="text-xs text-muted-foreground">
          Già disattivate per tutti: <code>{functionList(setting.value).join(", ")}</code>
        </p>
      ) : null}
      {overridden}
    </div>
  );
}

function PhpForm({ site, data, isAdmin, onSaved }: {
  site: Site;
  data: SitePhpData;
  isAdmin: boolean;
  onSaved: () => Promise<void>;
}) {
  const saved = toForm(data.settings);
  const [form, setForm] = useState(saved);
  const savedOther: Other = Object.fromEntries(
    data.catalog.map(({ key }) => [key, data.settings.other[key] ?? ""]),
  );
  const [other, setOther] = useState(savedOther);
  const wrongOther = (setting: Setting) => {
    const value = other[setting.key]?.trim() ?? "";
    return value === "" ? null : problemOf(setting, value);
  };
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<PostResult | null>(null);

  const problem = ({ name, min, max }: (typeof FIELDS)[number]) => {
    const text = form[name].trim();
    if (text === "") return null;
    const value = Number(text);
    return Number.isInteger(value) && value >= min && value <= max
      ? null
      : `Un numero intero da ${min} a ${max.toLocaleString("it-IT")}.`;
  };
  const changed =
    JSON.stringify(form) !== JSON.stringify(saved) ||
    JSON.stringify(other) !== JSON.stringify(savedOther);
  const invalid =
    FIELDS.some((field) => problem(field) !== null) ||
    data.catalog.some((setting) => wrongOther(setting) !== null);
  const groups = [...new Set(data.catalog.map((setting) => setting.group))];

  const save = async () => {
    setBusy(true);
    const settings: SitePhpData["settings"] = {
      ...(Object.fromEntries(
        FIELDS.map(({ name }) => [name, form[name].trim() === "" ? null : Number(form[name])]),
      ) as Record<NumberField, number | null>),
      displayErrors: form.displayErrors === "default" ? null : form.displayErrors === "on",
      other: Object.fromEntries(
        Object.entries(other).flatMap(([key, value]) => (value.trim() ? [[key, value.trim()]] : [])),
      ),
    };
    const next = await post("/api/sites/php", { domain: site.domain, settings });
    setResult(next);
    if (!next.error) await onSaved();
    setBusy(false);
  };

  const overridden = (name: string) =>
    data.overridden.includes(name) ? (
      <p className="text-xs text-amber-700 dark:text-amber-400">
        Vale il valore scritto a mano nella scheda Configurazione, non questo.
      </p>
    ) : null;

  return (
    <Card>
      <CardHeader>
        <CardTitle>Impostazioni di PHP {site.phpVersion}</CardTitle>
        <CardDescription>
          Valgono solo per questo sito. Un campo vuoto usa il valore del php.ini, mostrato in grigio.
        </CardDescription>
      </CardHeader>
      <CardContent>
        <form
          id="php-limits"
          className="flex flex-col gap-6"
          onSubmit={(event) => {
            event.preventDefault();
            void save();
          }}
        >
          <div className="grid gap-5 sm:grid-cols-2">
            {FIELDS.map((field) => {
              const { name, label, unit, hint } = field;
              const wrong = problem(field);
              return (
                <div key={name} className="flex flex-col gap-2">
                  <Label htmlFor={`php-${name}`}>{label}</Label>
                  <div className="flex items-center gap-2">
                    <Input
                      id={`php-${name}`}
                      className="max-w-40"
                      inputMode="numeric"
                      autoComplete="off"
                      placeholder={data.defaults[name]?.toString() ?? "senza limite"}
                      value={form[name]}
                      disabled={!isAdmin || busy}
                      aria-invalid={wrong !== null}
                      aria-describedby={`php-${name}-hint`}
                      onChange={(event) => setForm({ ...form, [name]: event.target.value })}
                    />
                    <span className="text-sm text-muted-foreground">{unit}</span>
                  </div>
                  <p
                    id={`php-${name}-hint`}
                    className={`text-xs ${wrong ? "text-destructive" : "text-muted-foreground"}`}
                  >
                    {wrong ?? hint}
                  </p>
                  {overridden(name)}
                </div>
              );
            })}
            <div className="flex flex-col gap-2">
              <Label htmlFor="php-displayErrors">Errori nella pagina</Label>
              <Select
                value={form.displayErrors}
                disabled={!isAdmin || busy}
                onValueChange={(value) => setForm({ ...form, displayErrors: value as Form["displayErrors"] })}
              >
                <SelectTrigger id="php-displayErrors" className="w-full max-w-60">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="default">
                      Predefinito ({data.defaults.displayErrors ? "mostrati" : "nascosti"})
                    </SelectItem>
                    <SelectItem value="off">Nascosti</SelectItem>
                    <SelectItem value="on">Mostrati</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
              <p className="text-xs text-muted-foreground">
                display_errors: mostrali solo mentre cerchi un problema, li vedono anche i visitatori.
              </p>
              {overridden("displayErrors")}
            </div>
          </div>
          {groups.map((group) => (
            <section key={group} className="flex flex-col gap-4 border-t pt-5">
              <h3 className="text-sm font-medium">{group === "Limiti" ? "Altri limiti" : group}</h3>
              <div className="grid gap-5 sm:grid-cols-2">
                {data.catalog
                  .filter((setting) => setting.group === group)
                  .map((setting) => (
                    <OtherField
                      key={setting.key}
                      setting={setting}
                      value={other[setting.key] ?? ""}
                      problem={wrongOther(setting)}
                      overridden={overridden(setting.key)}
                      disabled={!isAdmin || busy}
                      onChange={(value) => setOther((current) => ({ ...current, [setting.key]: value }))}
                    />
                  ))}
              </div>
            </section>
          ))}
        </form>
      </CardContent>
      <CardFooter className="flex flex-wrap items-center gap-3">
        <Button type="submit" form="php-limits" disabled={!isAdmin || busy || invalid || !changed}>
          {busy ? "Applico…" : "Salva e applica"}
        </Button>
        <Button
          type="button"
          variant="outline"
          disabled={!isAdmin || busy}
          onClick={() => setForm({ ...form, ...PRESTASHOP })}
        >
          Usa i valori per PrestaShop
        </Button>
        {result?.error ? (
          <p role="alert" className="text-sm whitespace-pre-wrap text-destructive">
            {`Non applicati, il sito resta com'era.\n${result.error}`}
          </p>
        ) : result && !busy && !changed ? (
          <p role="status" className="text-sm whitespace-pre-wrap text-muted-foreground">
            Salvato.{result.warning ? ` ${result.warning}` : ""}
          </p>
        ) : null}
      </CardFooter>
    </Card>
  );
}

export function SitePhp({ site, isAdmin }: { site: Site; isAdmin: boolean }) {
  const [data, setData] = useState<SitePhpData | null>(null);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      const response = await apiFetch(`/api/sites/php?domain=${encodeURIComponent(site.domain)}`);
      const body = (await response.json().catch(() => null)) as (SitePhpData & { error?: string }) | null;
      if (response.ok && body) {
        setData(body);
        setError(null);
      } else {
        setError(body?.error ?? `lettura non riuscita (HTTP ${response.status})`);
      }
    } catch {
      setError("server non raggiungibile");
    }
  }, [site.domain]);
  // i valori predefiniti dipendono dalla versione di PHP
  useEffect(() => void load(), [load, site.phpVersion]);

  if (error) return <p role="alert" className="text-sm text-destructive">{error}</p>;
  if (!data) return <p className="text-sm text-muted-foreground">Leggo i limiti…</p>;
  if (!data.supported) {
    return (
      <p className="text-sm text-muted-foreground">
        Questo sito usa il PHP del sistema, uguale per tutti: per avere limiti suoi serve l'nginx
        dell'App Store.
      </p>
    );
  }
  return (
    <div className="flex flex-col gap-4">
      <PhpForm site={site} data={data} isAdmin={isAdmin} onSaved={load} />
      <PhpExtensions site={site} isAdmin={isAdmin} />
    </div>
  );
}

/** Le estensioni sono della versione di PHP, non del singolo sito. */
function PhpExtensions({ site, isAdmin }: { site: Site; isAdmin: boolean }) {
  const [open, setOpen] = useState(false);
  const own = ownPhp(site);
  const name = `${own?.name ?? "PHP"} ${site.phpVersion}`;
  if (!site.phpVersion) return null;
  return (
    <Card>
      <CardHeader>
        <CardTitle>Estensioni</CardTitle>
        <CardDescription>
          Come imagick o memcached. Valgono per tutti i siti che usano {name}, non solo per questo.
        </CardDescription>
      </CardHeader>
      <CardFooter>
        <Button variant="outline" onClick={() => setOpen(true)}>
          Estensioni di {name}
        </Button>
      </CardFooter>
      {open ? (
        <PhpExtensionsDialog
          app={own?.app ?? "php"}
          series={site.phpVersion}
          name={name}
          isAdmin={isAdmin}
          onClose={() => setOpen(false)}
        />
      ) : null}
    </Card>
  );
}
