import { useState } from "react";
import { PlusIcon, Trash2Icon } from "lucide-react";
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
import { Input } from "~/components/ui/input";
import { Label } from "~/components/ui/label";
import { Switch } from "~/components/ui/switch";
import { Textarea } from "~/components/ui/textarea";
import { post, type PostResult, type Site } from "~/lib/sites";

/** SiteCacheRules in @nyra/protocol. */
export type CacheRules = {
  enabled: boolean;
  paths: Array<{ path: string; seconds: number; query: boolean }>;
  exclude: string[];
  cookies: string[];
};

type Row = { path: string; minutes: string; query: boolean };
type Form = { enabled: boolean; paths: Row[]; exclude: string; cookies: string };

const PATH = /^\/[^\x00-\x20\x7f"'\\;{}$|*?#%]{0,253}\*?$/;
const COOKIE = /^[A-Za-z0-9_.-]{1,64}\*?$/;
const MAX_MINUTES = 43_200;
const PATH_HELP = "deve iniziare con /, senza spazi né ? e con * solo in fondo";

const toForm = (rules: CacheRules): Form => ({
  enabled: rules.enabled,
  paths: rules.paths.map(({ path, seconds, query }) => ({ path, minutes: String(seconds / 60), query })),
  exclude: rules.exclude.join("\n"),
  cookies: rules.cookies.join("\n"),
});

const words = (text: string) => [...new Set(text.split(/[\s,]+/).filter(Boolean))];

const toRules = (form: Form): CacheRules => ({
  enabled: form.enabled,
  paths: form.paths.map(({ path, minutes, query }) => ({
    path: path.trim(),
    seconds: Math.round(Number(minutes.replace(",", ".")) * 60),
    query,
  })),
  exclude: words(form.exclude),
  cookies: words(form.cookies),
});

function problemOf(rules: CacheRules): string | null {
  for (const { path, seconds } of rules.paths) {
    if (!PATH.test(path)) return `Il percorso "${path}" non va bene: ${PATH_HELP}.`;
    if (!(seconds >= 1 && seconds <= MAX_MINUTES * 60)) {
      return `La durata di ${path} deve essere tra pochi secondi e ${MAX_MINUTES.toLocaleString("it-IT")} minuti.`;
    }
  }
  if (rules.enabled && rules.paths.length === 0) return "Indica almeno un percorso da salvare.";
  const path = rules.exclude.find((item) => !PATH.test(item));
  if (path) return `Il percorso escluso "${path}" non va bene: ${PATH_HELP}.`;
  const cookie = rules.cookies.find((item) => !COOKIE.test(item));
  if (cookie) return `"${cookie}" non è il nome di un cookie.`;
  if (rules.paths.length > 50 || rules.exclude.length > 100 || rules.cookies.length > 50) {
    return "Sono troppi: al massimo 50 percorsi, 100 esclusioni e 50 cookie.";
  }
  return null;
}

export function SiteCacheRules({ site, nginx, rules, problem, cacheOn, wordpress, isAdmin, onSaved }: {
  site: Site;
  /** La tiene nginx: senza regole non salva niente, quindi non hanno un interruttore loro. */
  nginx: boolean;
  rules: CacheRules;
  problem: string | null;
  cacheOn: boolean;
  wordpress: boolean;
  isAdmin: boolean;
  onSaved: () => Promise<void>;
}) {
  const saved = toForm(rules);
  const [form, setForm] = useState(saved);
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<PostResult | null>(null);

  const typed = toRules(form);
  const next = nginx ? { ...typed, enabled: typed.paths.length > 0 } : typed;
  const changed = JSON.stringify(next) !== JSON.stringify(rules);
  const wrong = changed ? problemOf(next) : null;
  const locked = !isAdmin || busy || (problem !== null && !rules.enabled);
  const setRow = (index: number, change: Partial<Row>) =>
    setForm({ ...form, paths: form.paths.map((row, i) => (i === index ? { ...row, ...change } : row)) });

  const save = async () => {
    setBusy(true);
    const answer = await post("/api/sites/cache/rules", { domain: site.domain, rules: next });
    if (!answer.error) {
      setForm(toForm(next));
      await onSaved();
    }
    setResult(answer);
    setBusy(false);
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle>Regole</CardTitle>
        <CardDescription>
          {nginx ? "Scegli" : "Per i siti senza un plugin: scegli"} tu quali pagine salvare. Solo pagine uguali per tutti i
          visitatori. Se cambi un contenuto resta la copia vecchia, fino alla scadenza o a Svuota
          cache.
        </CardDescription>
      </CardHeader>
      <CardContent>
        <form
          id="cache-rules"
          className="flex flex-col gap-5"
          onSubmit={(event) => {
            event.preventDefault();
            void save();
          }}
        >
          {problem ? <p className="text-sm text-amber-700 dark:text-amber-400">{problem}</p> : null}
          {wordpress && nginx ? (
            <p className="text-sm text-amber-700 dark:text-amber-400">
              WordPress non avvisa nginx quando cambi un articolo: usa durate brevi, da 1 a 10 minuti, o
              svuota la cache. Se hai molte visite conviene OpenLiteSpeed, dove se ne occupa un plugin.
            </p>
          ) : wordpress ? (
            <p className="text-sm text-amber-700 dark:text-amber-400">
              Con WordPress lascia spente le regole e usa il plugin LiteSpeed Cache: accese, vincono
              sul plugin, e gli articoli modificati non si aggiornano subito.
            </p>
          ) : null}
          {nginx ? null : (
            <Label className="font-normal">
              <Switch
                checked={form.enabled}
                disabled={locked}
                onCheckedChange={(enabled) => setForm({ ...form, enabled })}
              />
              Usa le regole
            </Label>
          )}
          {rules.enabled && !cacheOn ? (
            <p className="text-sm text-amber-700 dark:text-amber-400">
              Per ora non valgono: serve la cache accesa, qui sopra.
            </p>
          ) : null}

          <fieldset className="flex flex-col gap-3" disabled={locked}>
            <legend className="mb-2 text-sm font-medium">Percorsi da salvare</legend>
            {form.paths.map((row, index) => (
              <div key={index} className="flex flex-wrap items-center gap-x-3 gap-y-2">
                <Input
                  className="min-w-40 flex-1 font-mono"
                  aria-label={`Percorso ${index + 1}`}
                  placeholder="/blog/*"
                  autoComplete="off"
                  value={row.path}
                  onChange={(event) => setRow(index, { path: event.target.value })}
                />
                <div className="flex items-center gap-2 text-sm text-muted-foreground">
                  <Input
                    className="w-20 text-foreground"
                    aria-label={`Durata in minuti ${index + 1}`}
                    inputMode="decimal"
                    autoComplete="off"
                    value={row.minutes}
                    onChange={(event) => setRow(index, { minutes: event.target.value })}
                  />
                  minuti
                </div>
                <Label className="font-normal">
                  <Checkbox
                    checked={row.query}
                    disabled={locked}
                    onCheckedChange={(value) => setRow(index, { query: value === true })}
                  />
                  anche con parametri
                </Label>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  aria-label={`Togli il percorso ${index + 1}`}
                  onClick={() => setForm({ ...form, paths: form.paths.filter((_, i) => i !== index) })}
                >
                  <Trash2Icon />
                </Button>
              </div>
            ))}
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="self-start"
              onClick={() =>
                setForm({ ...form, paths: [...form.paths, { path: "", minutes: "10", query: false }] })
              }
            >
              <PlusIcon data-icon="inline-start" />
              Aggiungi percorso
            </Button>
            <p className="text-xs text-muted-foreground">
              Con * in fondo vale per tutto ciò che inizia così; / è solo la home. Vale il primo che
              corrisponde. I parametri sono la parte dopo il punto interrogativo, come ?pagina=2: ogni
              combinazione occupa spazio.
            </p>
          </fieldset>

          <div className="flex flex-col gap-2">
            <Label htmlFor="cache-exclude">Percorsi esclusi, uno per riga</Label>
            <Textarea
              id="cache-exclude"
              className="font-mono"
              rows={3}
              placeholder={"/admin*\n/carrello*"}
              disabled={locked}
              value={form.exclude}
              onChange={(event) => setForm({ ...form, exclude: event.target.value })}
            />
            <p className="text-xs text-muted-foreground">Vincono sempre sui percorsi da salvare.</p>
          </div>

          <div className="flex flex-col gap-2">
            <Label htmlFor="cache-cookies">Cookie innocui, uno per riga</Label>
            <Textarea
              id="cache-cookies"
              className="font-mono"
              rows={2}
              disabled={locked}
              value={form.cookies}
              onChange={(event) => setForm({ ...form, cookies: event.target.value })}
            />
            <p className="text-xs text-muted-foreground">
              Chi ha un cookie passa sempre dal sito, perché potrebbe aver fatto l'accesso. Fanno
              eccezione quelli delle statistiche più comuni e di Cloudflare, e quelli che indichi qui.
              Aggiungi solo cookie che non cambiano la pagina.
            </p>
          </div>

          <p className="text-xs text-muted-foreground">
            Non vengono mai salvati moduli inviati, errori, redirect e risposte che impostano un
            cookie.{" "}
            {nginx
              ? "Neanche quelle che il sito vieta di salvare, con Cache-Control: no-store, no-cache o private. Se il sito indica una durata sua, vale quella."
              : "Un Cache-Control: no-store del sito invece non basta: escludi il percorso, oppure manda X-LiteSpeed-Cache-Control: no-cache."}
          </p>
        </form>
      </CardContent>
      <CardFooter className="flex flex-wrap items-center gap-3">
        <Button type="submit" form="cache-rules" disabled={!isAdmin || busy || !changed || wrong !== null}>
          {busy ? "Applico…" : "Salva regole"}
        </Button>
        {wrong ? (
          <p className="text-sm text-destructive">{wrong}</p>
        ) : result?.error ? (
          <p role="alert" className="text-sm whitespace-pre-wrap text-destructive">{result.error}</p>
        ) : result && !busy && !changed ? (
          <p role="status" className="text-sm whitespace-pre-wrap text-muted-foreground">
            Regole salvate.{result.warning ? ` ${result.warning}` : ""}
          </p>
        ) : null}
      </CardFooter>
    </Card>
  );
}
