import { useEffect, useState } from "react";
import { Link } from "react-router";
import { FileTextIcon, HexagonIcon, NetworkIcon, FileCode2Icon } from "lucide-react";
import { Button } from "~/components/ui/button";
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
  ENGINES,
  REWRITES,
  WORKERS,
  cleanPublicDir,
  engineAllowed,
  nginxServesFiles,
  ownPhp,
  phpChoices,
  publicDirAllowed,
  publicDirValid,
  publishedPhp,
  usesEngine,
  type Site,
  type SiteEngine,
  type SiteKind,
  type SiteOptions,
  type SiteRewrite,
  type SiteSettings,
  type SiteWorker,
} from "~/lib/sites";
import { cn } from "~/lib/utils";

/** Come viene servito il sito, mentre lo si modifica. */
export type Backend = {
  kind: SiteKind;
  engine: SiteEngine;
  publicDir: string;
  rewrite: SiteRewrite;
  worker: SiteWorker;
  phpVersion: string;
  nodeVersion: string;
  startCommand: string;
  proxyPort: string;
};

export function initialBackend(options: SiteOptions, site?: Site): Backend {
  return {
    kind: site?.kind ?? (options.phpVersions.length > 0 ? "php" : "static"),
    engine: site?.engine ?? "nginx",
    publicDir: site?.publicDir ?? "",
    rewrite: site?.rewrite ?? "default",
    worker: site?.worker ?? "none",
    phpVersion: site?.phpVersion ?? options.phpVersions[0] ?? "",
    nodeVersion: site?.nodeVersion ?? options.nodeVersions[0] ?? "",
    startCommand: site?.startCommand ?? "node server.js",
    // quella di un sito Node.js la sceglie Nyra
    proxyPort: site?.kind === "proxy" ? String(site.proxyPort ?? "") : "",
  };
}

/** Il web server scelto, se vale per questo tipo di sito. */
const engineOf = ({ kind, engine }: Backend): SiteEngine =>
  usesEngine(kind) && engineAllowed(engine, kind) ? engine : "nginx";

/** Cambiando tipo di sito la regola scelta prima può non valere più. */
const rewriteOf = ({ kind, rewrite }: Backend): SiteRewrite =>
  REWRITES[kind]?.some((item) => item.value === rewrite) ? rewrite : "default";

export function backendSettings(
  backend: Backend,
): Pick<
  SiteSettings,
  | "kind"
  | "engine"
  | "publicDir"
  | "rewrite"
  | "worker"
  | "phpVersion"
  | "nodeVersion"
  | "startCommand"
  | "proxyPort"
> {
  const { kind } = backend;
  const engine = engineOf(backend);
  return {
    kind,
    engine,
    publicDir: usesEngine(kind) ? cleanPublicDir(backend.publicDir) : "",
    rewrite: rewriteOf(backend),
    worker: engine === "frankenphp" ? backend.worker : "none",
    phpVersion: kind === "php" ? backend.phpVersion : null,
    nodeVersion: kind === "node" ? backend.nodeVersion : null,
    startCommand: kind === "node" ? backend.startCommand.trim() : null,
    proxyPort: kind === "proxy" ? Number(backend.proxyPort) : null,
  };
}

export function backendValid(backend: Backend): boolean {
  if (usesEngine(backend.kind)) {
    if (!publicDirValid(backend.publicDir)) return false;
    if (!publicDirAllowed(backend.engine) && cleanPublicDir(backend.publicDir) !== "") return false;
  }
  if (backend.kind === "php") return backend.phpVersion !== "";
  if (backend.kind === "node") {
    return backend.nodeVersion !== "" && backend.startCommand.trim() !== "";
  }
  if (backend.kind === "proxy") {
    const port = Number(backend.proxyPort);
    return Number.isInteger(port) && port >= 1 && port <= 65535;
  }
  return true;
}

const KINDS: Array<{ value: SiteKind; label: string; hint: string; icon: React.ReactNode }> = [
  { value: "php", label: "PHP", hint: "WordPress, Laravel…", icon: <FileCode2Icon /> },
  { value: "static", label: "Statico", hint: "Solo file", icon: <FileTextIcon /> },
  { value: "node", label: "Node.js", hint: "App avviata da Nyra", icon: <HexagonIcon /> },
  { value: "proxy", label: "Reverse proxy", hint: "App già in ascolto", icon: <NetworkIcon /> },
];

function StoreLink({ children }: { children: React.ReactNode }) {
  return (
    <p className="text-xs text-muted-foreground">
      {children}
      <Link to="/apps" className="font-medium underline underline-offset-4">
        App Store
      </Link>
      .
    </p>
  );
}

function VersionSelect({
  id,
  label,
  product,
  value,
  installed,
  choices = installed,
  downloads = false,
  onChange,
}: {
  id: string;
  label: string;
  product: string;
  value: string;
  installed: string[];
  /** quelle da proporre, se non sono solo quelle installate */
  choices?: string[];
  /** ciò che manca lo scarica Nyra al salvataggio */
  downloads?: boolean;
  onChange: (value: string) => void;
}) {
  // una versione tolta nel frattempo resta visibile
  const versions = [...new Set([...choices, ...(value ? [value] : [])])];
  return (
    <div className="flex flex-col gap-2">
      <Label htmlFor={id}>{label}</Label>
      <Select value={value} onValueChange={onChange} disabled={versions.length === 0}>
        <SelectTrigger id={id} className="w-full">
          <SelectValue placeholder={versions.length === 0 ? "Nessuna versione installata" : "Scegli una versione"} />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            {versions.map((version) => (
              <SelectItem key={version} value={version}>
                {product} {version}
                {installed.includes(version) ? "" : downloads ? " (da scaricare)" : " (non installato)"}
              </SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>
      {downloads && value !== "" && !installed.includes(value) ? (
        <p className="text-xs text-muted-foreground">
          Salvando, Nyra scarica {product} {value}: può volerci qualche minuto.
        </p>
      ) : null}
      <StoreLink>
        {versions.length === 0 ? `Per usarlo installa ${product} dall'` : "Altre versioni nell'"}
      </StoreLink>
    </div>
  );
}

function EngineField({
  value,
  kind,
  installed,
  onChange,
}: {
  value: SiteEngine;
  kind: SiteKind;
  installed: SiteEngine[];
  onChange: (value: SiteEngine) => void;
}) {
  const available = (engine: SiteEngine) => engine === "nginx" || installed.includes(engine);
  return (
    <div className="flex flex-col gap-2">
      <Label htmlFor="site-engine">Web server</Label>
      <Select value={value} onValueChange={(next) => onChange(next as SiteEngine)}>
        <SelectTrigger id="site-engine" className="w-full">
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            {ENGINES.filter((item) => engineAllowed(item.value, kind)).map((item) => (
              <SelectItem key={item.value} value={item.value} disabled={!available(item.value)}>
                {item.label}
                {available(item.value) ? "" : " (non installato)"}
              </SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>
      <p className="text-xs text-muted-foreground">
        {ENGINES.find((item) => item.value === value)?.hint}
      </p>
      {ENGINES.every((item) => item.value === "frankenphp" || available(item.value)) ? null : (
        <StoreLink>Apache e OpenLiteSpeed si installano dall&apos;</StoreLink>
      )}
    </div>
  );
}

/** Cartella pubblica, regole di riscrittura e web server: solo per i siti che
 * servono file. */
export function ServingFields({
  value,
  installed,
  onChange,
}: {
  value: Backend;
  installed: SiteEngine[];
  onChange: (value: Backend) => void;
}) {
  const rules = REWRITES[value.kind] ?? [];
  const rewrite = rewriteOf(value);
  const engine = engineOf(value);
  const dir = cleanPublicDir(value.publicDir);
  return (
    <>
      <div className="flex flex-col gap-2">
        <Label htmlFor="site-public-dir">Cartella pubblica</Label>
        <div className="flex gap-2">
          <Input
            id="site-public-dir"
            className="font-mono"
            autoComplete="off"
            spellCheck={false}
            placeholder="tutta la cartella del sito"
            value={value.publicDir}
            onChange={(event) => onChange({ ...value, publicDir: event.target.value })}
          />
          {["public", "web"].map((name) => (
            <Button
              key={name}
              type="button"
              variant="outline"
              aria-pressed={dir === name}
              onClick={() => onChange({ ...value, publicDir: name })}
            >
              {name}
            </Button>
          ))}
        </div>
        {dir !== "" && !publicDirAllowed(value.engine) ? (
          <p className="text-xs text-destructive">
            Con OpenLiteSpeed non si può usare, perché un sito potrebbe arrivare ai file degli altri.
            Scegli solo nginx o Apache, oppure lascia vuoto.
          </p>
        ) : publicDirValid(value.publicDir) ? (
          <p className="text-xs text-muted-foreground">
            {dir === ""
              ? "Laravel e Symfony vogliono public, Drupal di solito web: il resto dei file non deve essere raggiungibile dal web."
              : `Dal web si vede solo ${dir}: il resto del sito resta privato.`}
          </p>
        ) : (
          <p className="text-xs text-destructive">
            Scrivi una sottocartella del sito, come public: solo lettere senza accenti, cifre, - _ .
            e /.
          </p>
        )}
      </div>
      <EngineField
        value={engine}
        kind={value.kind}
        installed={installed}
        onChange={(engine) => onChange({ ...value, engine })}
      />
      {engine === "frankenphp" ? (
        <div className="flex flex-col gap-2">
          <Label htmlFor="site-worker">Tieni l&apos;app in memoria (worker)</Label>
          <Select
            value={value.worker}
            onValueChange={(next) => onChange({ ...value, worker: next as SiteWorker })}
          >
            <SelectTrigger id="site-worker" className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {WORKERS.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
          <p className="text-xs text-muted-foreground">
            {WORKERS.find((item) => item.value === value.worker)?.hint}
          </p>
          {value.worker !== "none" ? (
            <p className="text-xs text-muted-foreground">
              Dopo aver cambiato i file va riavviata: con Git lo fa Nyra, altrimenti usa Riavvia app.
              La cartella pubblica deve essere quella del progetto, di solito public.
            </p>
          ) : null}
        </div>
      ) : null}
      {nginxServesFiles(engine) ? (
        <div className="flex flex-col gap-2">
          <Label htmlFor="site-rewrite">Regole di riscrittura</Label>
          <Select
            value={rewrite}
            onValueChange={(next) => onChange({ ...value, rewrite: next as SiteRewrite })}
          >
            <SelectTrigger id="site-rewrite" className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {rules.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
          <p className="text-xs text-muted-foreground">
            {rules.find((item) => item.value === rewrite)?.hint}
          </p>
        </div>
      ) : (
        <p className="text-xs text-muted-foreground">
          Le regole di riscrittura sono quelle del file .htaccess del sito.
        </p>
      )}
    </>
  );
}

/** Tipo di sito e ciò che serve a quel tipo; il resto è in ServingFields. */
export function BackendFields({
  value,
  options,
  site,
  onChange,
}: {
  value: Backend;
  options: SiteOptions;
  site?: Site;
  onChange: (value: Backend) => void;
}) {
  const set = (change: Partial<Backend>) => onChange({ ...value, ...change });
  const own = ownPhp(value);
  const app = own?.app;
  const [published, setPublished] = useState<string[]>([]);
  useEffect(() => {
    if (!app) return;
    let current = true;
    setPublished([]);
    // senza l'elenco restano le versioni già installate
    publishedPhp(app).then((versions) => current && setPublished(versions), () => {});
    return () => {
      current = false;
    };
  }, [app]);
  return (
    <>
      <fieldset className="flex flex-col gap-2">
        <legend className="mb-2 text-sm font-medium">Tipo di sito</legend>
        <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
          {KINDS.map((item) => (
            <label
              key={item.value}
              className={cn(
                "flex cursor-pointer flex-col gap-1 rounded-lg border p-3 text-sm transition-colors hover:bg-muted/50 has-focus-visible:ring-3 has-focus-visible:ring-ring/50 [&_svg]:size-4",
                value.kind === item.value && "border-primary bg-primary/5",
              )}
            >
              <input
                type="radio"
                name="site-kind"
                className="sr-only"
                checked={value.kind === item.value}
                onChange={() => set({ kind: item.value })}
              />
              <span className="flex items-center gap-2 font-medium">
                {item.icon}
                {item.label}
              </span>
              <span className="text-xs text-muted-foreground">{item.hint}</span>
            </label>
          ))}
        </div>
      </fieldset>

      {value.kind === "php" ? (
        <VersionSelect
          id="site-php"
          label="Versione PHP"
          product={own?.name ?? "PHP"}
          value={value.phpVersion}
          installed={options[own?.installed ?? "phpVersions"]}
          choices={phpChoices(value.engine, options, published)}
          downloads={own !== null}
          onChange={(phpVersion) => set({ phpVersion })}
        />
      ) : null}

      {value.kind === "node" ? (
        <>
          <VersionSelect
            id="site-node"
            label="Versione Node.js"
            product="Node.js"
            value={value.nodeVersion}
            installed={options.nodeVersions}
            onChange={(nodeVersion) => set({ nodeVersion })}
          />
          <div className="flex flex-col gap-2">
            <Label htmlFor="site-command">Comando di avvio</Label>
            <Input
              id="site-command"
              autoComplete="off"
              spellCheck={false}
              className="font-mono"
              maxLength={1000}
              value={value.startCommand}
              onChange={(event) => set({ startCommand: event.target.value })}
            />
            <p className="text-xs text-muted-foreground">
              Parte nella cartella del sito. Per installare anche le dipendenze a ogni avvio:{" "}
              <code>npm install &amp;&amp; npm start</code>.
            </p>
            <p className="text-xs text-muted-foreground">
              L&apos;app deve ascoltare sulla porta <code>PORT</code> e sull&apos;indirizzo{" "}
              <code>HOST</code>, che riceve da Nyra
              {site?.kind === "node" ? ` (porta ${site.proxyPort})` : ""}. Password e chiavi vanno in
              un file <code>.env</code> del sito, non nel comando.
            </p>
          </div>
        </>
      ) : null}

      {value.kind === "proxy" ? (
        <div className="flex flex-col gap-2">
          <Label htmlFor="site-port">Porta dell&apos;app (su 127.0.0.1)</Label>
          <Input
            id="site-port"
            type="number"
            min={1}
            max={65535}
            placeholder="es. 3000"
            value={value.proxyPort}
            onChange={(event) => set({ proxyPort: event.target.value })}
          />
          <p className="text-xs text-muted-foreground">
            Per un&apos;app già in ascolto su questo server, che Nyra non avvia né controlla.
          </p>
        </div>
      ) : null}
    </>
  );
}
