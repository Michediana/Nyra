import { useCallback, useEffect, useState, type ReactNode } from "react";
import {
  ArchiveRestoreIcon,
  CopyIcon,
  DownloadIcon,
  LogInIcon,
  PlayIcon,
  PlusIcon,
  RefreshCwIcon,
  ScrollTextIcon,
  SearchIcon,
  ShieldCheckIcon,
  Trash2Icon,
} from "lucide-react";
import { PasswordField, randomPassword } from "~/components/db-dialogs";
import { JobLogDialog } from "~/components/job-log-dialog";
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
  CardHeader,
  CardTitle,
} from "~/components/ui/card";
import { Checkbox } from "~/components/ui/checkbox";
import { Input } from "~/components/ui/input";
import { Label } from "~/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select";
import { Switch } from "~/components/ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "~/components/ui/tabs";
import { apiFetch } from "~/lib/api";
import { usableInstances, useDatabaseInstances } from "~/lib/databases";
import { readJson } from "~/lib/read";
import { post, siteUrl, type PostResult, type Site } from "~/lib/sites";
import {
  MEASURES,
  readWordPress,
  wordPressUpdates,
  type WordPressAuto,
  type WordPressData,
  type WordPressDebug,
  type WordPressExtension,
  type WordPressInfo,
} from "~/lib/wordpress";

const API = "/api/sites/wordpress";
const when = (at: string) => new Date(at).toLocaleString("it-IT", { dateStyle: "medium", timeStyle: "short" });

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

function Section({ title, hint, children }: { title: ReactNode; hint?: ReactNode; children: ReactNode }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex flex-wrap items-center gap-2">{title}</CardTitle>
        {hint ? <CardDescription>{hint}</CardDescription> : null}
      </CardHeader>
      <CardContent className="flex flex-col gap-4">{children}</CardContent>
    </Card>
  );
}

/** Un'operazione da confermare. */
type Ask = { title: string; text: string; action: string; run: () => void };

type Tools = {
  site: Site;
  data: WordPressData;
  info: WordPressInfo;
  isAdmin: boolean;
  canOperate: boolean;
  /** C'è un'operazione in corso. */
  locked: boolean;
  /** Manda una richiesta e, se avvia un'operazione, ne apre il log. */
  send: (path: string, payload?: object) => Promise<PostResult>;
  ask: (question: Ask) => void;
};

function Option({
  checked,
  onChange,
  disabled,
  label,
  hint,
}: {
  checked: boolean;
  onChange: (value: boolean) => void;
  disabled?: boolean;
  label: string;
  hint?: ReactNode;
}) {
  return (
    <div className="flex flex-col gap-1">
      <Label className="font-normal">
        <Switch checked={checked} disabled={disabled} onCheckedChange={onChange} />
        {label}
      </Label>
      {hint ? <p className="text-xs text-muted-foreground">{hint}</p> : null}
    </div>
  );
}

// ------------------------------------------------------------ installazione

function Install({
  site,
  locked,
  send,
}: {
  site: Site;
  locked: boolean;
  send: Tools["send"];
}) {
  const { instances, error } = useDatabaseInstances();
  const usable = usableInstances(instances ?? []).filter(
    (item) => item.engine === "mysql" || item.engine === "mariadb",
  );
  const [chosen, setChosen] = useState("");
  const [title, setTitle] = useState(site.domain);
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState(randomPassword);
  const [email, setEmail] = useState("");
  const [locale, setLocale] = useState("it_IT");
  const instanceId = chosen || usable[0]?.appId || "";
  const valid =
    instanceId !== "" &&
    title.trim() !== "" &&
    /^[A-Za-z0-9_][A-Za-z0-9_.@-]{0,59}$/.test(username) &&
    password.length >= 8 &&
    /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email);

  return (
    <Section
      title="Installa WordPress"
      hint="Nyra crea il database, scarica l'ultima versione, la configura e applica le misure di sicurezza di base. La cartella del sito deve essere vuota."
    >
      <Problem text={error} />
      {instances && usable.length === 0 ? (
        <Warning>Serve MariaDB o MySQL: installane uno dall&apos;App Store.</Warning>
      ) : null}
      <form
        className="flex flex-col gap-4"
        onSubmit={(event) => {
          event.preventDefault();
          if (valid && !locked) {
            void send("install", { instanceId, title: title.trim(), username, password, email, locale });
          }
        }}
      >
        <div className="grid gap-4 sm:grid-cols-2">
          <div className="flex flex-col gap-2">
            <Label htmlFor="wp-title">Titolo del sito</Label>
            <Input id="wp-title" maxLength={200} value={title} onChange={(event) => setTitle(event.target.value)} />
          </div>
          <div className="flex flex-col gap-2">
            <Label htmlFor="wp-locale">Lingua</Label>
            <Select value={locale} onValueChange={setLocale}>
              <SelectTrigger id="wp-locale" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="it_IT">Italiano</SelectItem>
                <SelectItem value="en_US">Inglese</SelectItem>
                <SelectItem value="de_DE">Tedesco</SelectItem>
                <SelectItem value="fr_FR">Francese</SelectItem>
                <SelectItem value="es_ES">Spagnolo</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div className="flex flex-col gap-2">
            <Label htmlFor="wp-user">Nome dell&apos;amministratore</Label>
            <Input
              id="wp-user"
              autoComplete="off"
              placeholder="non usare admin"
              value={username}
              onChange={(event) => setUsername(event.target.value)}
            />
          </div>
          <div className="flex flex-col gap-2">
            <Label htmlFor="wp-email">La sua email</Label>
            <Input id="wp-email" type="email" value={email} onChange={(event) => setEmail(event.target.value)} />
          </div>
          <PasswordField id="wp-password" value={password} onChange={setPassword} />
          <div className="flex flex-col gap-2">
            <Label htmlFor="wp-instance">Database</Label>
            <Select value={instanceId} onValueChange={setChosen}>
              <SelectTrigger id="wp-instance" className="w-full">
                <SelectValue placeholder="Scegli" />
              </SelectTrigger>
              <SelectContent>
                {usable.map((item) => (
                  <SelectItem key={item.appId} value={item.appId}>
                    {item.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        </div>
        <p className="text-xs text-muted-foreground">
          Copia la password adesso: Nyra non la conserva. Potrai comunque entrare dal pannello con un clic
          e cambiarla.
        </p>
        <Button type="submit" className="self-start" disabled={!valid || locked}>
          <DownloadIcon data-icon="inline-start" />
          Installa WordPress
        </Button>
      </form>
    </Section>
  );
}

// --------------------------------------------------------------- panoramica

function Overview({ site, data, info, isAdmin, canOperate, locked, send }: Tools) {
  const [user, setUser] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const change = async (path: string, payload: object) => {
    setBusy(true);
    await send(path, payload);
    setBusy(false);
  };
  const login = async () => {
    // va aperta subito, o il browser la blocca come pubblicità
    const page = window.open("about:blank", "_blank");
    if (page) page.opener = null;
    setBusy(true);
    setError(null);
    const response = await apiFetch(`${API}/login`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ domain: site.domain, user: Number(user || info.admins[0]?.id) }),
    }).catch(() => null);
    const body = (await response?.json().catch(() => null)) as { url?: string; error?: string } | null;
    setBusy(false);
    if (response?.ok && body?.url && /^https?:\/\//.test(body.url) && page) page.location.replace(body.url);
    else {
      page?.close();
      setError(body?.error ?? (page ? "server non raggiungibile" : "il browser ha bloccato la finestra"));
    }
  };

  return (
    <Section
      title={
        <>
          {info.title || site.domain}
          <Badge variant="outline">WordPress {info.version}</Badge>
          {info.multisite ? <Badge variant="outline">rete di siti</Badge> : null}
          {info.maintenance ? <Badge variant="destructive">in manutenzione</Badge> : null}
        </>
      }
      hint={`${info.locale} · database ${info.database.name} · tabelle ${info.database.prefix}`}
    >
      {data.unlinked ? (
        <Warning>
          Il database di WordPress non è collegato a questo sito: collegalo dalla scheda Database per usare
          punti di ripristino e copie. Senza, gli aggiornamenti non possono tornare indietro.
        </Warning>
      ) : null}
      {info.home.includes(`//${site.domain}`) || site.aliases.some((name) => info.home.includes(`//${name}`)) ? null : (
        <Warning>WordPress usa l&apos;indirizzo {info.home}, che non è di questo sito.</Warning>
      )}
      {site.certificateReady && info.home.startsWith("http://") ? (
        <Warning>
          Il sito ha HTTPS ma WordPress usa ancora http://: cambia l&apos;indirizzo da Copie e ripristino.
        </Warning>
      ) : null}
      <div className="flex flex-wrap items-center gap-2">
        {isAdmin && info.admins.length > 0 ? (
          <>
            <Button size="sm" disabled={busy || locked} onClick={() => void login()}>
              <LogInIcon data-icon="inline-start" />
              Entra in WordPress
            </Button>
            {info.admins.length > 1 ? (
              <Select value={user || String(info.admins[0]?.id)} onValueChange={setUser}>
                <SelectTrigger size="sm" aria-label="Entra come">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {info.admins.map((admin) => (
                    <SelectItem key={admin.id} value={String(admin.id)}>
                      {admin.login}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            ) : null}
          </>
        ) : null}
        <Button size="sm" variant="outline" asChild>
          <a href={siteUrl(site)} target="_blank" rel="noreferrer">
            Apri il sito
          </a>
        </Button>
      </div>
      <Option
        label="Modalità manutenzione"
        hint="I visitatori vedono un avviso al posto del sito, e anche tu non puoi entrare nella bacheca."
        checked={info.maintenance}
        disabled={!canOperate || busy || locked}
        onChange={(enabled) => void change("maintenance", { enabled })}
      />
      <Option
        label="Visibile ai motori di ricerca"
        checked={info.indexing}
        disabled={!isAdmin || busy || locked}
        onChange={(indexing) => void change("settings", { indexing })}
      />
      <Problem text={error} />
    </Section>
  );
}

function Updates({ data, info, canOperate, isAdmin, locked, send }: Tools) {
  const found = wordPressUpdates(info);
  const [skipped, setSkipped] = useState<string[]>([]);
  const [point, setPoint] = useState(true);
  const [check, setCheck] = useState(true);
  const [busy, setBusy] = useState(false);
  const rows = [
    ...(info.core.minor
      ? [{ key: "core:minor", name: "WordPress, correzioni", from: info.version, to: info.core.minor }]
      : []),
    ...(info.core.major
      ? [{ key: "core:all", name: "WordPress, versione nuova", from: info.version, to: info.core.major }]
      : []),
    ...(["plugins", "themes"] as const).flatMap((kind) =>
      info[kind]
        .filter((item) => item.update !== null)
        .map((item) => ({
          key: `${kind}:${item.slug}`,
          name: `${item.name}${kind === "themes" ? " (tema)" : ""}`,
          from: item.version,
          to: item.update ?? "",
        })),
    ),
  ];
  const picked = (key: string) => rows.some((row) => row.key === key) && !skipped.includes(key);
  const payload = {
    core: picked("core:all") ? "all" : picked("core:minor") ? "minor" : "none",
    plugins: found.plugins.filter((slug) => picked(`plugins:${slug}`)),
    themes: found.themes.filter((slug) => picked(`themes:${slug}`)),
    point: point && !data.unlinked,
    check,
  };
  const chosen = rows.some((row) => picked(row.key));
  const act = async (path: string, body?: object) => {
    setBusy(true);
    await send(path, body);
    setBusy(false);
  };

  return (
    <Section
      title={
        <>
          Aggiornamenti
          <Badge variant={rows.length ? "default" : "secondary"}>
            {rows.length ? rows.length : "tutto aggiornato"}
          </Badge>
        </>
      }
      hint={data.checkedAt ? `Ultima ricerca: ${when(data.checkedAt)}.` : "Non ancora cercati da Nyra."}
    >
      {data.autoError ? (
        <Warning>L&apos;ultimo aggiornamento automatico non è riuscito: {data.autoError}</Warning>
      ) : null}
      {rows.length ? (
        <ul className="flex flex-col divide-y rounded-lg border">
          {rows.map((row) => (
            <li key={row.key} className="px-4 py-2.5">
              <Label className="font-normal">
                <Checkbox
                  checked={picked(row.key)}
                  disabled={!canOperate || locked}
                  onCheckedChange={(value) =>
                    setSkipped(value === true ? skipped.filter((key) => key !== row.key) : [...skipped, row.key])
                  }
                />
                <span className="min-w-0 flex-1 break-words">{row.name}</span>
                <span className="text-xs text-muted-foreground">
                  {row.from} → {row.to}
                </span>
              </Label>
            </li>
          ))}
        </ul>
      ) : null}
      {rows.length ? (
        <>
          <Option
            label="Crea prima un punto di ripristino"
            checked={point && !data.unlinked}
            disabled={data.unlinked}
            onChange={setPoint}
          />
          <Option
            label="Controlla le pagine dopo l'aggiornamento"
            hint={
              point && !data.unlinked
                ? "Se una pagina che funzionava si rompe, il sito torna da solo com'era prima."
                : "Senza punto di ripristino Nyra segnala il problema ma non può tornare indietro."
            }
            checked={check}
            onChange={setCheck}
          />
        </>
      ) : null}
      <div className="flex flex-wrap gap-2">
        {rows.length ? (
          <Button size="sm" disabled={!canOperate || locked || busy || !chosen} onClick={() => void act("update", payload)}>
            <DownloadIcon data-icon="inline-start" />
            Aggiorna
          </Button>
        ) : null}
        <Button
          size="sm"
          variant="outline"
          disabled={!canOperate || locked || busy}
          onClick={() => void act("refresh", { refresh: true })}
        >
          <RefreshCwIcon data-icon="inline-start" className={busy ? "animate-spin" : ""} />
          Cerca aggiornamenti
        </Button>
      </div>
      <Automatic auto={data.auto} info={info} disabled={!isAdmin || locked} send={send} />
    </Section>
  );
}

function Automatic({
  auto,
  info,
  disabled,
  send,
}: {
  auto: WordPressAuto;
  info: WordPressInfo;
  disabled: boolean;
  send: Tools["send"];
}) {
  const [busy, setBusy] = useState(false);
  const save = async (change: Partial<WordPressAuto>) => {
    setBusy(true);
    await send("settings", { auto: { ...auto, ...change } });
    setBusy(false);
  };
  const off = disabled || busy;
  return (
    <div className="flex flex-col gap-3 border-t pt-4">
      <Option
        label="Aggiornamenti automatici fatti da Nyra"
        hint={
          auto.managed
            ? "Tra le 2 e le 6 di notte, con punto di ripristino e controllo delle pagine."
            : info.updaterDisabled
              ? "Ora sono spenti anche quelli di WordPress."
              : "Ora se ne occupa WordPress, senza punti di ripristino."
        }
        checked={auto.managed}
        disabled={off}
        onChange={(managed) => void save({ managed })}
      />
      {auto.managed ? (
        <div className="flex flex-col gap-3 pl-4">
          <Label className="font-normal">
            WordPress
            <Select value={auto.core} disabled={off} onValueChange={(core) => void save({ core: core as WordPressAuto["core"] })}>
              <SelectTrigger size="sm">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="none">mai</SelectItem>
                <SelectItem value="minor">solo correzioni e sicurezza</SelectItem>
                <SelectItem value="all">tutte le versioni</SelectItem>
              </SelectContent>
            </Select>
          </Label>
          <Option label="Plugin" checked={auto.plugins} disabled={off} onChange={(plugins) => void save({ plugins })} />
          <Option label="Temi" checked={auto.themes} disabled={off} onChange={(themes) => void save({ themes })} />
        </div>
      ) : null}
    </div>
  );
}

// ------------------------------------------------------------- plugin e temi

type Found = { name: string; slug: string; version: string; rating: unknown; active_installs?: unknown };

function Extensions({ kind, ...tools }: Tools & { kind: "plugin" | "theme" }) {
  const { site, info, isAdmin, locked, send, ask } = tools;
  const list = kind === "plugin" ? info.plugins : info.themes;
  const [query, setQuery] = useState("");
  const [found, setFound] = useState<Found[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [searching, setSearching] = useState(false);
  const act = (action: string, slugs: string[], more = {}) => void send("extension", { kind, action, slugs, ...more });
  const search = async () => {
    setSearching(true);
    const params = new URLSearchParams({ domain: site.domain, kind, query: query.trim() });
    const read = await readJson<{ results: Found[] }>(`${API}/search?${params.toString()}`);
    setFound(read.data?.results ?? null);
    setError(read.error);
    setSearching(false);
  };
  const removable = (item: WordPressExtension) => !item.active && !item.parent;

  return (
    <Section title={<>{kind === "plugin" ? "Plugin" : "Temi"} <Badge variant="secondary">{list.length}</Badge></>}>
      {list.length ? (
        <ul className="flex flex-col divide-y rounded-lg border">
          {list.map((item) => (
            <li key={item.slug} className="flex flex-wrap items-center gap-2 px-4 py-2.5">
              <div className="flex min-w-0 flex-1 basis-48 flex-wrap items-center gap-2">
                <span className="text-sm break-words">{item.name || item.slug}</span>
                <span className="text-xs text-muted-foreground">{item.version}</span>
                {item.active ? <Badge variant="secondary">attivo</Badge> : null}
                {item.parent ? <Badge variant="outline">usato dal tema attivo</Badge> : null}
                {item.update ? <Badge>{item.update} disponibile</Badge> : null}
              </div>
              {isAdmin ? (
                <div className="flex gap-1">
                  {item.active ? (
                    kind === "plugin" ? (
                      <Button size="sm" variant="ghost" disabled={locked} onClick={() => act("deactivate", [item.slug])}>
                        Disattiva
                      </Button>
                    ) : null
                  ) : (
                    <Button size="sm" variant="ghost" disabled={locked} onClick={() => act("activate", [item.slug])}>
                      Attiva
                    </Button>
                  )}
                  {removable(item) ? (
                    <Button
                      size="icon-sm"
                      variant="ghost"
                      aria-label={`Elimina ${item.name}`}
                      disabled={locked}
                      onClick={() =>
                        ask({
                          title: `Eliminare ${item.name || item.slug}?`,
                          text:
                            kind === "plugin"
                              ? "Vengono tolti i suoi file e, se il plugin lo prevede, anche i suoi dati."
                              : "Vengono tolti i suoi file, comprese le modifiche fatte a mano.",
                          action: "Elimina",
                          run: () => act("delete", [item.slug]),
                        })
                      }
                    >
                      <Trash2Icon />
                    </Button>
                  ) : null}
                </div>
              ) : null}
            </li>
          ))}
        </ul>
      ) : (
        <p className="text-sm text-muted-foreground">Nessuno.</p>
      )}
      {isAdmin ? (
        <form
          className="flex gap-2"
          onSubmit={(event) => {
            event.preventDefault();
            if (query.trim()) void search();
          }}
        >
          <Input
            aria-label={kind === "plugin" ? "Cerca un plugin su WordPress.org" : "Cerca un tema su WordPress.org"}
            placeholder="Cerca su WordPress.org"
            maxLength={200}
            value={query}
            onChange={(event) => setQuery(event.target.value)}
          />
          <Button type="submit" variant="outline" disabled={searching || locked || !query.trim()}>
            <SearchIcon data-icon="inline-start" />
            Cerca
          </Button>
        </form>
      ) : null}
      {found ? (
        <ul className="flex max-h-96 flex-col divide-y overflow-y-auto rounded-lg border">
          {found.length === 0 ? <li className="px-4 py-3 text-sm text-muted-foreground">Nessun risultato.</li> : null}
          {found.map((item) => (
            <li key={item.slug} className="flex flex-wrap items-center gap-2 px-4 py-2.5">
              <div className="flex min-w-0 flex-1 basis-48 flex-col">
                <span className="text-sm break-words">{item.name}</span>
                <span className="text-xs text-muted-foreground">
                  {item.version}
                  {Number(item.rating) > 0 ? ` · voto ${Math.round(Number(item.rating))}/100` : ""}
                  {Number(item.active_installs) > 0
                    ? ` · oltre ${Number(item.active_installs).toLocaleString("it-IT")} siti`
                    : ""}
                </span>
              </div>
              {list.some((mine) => mine.slug === item.slug) ? (
                <Badge variant="secondary">installato</Badge>
              ) : (
                <>
                  <Button size="sm" variant="ghost" disabled={locked} onClick={() => act("install", [item.slug])}>
                    Installa
                  </Button>
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={locked}
                    onClick={() => act("install", [item.slug], { activate: true })}
                  >
                    <PlusIcon data-icon="inline-start" />
                    Installa e attiva
                  </Button>
                </>
              )}
            </li>
          ))}
        </ul>
      ) : null}
      <Problem text={error} />
    </Section>
  );
}

// ---------------------------------------------------------------- sicurezza

function Security({ data, isAdmin, locked, send, ask }: Tools) {
  const [chosen, setChosen] = useState<string[]>([]);
  const groups = [
    { title: "Consigliate", items: data.measures.filter((item) => item.basic) },
    { title: "Altre, da valutare", items: data.measures.filter((item) => !item.basic) },
  ];
  const toggle = (id: string, on: boolean) => setChosen(on ? [...chosen, id] : chosen.filter((item) => item !== id));
  const missing = data.measures.filter((item) => item.basic && !item.active).map((item) => item.id);
  const apply = (ids: string[]) => {
    const permanent = ids.filter((id) => !data.measures.find((item) => item.id === id)?.revert);
    const run = () => {
      setChosen([]);
      void send("security", { apply: ids });
    };
    if (permanent.length === 0) return run();
    ask({
      title: "Applicare queste misure?",
      text: `Non si possono togliere: ${permanent.map((id) => MEASURES[id]?.label ?? id).join("; ")}. Prima delle modifiche al database Nyra crea un punto di ripristino.`,
      action: "Applica",
      run,
    });
  };
  return (
    <Section
      title={
        <>
          Misure di sicurezza
          <Badge variant={missing.length ? "destructive" : "secondary"}>
            {missing.length ? `${missing.length} consigliate mancanti` : "quelle consigliate ci sono tutte"}
          </Badge>
        </>
      }
      hint="I blocchi li fa nginx davanti al sito: WordPress e i suoi plugin non possono toglierli."
    >
      {groups.map((group) => (
        <div key={group.title} className="flex flex-col gap-2">
          <h3 className="text-sm font-medium">{group.title}</h3>
          <ul className="flex flex-col divide-y rounded-lg border">
            {group.items.map((item) => (
              <li key={item.id} className="flex items-start gap-3 px-4 py-2.5">
                {item.active ? (
                  <ShieldCheckIcon aria-label="attiva" className="mt-0.5 size-4 shrink-0 text-emerald-600 dark:text-emerald-400" />
                ) : (
                  <Checkbox
                    className="mt-0.5"
                    aria-label={MEASURES[item.id]?.label ?? item.id}
                    checked={chosen.includes(item.id)}
                    disabled={!isAdmin || locked || item.problem !== ""}
                    onCheckedChange={(value) => toggle(item.id, value === true)}
                  />
                )}
                <div className="flex min-w-0 flex-1 flex-col">
                  <span className="text-sm">{MEASURES[item.id]?.label ?? item.id}</span>
                  <span className="text-xs text-muted-foreground">{item.problem || MEASURES[item.id]?.hint}</span>
                </div>
                {isAdmin && item.active && item.revert ? (
                  <Button size="sm" variant="ghost" disabled={locked} onClick={() => void send("security", { revert: [item.id] })}>
                    Togli
                  </Button>
                ) : null}
              </li>
            ))}
          </ul>
        </div>
      ))}
      {isAdmin ? (
        <div className="flex flex-wrap gap-2">
          <Button size="sm" disabled={locked || chosen.length === 0} onClick={() => apply(chosen)}>
            Applica le scelte
          </Button>
          {missing.length ? (
            <Button size="sm" variant="outline" disabled={locked} onClick={() => apply(missing)}>
              Applica tutte le consigliate
            </Button>
          ) : null}
        </div>
      ) : null}
      <p className="text-xs text-muted-foreground">
        Contro bot e attacchi c&apos;è anche il firewall applicativo, nella scheda WAF del sito.
      </p>
    </Section>
  );
}

function Protect({ data, isAdmin, locked, send }: Tools) {
  const [username, setUsername] = useState("ospite");
  const [password, setPassword] = useState(randomPassword);
  const [busy, setBusy] = useState(false);
  const save = async (payload: object) => {
    setBusy(true);
    await send("protect", payload);
    setBusy(false);
  };
  if (!isAdmin) return null;
  return (
    <Section
      title="Password sul sito"
      hint="Chi apre il sito deve scrivere nome e password prima di vedere qualsiasi pagina. Utile per un sito in costruzione."
    >
      {data.protectUser ? (
        <div className="flex flex-wrap items-center gap-3">
          <span className="text-sm">
            Attiva, con il nome <code>{data.protectUser}</code>.
          </span>
          <Button size="sm" variant="outline" disabled={busy || locked} onClick={() => void save({ username: null })}>
            Togli la password
          </Button>
        </div>
      ) : (
        <form
          className="grid items-start gap-4 sm:grid-cols-2"
          onSubmit={(event) => {
            event.preventDefault();
            void save({ username, password });
          }}
        >
          <div className="flex flex-col gap-2">
            <Label htmlFor="protect-user">Nome</Label>
            <Input id="protect-user" autoComplete="off" value={username} onChange={(event) => setUsername(event.target.value)} />
          </div>
          <PasswordField id="protect-password" value={password} onChange={setPassword} />
          <Button
            type="submit"
            size="sm"
            className="justify-self-start"
            disabled={busy || locked || password.length < 8 || !/^[A-Za-z0-9_][A-Za-z0-9_.@-]{0,59}$/.test(username)}
          >
            Proteggi il sito
          </Button>
        </form>
      )}
    </Section>
  );
}

function AdminPassword({ info, isAdmin, locked, send }: Tools) {
  const [user, setUser] = useState("");
  const [password, setPassword] = useState("");
  const [done, setDone] = useState(false);
  const [busy, setBusy] = useState(false);
  if (!isAdmin || info.admins.length === 0) return null;
  const id = user || String(info.admins[0]?.id);
  return (
    <Section title="Password degli amministratori" hint="Cambia la password di un amministratore di WordPress, che dovrà entrare di nuovo.">
      <form
        className="grid items-start gap-4 sm:grid-cols-2"
        onSubmit={(event) => {
          event.preventDefault();
          setBusy(true);
          void send("password", { user: Number(id), password }).then((result) => {
            setDone(result.error === null);
            setBusy(false);
          });
        }}
      >
        <div className="flex flex-col gap-2">
          <Label htmlFor="admin-user">Utente</Label>
          <Select value={id} onValueChange={setUser}>
            <SelectTrigger id="admin-user" className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {info.admins.map((admin) => (
                <SelectItem key={admin.id} value={String(admin.id)}>
                  {admin.login} ({admin.email})
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <PasswordField
          id="admin-password"
          value={password}
          onChange={(value) => {
            setPassword(value);
            setDone(false);
          }}
        />
        <div className="flex items-center gap-3">
          <Button type="submit" size="sm" disabled={busy || locked || password.length < 8}>
            Cambia password
          </Button>
          {done ? <span role="status" className="text-sm text-muted-foreground">Cambiata.</span> : null}
        </div>
      </form>
    </Section>
  );
}

// -------------------------------------------------------- copie e ripristino

function Points({ data, info, canOperate, isAdmin, locked, send, ask }: Tools) {
  return (
    <Section
      title="Punti di ripristino"
      hint="File e database insieme, tenuti tra i backup di Nyra. Restano gli ultimi cinque."
    >
      {data.points.length ? (
        <ul className="flex flex-col divide-y rounded-lg border">
          {data.points.map((point) => (
            <li key={point.id} className="flex flex-wrap items-center gap-2 px-4 py-2.5">
              <div className="flex min-w-0 flex-1 basis-48 flex-col">
                <span className="text-sm">{when(point.createdAt)}</span>
                <span className="text-xs text-muted-foreground">
                  {point.reason} · WordPress {point.version}
                </span>
              </div>
              <Button
                size="sm"
                variant="outline"
                disabled={!isAdmin || locked}
                onClick={() =>
                  ask({
                    title: `Tornare al ${when(point.createdAt)}?`,
                    text: "File e database del sito vengono sostituiti: articoli, ordini e commenti arrivati dopo spariscono. Prima Nyra salva lo stato attuale in un altro punto.",
                    action: "Ripristina",
                    run: () => void send("point", { action: "restore", id: point.id }),
                  })
                }
              >
                <ArchiveRestoreIcon data-icon="inline-start" />
                Ripristina
              </Button>
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label={`Elimina il punto del ${when(point.createdAt)}`}
                disabled={!isAdmin || locked}
                onClick={() =>
                  ask({
                    title: "Eliminare questo punto di ripristino?",
                    text: `Quello del ${when(point.createdAt)} non si potrà più recuperare.`,
                    action: "Elimina",
                    run: () => void send("point", { action: "delete", id: point.id }),
                  })
                }
              >
                <Trash2Icon />
              </Button>
            </li>
          ))}
        </ul>
      ) : (
        <p className="text-sm text-muted-foreground">Nessun punto di ripristino.</p>
      )}
      <Button
        size="sm"
        className="self-start"
        disabled={!canOperate || locked || data.unlinked}
        title={data.unlinked ? `Prima collega il database ${info.database.name}` : undefined}
        onClick={() => void send("point", { action: "create" })}
      >
        <PlusIcon data-icon="inline-start" />
        Crea un punto di ripristino
      </Button>
    </Section>
  );
}

function Copies({ site, data, info, isAdmin, locked, send, ask }: Tools) {
  const [clone, setClone] = useState(`prova.${site.domain}`);
  const [targets, setTargets] = useState<string[]>([]);
  const [target, setTarget] = useState("");
  const [files, setFiles] = useState(true);
  const [database, setDatabase] = useState(true);
  useEffect(() => {
    if (!isAdmin) return;
    void readJson<{ sites: Array<{ domain: string }> }>(`${API}/list`).then(({ data: list }) =>
      setTargets((list?.sites ?? []).map((item) => item.domain).filter((domain) => domain !== site.domain)),
    );
  }, [isAdmin, site.domain, data.jobId]);
  if (!isAdmin) return null;
  const off = locked || data.unlinked || info.multisite;
  const domain = clone.trim().toLowerCase();
  return (
    <>
      <Section
        title="Clona"
        hint="Crea un altro sito uguale, con il suo utente e il suo database: per provare modifiche senza rischi. I motori di ricerca non lo indicizzano."
      >
        <form
          className="flex gap-2"
          onSubmit={(event) => {
            event.preventDefault();
            if (domain) void send("copy", { target: domain, create: true });
          }}
        >
          <Input aria-label="Dominio della copia" className="font-mono" value={clone} onChange={(event) => setClone(event.target.value)} />
          <Button type="submit" disabled={off || !/^[a-z0-9-]+(\.[a-z0-9-]+)+$/.test(domain)}>
            <CopyIcon data-icon="inline-start" />
            Clona
          </Button>
        </form>
        <p className="text-xs text-muted-foreground">Il dominio deve puntare a questo server.</p>
      </Section>
      {targets.length ? (
        <Section
          title="Copia in un altro WordPress"
          hint="Ad esempio dalla copia di prova al sito vero. Il sito di arrivo tiene indirizzo, wp-config.php e password del database."
        >
          <Select value={target} onValueChange={setTarget}>
            <SelectTrigger aria-label="Sito di arrivo" className="w-full sm:w-80">
              <SelectValue placeholder="Sito di arrivo" />
            </SelectTrigger>
            <SelectContent>
              {targets.map((name) => (
                <SelectItem key={name} value={name}>
                  {name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Option label="File: temi, plugin, immagini" checked={files} onChange={setFiles} />
          <Option label="Database: contenuti, utenti, impostazioni" checked={database} onChange={setDatabase} />
          <Button
            size="sm"
            className="self-start"
            disabled={off || !target || (!files && !database)}
            onClick={() =>
              ask({
                title: `Sostituire ${target}?`,
                text: `${[files ? "I file" : "", database ? "il database" : ""].filter(Boolean).join(" e ")} di ${target} vengono sostituiti con quelli di ${site.domain}. Prima Nyra crea un punto di ripristino di ${target}, e se la copia non riesce lo ripristina.`,
                action: "Copia",
                run: () => void send("copy", { target, create: false, files, database }),
              })
            }
          >
            Copia
          </Button>
        </Section>
      ) : null}
      <Move site={site} info={info} disabled={off} send={send} />
    </>
  );
}

function Move({ site, info, disabled, send }: { site: Site; info: WordPressInfo; disabled: boolean; send: Tools["send"] }) {
  const [url, setUrl] = useState(siteUrl(site) + info.home.replace(/^https?:\/\/[^/]+/, "").replace(/\/$/, ""));
  return (
    <Section
      title="Indirizzo del sito"
      hint={`Ora è ${info.home}. Cambiandolo, Nyra corregge i collegamenti in tutto il database, dopo un punto di ripristino.`}
    >
      <form
        className="flex gap-2"
        onSubmit={(event) => {
          event.preventDefault();
          void send("move", { url: url.trim() });
        }}
      >
        <Input aria-label="Nuovo indirizzo" className="font-mono" value={url} onChange={(event) => setUrl(event.target.value)} />
        <Button type="submit" variant="outline" disabled={disabled || url.trim().replace(/\/$/, "") === info.home.replace(/\/$/, "")}>
          Cambia
        </Button>
      </form>
    </Section>
  );
}

// ---------------------------------------------------------------- strumenti

function Verify({ canOperate, isAdmin, locked, send, ask }: Tools) {
  return (
    <Section
      title="Controllo dei file"
      hint="Confronta WordPress e i plugin con gli originali di WordPress.org: trova file cambiati o aggiunti da un attacco."
    >
      <div className="flex flex-wrap gap-2">
        <Button size="sm" disabled={!canOperate || locked} onClick={() => void send("verify")}>
          Controlla
        </Button>
        {isAdmin ? (
          <Button
            size="sm"
            variant="outline"
            disabled={locked}
            onClick={() =>
              ask({
                title: "Rimettere i file originali di WordPress?",
                text: "Nyra riscarica la stessa versione e la scrive sopra. Plugin, temi, immagini e wp-config.php non si toccano.",
                action: "Rimetti",
                run: () => void send("verify", { repair: true }),
              })
            }
          >
            Rimetti i file originali
          </Button>
        ) : null}
      </div>
    </Section>
  );
}

const DEBUG: Array<{ key: keyof WordPressDebug; label: string; hint: string }> = [
  { key: "log", label: "Scrivi gli errori in un file", hint: "Fuori dalla cartella pubblica." },
  { key: "display", label: "Mostra gli errori nelle pagine", hint: "Li vedono anche i visitatori: mai su un sito pubblico." },
  { key: "scripts", label: "Usa gli script non compressi", hint: "SCRIPT_DEBUG" },
  { key: "queries", label: "Registra le query", hint: "SAVEQUERIES: rallenta il sito." },
];

function Settings({ site, data, info, isAdmin, locked, send }: Tools) {
  const [busy, setBusy] = useState(false);
  const [logs, setLogs] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  if (!isAdmin) return null;
  const off = busy || locked;
  const save = async (payload: object) => {
    setBusy(true);
    await send("settings", payload);
    setBusy(false);
  };
  const debug = (change: Partial<WordPressDebug>) => void save({ debug: { ...info.debug, ...change } });
  return (
    <>
      <Section title="Attività pianificate" hint="Di suo WordPress le esegue quando arriva una visita: rallentano la pagina, e senza visite non partono.">
        <Option
          label="Eseguile da Nyra ogni 5 minuti"
          hint={
            data.cron
              ? "Si vede e si regola nella scheda Cron."
              : info.cronDisabled
                ? "DISABLE_WP_CRON è già attivo nel sito, ma non se ne occupa Nyra."
                : undefined
          }
          checked={data.cron}
          disabled={off}
          onChange={(cron) => void save({ cron })}
        />
      </Section>
      <Section title="Debug">
        <Option label="Modalità debug" hint="WP_DEBUG" checked={info.debug.enabled} disabled={off} onChange={(enabled) => debug({ enabled })} />
        {info.debug.enabled
          ? DEBUG.map((item) => (
              <Option
                key={item.key}
                label={item.label}
                hint={item.hint}
                checked={info.debug[item.key]}
                disabled={off}
                onChange={(value) => debug({ [item.key]: value })}
              />
            ))
          : null}
        <Button
          size="sm"
          variant="outline"
          className="self-start"
          onClick={() =>
            void readJson<{ logs: string }>(`${API}/logs?domain=${encodeURIComponent(site.domain)}`).then((read) => {
              setLogs(read.data?.logs ?? null);
              setError(read.error);
            })
          }
        >
          {logs === null ? "Mostra il log" : "Aggiorna il log"}
        </Button>
        {logs === null ? null : (
          <pre className="max-h-96 overflow-auto rounded-lg bg-muted p-3 font-mono text-xs whitespace-pre-wrap">
            {logs || "Vuoto."}
          </pre>
        )}
        <Problem text={error} />
      </Section>
    </>
  );
}

function CommandLine({ isAdmin, locked, send }: Tools) {
  const [command, setCommand] = useState("");
  const typed = command.trim().replace(/^wp\s+/, "");
  if (!isAdmin) return null;
  return (
    <Section title="WP-CLI" hint="Esegue un comando nella cartella di WordPress con l'utente del sito. C'è anche nel terminale del sito.">
      <form
        className="flex items-center gap-2"
        onSubmit={(event) => {
          event.preventDefault();
          if (typed && !locked) void send("run", { command: typed });
        }}
      >
        <Label htmlFor="wp-cli" className="font-mono">
          wp
        </Label>
        <Input
          id="wp-cli"
          className="min-w-0 flex-1 font-mono"
          autoComplete="off"
          spellCheck={false}
          maxLength={1000}
          placeholder="cache flush"
          value={command}
          onChange={(event) => setCommand(event.target.value)}
        />
        <Button type="submit" disabled={locked || !typed}>
          <PlayIcon data-icon="inline-start" />
          Esegui
        </Button>
      </form>
    </Section>
  );
}

// -------------------------------------------------------------------- scheda

export function SiteWordPress({
  site,
  isAdmin,
  canOperate,
  onChanged,
}: {
  site: Site;
  isAdmin: boolean;
  canOperate: boolean;
  /** Il sito stesso è cambiato: database collegati, regole. */
  onChanged: () => void;
}) {
  const [data, setData] = useState<WordPressData | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const [message, setMessage] = useState<PostResult | null>(null);
  const [job, setJob] = useState<string | null>(null);
  const [open, setOpen] = useState(false);
  const [question, setQuestion] = useState<Ask | null>(null);

  const load = useCallback(async () => {
    const read = await readWordPress(site.domain);
    if (read.data) setData(read.data);
    setFailure(read.error);
  }, [site.domain]);
  useEffect(() => void load(), [load, site.phpVersion, site.engine, site.enabled]);
  // un'operazione lanciata prima, o da un altro: si rilegge finché non finisce
  const running = data?.jobId ?? null;
  useEffect(() => {
    if (!running) return;
    const interval = setInterval(() => void load(), 3000);
    return () => clearInterval(interval);
  }, [running, load]);

  const send: Tools["send"] = async (path, payload = {}) => {
    const result = await post(`${API}/${path}`, { domain: site.domain, ...payload });
    setMessage(result);
    if (result.jobId) {
      setJob(result.jobId);
      setOpen(true);
    }
    await load();
    return result;
  };

  if (!data) {
    return failure ? <Problem text={failure} /> : <p className="text-sm text-muted-foreground">Leggo WordPress…</p>;
  }
  const locked = running !== null;
  const { info } = data;
  const tools = info ? { site, data, info, isAdmin, canOperate, locked, send, ask: setQuestion } : null;

  return (
    <div className="flex flex-col gap-4">
      {data.problem ? <Warning>{data.problem}</Warning> : null}
      {running ? (
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-sm text-muted-foreground">Un&apos;operazione è in corso.</span>
          {canOperate ? (
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                setJob(running);
                setOpen(true);
              }}
            >
              <ScrollTextIcon data-icon="inline-start" />
              Apri il log
            </Button>
          ) : null}
        </div>
      ) : null}
      <Problem text={message?.error ?? failure} />
      {message?.warning ? <Warning>{message.warning}</Warning> : null}

      {data.problem === null && data.path === null ? (
        isAdmin ? (
          <Install site={site} locked={locked} send={send} />
        ) : (
          <p className="text-sm text-muted-foreground">In questo sito non c&apos;è WordPress.</p>
        )
      ) : null}

      {data.path !== null && !info && !locked ? (
        <Section title={`WordPress ${data.version}`} hint="I file ci sono, ma WordPress non risponde.">
          <Problem text={data.error} />
          {data.points.length ? (
            <p className="text-sm text-muted-foreground">Puoi tornare a un punto di ripristino:</p>
          ) : null}
          <ul className="flex flex-col gap-2">
            {data.points.map((point) => (
              <li key={point.id}>
                <Button
                  size="sm"
                  variant="outline"
                  disabled={!isAdmin}
                  onClick={() =>
                    setQuestion({
                      title: `Tornare al ${when(point.createdAt)}?`,
                      text: "File e database del sito vengono sostituiti.",
                      action: "Ripristina",
                      run: () => void send("point", { action: "restore", id: point.id }),
                    })
                  }
                >
                  {when(point.createdAt)}, {point.reason}
                </Button>
              </li>
            ))}
          </ul>
        </Section>
      ) : null}

      {tools ? (
        <Tabs defaultValue="overview" className="gap-4">
          <TabsList className="h-auto! flex-wrap justify-start">
            <TabsTrigger value="overview">Panoramica</TabsTrigger>
            <TabsTrigger value="extensions">Plugin e temi</TabsTrigger>
            <TabsTrigger value="security">Sicurezza</TabsTrigger>
            <TabsTrigger value="copies">Copie e ripristino</TabsTrigger>
            <TabsTrigger value="tools">Strumenti</TabsTrigger>
          </TabsList>
          <TabsContent value="overview" className="flex flex-col gap-4">
            <Overview {...tools} />
            <Updates {...tools} />
          </TabsContent>
          <TabsContent value="extensions" className="flex flex-col gap-4">
            <Extensions kind="plugin" {...tools} />
            <Extensions kind="theme" {...tools} />
          </TabsContent>
          <TabsContent value="security" className="flex flex-col gap-4">
            <Security {...tools} />
            <Protect {...tools} />
            <AdminPassword {...tools} />
          </TabsContent>
          <TabsContent value="copies" className="flex flex-col gap-4">
            <Points {...tools} />
            <Copies {...tools} />
          </TabsContent>
          <TabsContent value="tools" className="flex flex-col gap-4">
            <Verify {...tools} />
            <Settings {...tools} />
            <CommandLine {...tools} />
          </TabsContent>
        </Tabs>
      ) : null}

      <AlertDialog open={question !== null} onOpenChange={(value) => (value ? null : setQuestion(null))}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{question?.title}</AlertDialogTitle>
            <AlertDialogDescription>{question?.text}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                question?.run();
                setQuestion(null);
              }}
            >
              {question?.action}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <JobLogDialog
        open={open}
        onOpenChange={setOpen}
        jobId={job}
        title={`WordPress — ${site.domain}`}
        pollPath={`${API}/job`}
        onSettled={() => {
          void load();
          onChanged();
        }}
      />
    </div>
  );
}
