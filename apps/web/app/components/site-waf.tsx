import { useCallback, useEffect, useState } from "react";
import { PlusIcon, RefreshCwIcon, XIcon } from "lucide-react";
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
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";
import { Textarea } from "~/components/ui/textarea";
import { apiFetch } from "~/lib/api";
import { post, type PostResult, type Site } from "~/lib/sites";

/** SiteWafSettings e SiteWafEvent in @nyra/protocol. */
type Mode = "off" | "observe" | "block";
type WafException = { path: string; rule: string };
type Settings = {
  mode: Mode;
  rules: string[];
  requestsPerSecond: number | null;
  loginsPerMinute: number | null;
  allow: string[];
  block: string[];
  exceptions: WafException[];
  cloudflare: boolean;
};
type WafEvent = {
  time: string;
  ip: string;
  rule: string;
  method: string;
  uri: string;
  path: string;
  agent: string;
  blocked: boolean;
};
type WafData = { settings: Settings; events: WafEvent[] };

const MODES: Array<{ value: Mode; label: string; hint: string }> = [
  { value: "off", label: "Spento", hint: "Le richieste non vengono controllate." },
  {
    value: "observe",
    label: "Solo osserva",
    hint: "Registra qui sotto ciò che bloccherebbe, senza bloccarlo. Parti da qui per qualche giorno: se tra gli eventi non ci sono richieste normali, passa ad Attivo.",
  },
  { value: "block", label: "Attivo", hint: "Le richieste sospette ricevono un errore 403, quelle oltre i limiti un 429." },
];

const RULES = [
  { value: "files", label: "File riservati", hint: ".env, .git, backup, dump SQL, copie di wp-config.php." },
  { value: "sqli", label: "SQL injection", hint: "Comandi SQL nell'indirizzo." },
  { value: "xss", label: "Script nell'indirizzo (XSS)", hint: "<script>, onerror=, javascript:" },
  { value: "traversal", label: "Uscita dalle cartelle", hint: "../../etc/passwd, php://filter." },
  { value: "code", label: "Esecuzione di comandi", hint: "Comandi di shell e PHP, Log4Shell, caratteri camuffati." },
  { value: "scanner", label: "Programmi di scansione", hint: "sqlmap, Nikto, Nuclei, WPScan e simili che si dichiarano." },
  {
    value: "xmlrpc",
    label: "xmlrpc.php di WordPress",
    hint: "Lo chiude del tutto. Non attivarla se usi Jetpack o l'app di WordPress.",
  },
];
const OTHER_RULES: Record<string, string> = { rate: "Limiti di richieste", ip: "Indirizzo bloccato" };
const ruleLabel = (rule: string) =>
  RULES.find((item) => item.value === rule)?.label ?? OTHER_RULES[rule] ?? "Tutte le regole";

// come in SiteWafSettings
// eslint-disable-next-line no-control-regex
const PATH = /^\/[^\u0000-\u0020\u007f"'\\;{}$|*]{0,253}\*?$/;

const NETWORK = /^[0-9a-fA-F:.]{2,45}(\/[0-9]{1,3})?$/;

type Form = Omit<Settings, "requestsPerSecond" | "loginsPerMinute" | "allow" | "block"> & {
  requestsPerSecond: string;
  loginsPerMinute: string;
  allow: string;
  block: string;
};

const toForm = (settings: Settings): Form => ({
  ...settings,
  // nell'ordine delle caselle, per capire se è cambiato qualcosa
  rules: RULES.map((rule) => rule.value).filter((rule) => settings.rules.includes(rule)),
  requestsPerSecond: settings.requestsPerSecond?.toString() ?? "",
  loginsPerMinute: settings.loginsPerMinute?.toString() ?? "",
  allow: settings.allow.join("\n"),
  block: settings.block.join("\n"),
});

const lines = (text: string) => text.split(/[\s,]+/).filter((item) => item !== "");
const wrongNetwork = (text: string) => lines(text).find((item) => !NETWORK.test(item));
const numberOrNull = (text: string) => (text.trim() === "" ? null : Number(text));
const numberValid = (text: string, max: number) => {
  const value = numberOrNull(text);
  return value === null || (Number.isInteger(value) && value >= 1 && value <= max);
};

const fromForm = (form: Form): Settings => ({
  ...form,
  requestsPerSecond: numberOrNull(form.requestsPerSecond),
  loginsPerMinute: numberOrNull(form.loginsPerMinute),
  allow: lines(form.allow),
  block: lines(form.block),
});

const toPayload = (settings: Settings) => ({
  ...settings,
  exceptions: settings.exceptions.map(({ path, rule }) => ({ path, rule: rule || null })),
});

function LimitField({ id, label, unit, hint, max, value, disabled, onChange }: {
  id: string;
  label: string;
  unit: string;
  hint: string;
  max: number;
  value: string;
  disabled: boolean;
  onChange: (value: string) => void;
}) {
  const valid = numberValid(value, max);
  return (
    <div className="flex flex-col gap-2">
      <Label htmlFor={id}>{label}</Label>
      <div className="flex items-center gap-2">
        <Input
          id={id}
          className="max-w-32"
          inputMode="numeric"
          autoComplete="off"
          placeholder="senza limite"
          value={value}
          disabled={disabled}
          aria-invalid={!valid}
          onChange={(event) => onChange(event.target.value)}
        />
        <span className="text-sm text-muted-foreground">{unit}</span>
      </div>
      <p className={`text-xs ${valid ? "text-muted-foreground" : "text-destructive"}`}>
        {valid ? hint : `Un numero intero da 1 a ${max}, o vuoto.`}
      </p>
    </div>
  );
}

function Exceptions({ value, disabled, onChange }: {
  value: WafException[];
  disabled: boolean;
  onChange: (value: WafException[]) => void;
}) {
  const [path, setPath] = useState("");
  const [rule, setRule] = useState("all");
  const clean = path.trim();
  const valid = PATH.test(clean);
  const add = () => {
    const item = { path: clean, rule: rule === "all" ? "" : rule };
    if (!value.some((old) => old.path === item.path && old.rule === item.rule)) onChange([...value, item]);
    setPath("");
  };
  return (
    <div className="flex flex-col gap-2">
      <Label htmlFor="waf-exception">Eccezioni</Label>
      <p className="text-xs text-muted-foreground">
        Percorsi a cui non applicare una regola. Con * in fondo vale per tutto ciò che inizia così:
        /editor/*.
      </p>
      {value.map((item, index) => (
        <div key={`${item.path} ${item.rule}`} className="flex items-center gap-2 rounded-lg border px-3 py-1 text-sm">
          <span className="min-w-0 flex-1 font-mono text-xs break-all">{item.path}</span>
          <span className="text-xs text-muted-foreground">{ruleLabel(item.rule)}</span>
          <Button
            type="button"
            variant="ghost"
            size="icon"
            className="size-7"
            disabled={disabled}
            aria-label={`Togli l'eccezione ${item.path}`}
            onClick={() => onChange(value.filter((_, other) => other !== index))}
          >
            <XIcon />
          </Button>
        </div>
      ))}
      <div className="flex flex-wrap gap-2">
        <Input
          id="waf-exception"
          className="min-w-48 flex-1 font-mono text-xs"
          autoComplete="off"
          spellCheck={false}
          placeholder="/percorso"
          value={path}
          disabled={disabled}
          aria-invalid={clean !== "" && !valid}
          onChange={(event) => setPath(event.target.value)}
          onKeyDown={(event) => {
            if (event.key !== "Enter") return;
            event.preventDefault();
            if (valid) add();
          }}
        />
        <Select value={rule} disabled={disabled} onValueChange={setRule}>
          <SelectTrigger className="w-56" aria-label="Regola da non applicare">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              <SelectItem value="all">Tutte le regole</SelectItem>
              {RULES.map((item) => (
                <SelectItem key={item.value} value={item.value}>
                  {item.label}
                </SelectItem>
              ))}
              <SelectItem value="rate">{OTHER_RULES.rate}</SelectItem>
            </SelectGroup>
          </SelectContent>
        </Select>
        <Button type="button" variant="outline" disabled={disabled || !valid} onClick={add}>
          <PlusIcon data-icon="inline-start" />
          Aggiungi
        </Button>
      </div>
      {clean !== "" && !valid ? (
        <p className="text-xs text-destructive">
          Inizia con / e non contiene spazi, virgolette o simboli come ; {"{ } $ |"}. L&apos;asterisco va solo in
          fondo.
        </p>
      ) : null}
    </div>
  );
}

function Events({ events, settings, disabled, onReload, onException, onBlock }: {
  events: WafEvent[];
  settings: Settings;
  disabled: boolean;
  onReload: () => void;
  onException: (event: WafEvent) => void;
  onBlock: (ip: string) => void;
}) {
  const excepted = (event: WafEvent) =>
    settings.exceptions.some(
      ({ path, rule }) =>
        (rule === "" || rule === event.rule) &&
        (path.endsWith("*") ? event.path.startsWith(path.slice(0, -1)) : path === event.path),
    );
  return (
    <Card>
      <CardHeader>
        <CardTitle>Ultimi eventi</CardTitle>
        <CardDescription>
          Le ultime {events.length === 200 ? "200 " : ""}richieste fermate dal WAF, o che lo sarebbero state.
        </CardDescription>
        <CardAction>
          <Button variant="outline" size="icon" aria-label="Aggiorna gli eventi" onClick={onReload}>
            <RefreshCwIcon />
          </Button>
        </CardAction>
      </CardHeader>
      <CardContent>
        {events.length === 0 ? (
          <p className="text-sm text-muted-foreground">Ancora nessuno.</p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Quando</TableHead>
                <TableHead>Da</TableHead>
                <TableHead>Regola</TableHead>
                <TableHead>Richiesta</TableHead>
                <TableHead>
                  <span className="sr-only">Azioni</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {events.map((event, index) => (
                <TableRow key={`${event.time} ${index}`}>
                  <TableCell className="text-xs">
                    {new Date(event.time).toLocaleString("it-IT", { dateStyle: "short", timeStyle: "medium" })}
                  </TableCell>
                  <TableCell className="font-mono text-xs">{event.ip}</TableCell>
                  <TableCell>
                    <span className="block text-xs">{ruleLabel(event.rule)}</span>
                    <Badge variant={event.blocked ? "destructive" : "outline"}>
                      {event.blocked ? "bloccata" : "osservata"}
                    </Badge>
                  </TableCell>
                  <TableCell className="min-w-64 whitespace-normal" title={event.agent}>
                    <span className="line-clamp-3 font-mono text-xs break-all">
                      {event.method} {event.uri}
                    </span>
                  </TableCell>
                  <TableCell>
                    <div className="flex justify-end gap-1">
                      {event.rule !== "ip" && PATH.test(event.path) && !event.path.endsWith("*") ? (
                        <Button
                          variant="ghost"
                          size="sm"
                          disabled={disabled || excepted(event)}
                          title={`Non applicare più «${ruleLabel(event.rule)}» a ${event.path}`}
                          onClick={() => onException(event)}
                        >
                          {excepted(event) ? "Consentita" : "Consenti"}
                        </Button>
                      ) : null}
                      {event.rule !== "ip" ? (
                        <Button
                          variant="ghost"
                          size="sm"
                          disabled={disabled || settings.block.includes(event.ip)}
                          title={`Blocca ogni richiesta da ${event.ip}`}
                          onClick={() => onBlock(event.ip)}
                        >
                          Blocca IP
                        </Button>
                      ) : null}
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </CardContent>
    </Card>
  );
}

export function SiteWaf({ site, isAdmin }: { site: Site; isAdmin: boolean }) {
  const { domain } = site;
  const [data, setData] = useState<WafData | null>(null);
  const [form, setForm] = useState<Form | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<PostResult | null>(null);
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    try {
      const response = await apiFetch(`/api/sites/waf?domain=${encodeURIComponent(domain)}`);
      const body = (await response.json().catch(() => null)) as (WafData & { error?: string }) | null;
      if (response.ok && body) {
        setData(body);
        setError(null);
        return body;
      }
      setError(body?.error ?? `lettura non riuscita (HTTP ${response.status})`);
    } catch {
      setError("server non raggiungibile");
    }
    return null;
  }, [domain]);
  useEffect(() => {
    void load().then((body) => body && setForm(toForm(body.settings)));
  }, [load]);

  if (error && !data) return <p role="alert" className="text-sm text-destructive">{error}</p>;
  if (!data || !form) return <p className="text-sm text-muted-foreground">Caricamento…</p>;

  const disabled = !isAdmin || busy;
  const changed = JSON.stringify(form) !== JSON.stringify(toForm(data.settings));
  const valid =
    numberValid(form.requestsPerSecond, 1000) &&
    numberValid(form.loginsPerMinute, 600) &&
    !wrongNetwork(form.allow) &&
    !wrongNetwork(form.block);
  const set = (change: Partial<Form>) => setForm({ ...form, ...change });

  const send = async (settings: Settings) => {
    setBusy(true);
    const next = await post("/api/sites/waf", { domain, settings: toPayload(settings) });
    setResult(next);
    const body = next.error ? null : await load();
    setBusy(false);
    return body;
  };
  const save = async () => {
    const body = await send(fromForm(form));
    if (body) setForm(toForm(body.settings));
  };
  // dagli eventi si salva subito, senza toccare ciò che si sta scrivendo nel modulo
  const allow = async (event: WafEvent) => {
    const item = { path: event.path, rule: event.rule };
    if (await send({ ...data.settings, exceptions: [...data.settings.exceptions, item] })) {
      set({ exceptions: [...form.exceptions, item] });
    }
  };
  const block = async (ip: string) => {
    if (await send({ ...data.settings, block: [...data.settings.block, ip] })) {
      set({ block: [...lines(form.block), ip].join("\n") });
    }
  };

  return (
    <div className="flex flex-col gap-4">
      <Card>
        <CardHeader>
          <CardTitle>Firewall delle richieste (WAF)</CardTitle>
          <CardDescription>
            Ferma scansioni e attacchi comuni prima che arrivino al sito. Controlla gli indirizzi richiesti, non
            il contenuto dei moduli: è una difesa in più, gli aggiornamenti di CMS e plugin restano necessari.
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-6">
          <div className="flex flex-col gap-2">
            <div className="grid gap-2 sm:max-w-lg sm:grid-cols-3" role="group" aria-label="Stato del WAF">
              {MODES.map((mode) => (
                <Button
                  key={mode.value}
                  type="button"
                  variant={form.mode === mode.value ? "default" : "outline"}
                  aria-pressed={form.mode === mode.value}
                  disabled={disabled}
                  onClick={() => set({ mode: mode.value })}
                >
                  {mode.label}
                </Button>
              ))}
            </div>
            <p className="text-xs text-muted-foreground">
              {MODES.find((mode) => mode.value === form.mode)?.hint}
            </p>
          </div>

          {form.mode === "off" ? null : (
            <>
              <fieldset disabled={disabled} className="flex flex-col gap-2">
                <legend className="mb-2 text-sm font-medium">Regole</legend>
                <div className="grid gap-3 sm:grid-cols-2">
                  {RULES.map((rule) => (
                    <Label key={rule.value} className="items-start font-normal">
                      <Checkbox
                        checked={form.rules.includes(rule.value)}
                        disabled={disabled}
                        onCheckedChange={(value) =>
                          set({
                            rules: RULES.map((item) => item.value).filter((item) =>
                              item === rule.value ? value === true : form.rules.includes(item),
                            ),
                          })
                        }
                      />
                      <span>
                        {rule.label}
                        <span className="block text-xs text-muted-foreground">{rule.hint}</span>
                      </span>
                    </Label>
                  ))}
                </div>
              </fieldset>

              <div className="grid gap-5 sm:grid-cols-2">
                <LimitField
                  id="waf-requests"
                  label="Richieste per visitatore"
                  unit="al secondo"
                  max={1000}
                  hint="Per indirizzo IP. Immagini, stili e script non contano; per un momento se ne accettano fino a 5 volte tante."
                  value={form.requestsPerSecond}
                  disabled={disabled}
                  onChange={(value) => set({ requestsPerSecond: value })}
                />
                <LimitField
                  id="waf-logins"
                  label="Tentativi di accesso"
                  unit="al minuto"
                  max={600}
                  hint="Invii alle pagine di login più comuni: WordPress, PrestaShop, Joomla, /login."
                  value={form.loginsPerMinute}
                  disabled={disabled}
                  onChange={(value) => set({ loginsPerMinute: value })}
                />
              </div>

              <Label className="items-start font-normal">
                <Checkbox
                  checked={form.cloudflare}
                  disabled={disabled}
                  onCheckedChange={(value) => set({ cloudflare: value === true })}
                />
                <span>
                  Il sito è dietro Cloudflare
                  <span className="block text-xs text-muted-foreground">
                    Senza, tutti i visitatori sembrano arrivare da Cloudflare e i limiti colpirebbero chiunque. Con
                    questa, anche il sito e i log vedono l&apos;indirizzo vero.
                  </span>
                </span>
              </Label>

              <div className="grid gap-5 sm:grid-cols-2">
                {(["block", "allow"] as const).map((name) => (
                  <div key={name} className="flex flex-col gap-2">
                    <Label htmlFor={`waf-${name}`}>
                      {name === "block" ? "Indirizzi bloccati" : "Indirizzi sempre consentiti"}
                    </Label>
                    <Textarea
                      id={`waf-${name}`}
                      className="font-mono text-xs"
                      autoComplete="off"
                      spellCheck={false}
                      placeholder={"203.0.113.7\n198.51.100.0/24"}
                      value={form[name]}
                      disabled={disabled}
                      aria-invalid={wrongNetwork(form[name]) !== undefined}
                      onChange={(event) => set({ [name]: event.target.value })}
                    />
                    {wrongNetwork(form[name]) ? (
                      <p className="text-xs break-all text-destructive">
                        «{wrongNetwork(form[name])}» non è un IP o una rete.
                      </p>
                    ) : null}
                    <p className="text-xs text-muted-foreground">
                      {name === "block"
                        ? "IP o reti, uno per riga. Bloccati anche in «Solo osserva»."
                        : "Per loro non valgono né regole né limiti."}
                    </p>
                  </div>
                ))}
              </div>

              <Exceptions
                value={form.exceptions}
                disabled={disabled}
                onChange={(exceptions) => set({ exceptions })}
              />
            </>
          )}
        </CardContent>
        <CardFooter className="flex flex-wrap items-center gap-3">
          <Button disabled={disabled || !changed || !valid} onClick={() => void save()}>
            {busy ? "Applico…" : "Salva e applica"}
          </Button>
          {result?.error ? (
            <p role="alert" className="text-sm whitespace-pre-wrap text-destructive">
              {`Non applicato, il sito resta com'era.\n${result.error}`}
            </p>
          ) : result && !busy && !changed ? (
            <p role="status" className="text-sm whitespace-pre-wrap text-muted-foreground">
              Salvato.{result.warning ? ` ${result.warning}` : ""}
            </p>
          ) : null}
        </CardFooter>
      </Card>
      {data.settings.mode === "off" && data.events.length === 0 ? null : (
        <Events
          events={data.events}
          settings={data.settings}
          disabled={disabled}
          onReload={() => void load()}
          onException={(event) => void allow(event)}
          onBlock={(ip) => void block(ip)}
        />
      )}
    </div>
  );
}
