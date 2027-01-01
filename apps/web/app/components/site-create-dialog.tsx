import { useEffect, useRef, useState } from "react";
import { Link } from "react-router";
import {
  ChevronRightIcon,
  DatabaseIcon,
  ExternalLinkIcon,
  FolderIcon,
  LinkIcon,
  PlusIcon,
  SettingsIcon,
  XIcon,
} from "lucide-react";
import {
  CredentialsList,
  DATABASE_NAME,
  PASSWORD,
  PasswordField,
  USERNAME,
  randomPassword,
  type Credentials,
} from "~/components/db-dialogs";
import { GitAccessFields, GitDeployFields, GitUnavailable, WebhookBox } from "~/components/git-fields";
import { JobLogDialog } from "~/components/job-log-dialog";
import {
  BackendFields,
  ServingFields,
  backendSettings,
  backendValid,
  initialBackend,
} from "~/components/site-backend-fields";
import { Button } from "~/components/ui/button";
import { Checkbox } from "~/components/ui/checkbox";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "~/components/ui/collapsible";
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
import { Textarea } from "~/components/ui/textarea";
import {
  linkableDatabases,
  nameTaken,
  suggestDatabaseName,
  usableInstances,
  useDatabaseInstances,
} from "~/lib/databases";
import {
  draftProblem,
  loadGit,
  newDraft,
  postGit,
  savePayload,
  webhookUrl,
  type GitDraft,
  type SiteGit,
} from "~/lib/git";
import {
  domainsProblem,
  ownPhp,
  parseDomains,
  post,
  saveSite,
  siteFilesUrl,
  sitePageUrl,
  siteUrl,
  usesEngine,
  type Site,
  type SiteDatabase,
  type SiteOptions,
} from "~/lib/sites";
import type { DbInstance } from "~/routes/database";

/** Un database da creare. Con null il nome segue il dominio e l'utente il nome. */
type NewDatabase = {
  key: number;
  instanceId: string;
  name: string | null;
  username: string | null;
  password: string;
};

type Outcome = {
  domain: string;
  credentials: Credentials[];
  linked: string[];
  /** ciò che non è riuscito dopo aver creato il sito */
  problems: string[];
  warning: string | null;
  jobId: string | null;
  /** il primo deploy, e l'indirizzo da dare a GitHub */
  git: { jobId: string | null; webhook: string | null; url: string } | null;
};

type ResolvedDatabase = {
  key: number;
  instance: DbInstance;
  name: string;
  username: string;
  password: string;
  problem: string | null;
};

/** Riempie i nomi lasciati in automatico e controlla quelli scritti a mano. */
function resolveDatabases(
  rows: NewDatabase[],
  instances: DbInstance[],
  domain: string,
): ResolvedDatabase[] {
  const out: ResolvedDatabase[] = [];
  for (const row of rows) {
    const instance = instances.find((item) => item.appId === row.instanceId);
    if (!instance) continue;
    // quelli scritti a mano anche più sotto: il suggerimento non deve ripeterli
    const typed = rows
      .filter((item) => item !== row && item.instanceId === row.instanceId)
      .flatMap((item) => [item.name, item.username])
      .filter((item) => item !== null);
    const before = out.filter((item) => item.instance === instance);
    const name =
      row.name ??
      suggestDatabaseName(domain, instance, [
        ...typed,
        ...before.flatMap((item) => [item.name, item.username]),
      ]);
    const username = row.username ?? name.slice(0, 32);
    const repeated = (field: "name" | "username", value: string) =>
      before.some((item) => item[field].toLowerCase() === value.toLowerCase());
    let problem: string | null = null;
    if (name === "") {
      // in automatico manca solo il dominio
      problem = row.name === null ? "" : "Scrivi il nome del database.";
    } else if (!DATABASE_NAME.test(name)) {
      problem = "Nome del database: solo lettere senza accenti, cifre, - e _ (massimo 63).";
    } else if (!USERNAME.test(username)) {
      problem = "Nome utente: solo lettere senza accenti, cifre, - e _ (massimo 32).";
    } else if (
      repeated("name", name) ||
      instance.databases.some((item) => item.name.toLowerCase() === name.toLowerCase())
    ) {
      problem = `Il database ${name} esiste già in ${instance.name}.`;
    } else if (repeated("username", username) || nameTaken({ ...instance, databases: [] }, username)) {
      problem = `L'utente ${username} esiste già in ${instance.name}.`;
    } else if (!PASSWORD.test(row.password)) {
      problem = "La password deve avere da 8 a 128 caratteri.";
    }
    out.push({ key: row.key, instance, name, username, password: row.password, problem });
  }
  return out;
}

export function SiteCreateDialog({
  sites,
  options,
  nginxPending,
  onClose,
  onCreated,
}: {
  sites: Site[];
  options: SiteOptions;
  nginxPending: boolean;
  onClose: () => void;
  /** Il sito c'è: l'elenco va aggiornato. La finestra resta aperta. */
  onCreated: () => void;
}) {
  const [domainText, setDomainText] = useState("");
  const [backend, setBackend] = useState(() => initialBackend(options));
  const [newDatabases, setNewDatabases] = useState<NewDatabase[]>([]);
  const [linked, setLinked] = useState<SiteDatabase[]>([]);
  const [letsencrypt, setLetsencrypt] = useState(false);
  const [email, setEmail] = useState("");
  const [manual, setManual] = useState(false);
  const [certPath, setCertPath] = useState("");
  const [keyPath, setKeyPath] = useState("");
  const [progress, setProgress] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [outcome, setOutcome] = useState<Outcome | null>(null);
  const [jobOpen, setJobOpen] = useState(false);
  const [git, setGit] = useState<GitDraft | null>(null);
  const [gitStatus, setGitStatus] = useState<SiteGit | null>(null);
  const [gitError, setGitError] = useState<string | null>(null);
  const [deployOpen, setDeployOpen] = useState(false);
  const nextKey = useRef(0);
  const { instances, error: instancesError } = useDatabaseInstances();

  const checkGit = async () => {
    const result = await loadGit();
    setGitStatus(result.data);
    setGitError(result.error);
  };
  const wantsGit = git !== null;
  useEffect(() => {
    if (wantsGit) void checkGit();
  }, [wantsGit]);
  // un reverse proxy non ha file da pubblicare
  const repository = backend.kind === "proxy" ? null : git;
  const gitProblem = repository ? draftProblem(repository) : null;
  const changeGit = (change: Partial<GitDraft>) =>
    setGit((current) => (current ? { ...current, ...change } : current));

  const domains = parseDomains(domainText);
  const [domain = "", ...aliases] = domains;
  const usable = usableInstances(instances ?? []);
  const databases = resolveDatabases(newDatabases, usable, domain);
  const linkable = linkableDatabases(instances ?? [], linked);
  const domainError =
    domainsProblem(domains, aliases) ??
    (sites.some((site) => site.domain === domain) ? `${domain} esiste già.` : null);
  const www = `www.${domain}`;
  const suggestWww =
    domain.includes(".") && !domain.startsWith("www.") && !domains.includes(www) && !domainError;
  const busy = progress !== null;
  const valid =
    domain !== "" &&
    domainError === null &&
    backendValid(backend) &&
    (repository === null || (gitStatus?.supported === true && gitProblem === null)) &&
    databases.every((item) => item.problem === null) &&
    (!manual || (certPath.trim() !== "" && keyPath.trim() !== ""));

  const changeDatabase = (key: number, change: Partial<NewDatabase>) =>
    setNewDatabases((rows) => rows.map((row) => (row.key === key ? { ...row, ...change } : row)));

  const create = async () => {
    setError(null);
    const serving = backendSettings(backend);
    const own = ownPhp(serving);
    const missing = own !== null && !options[own.installed].includes(serving.phpVersion ?? "");
    setProgress(missing ? `Scarico ${own.name} ${serving.phpVersion} e creo il sito…` : "Creo il sito…");
    const created = await saveSite("create", {
      domain,
      aliases,
      ...serving,
      ssl: {
        mode: manual ? "manual" : letsencrypt ? "letsencrypt" : "none",
        certPath: manual ? certPath.trim() : null,
        keyPath: manual ? keyPath.trim() : null,
        redirectHttp: true,
        letsencryptEmail: !manual && letsencrypt ? email.trim() || null : null,
      },
    });
    if (created.error) {
      setError(created.error);
      setProgress(null);
      return;
    }
    // da qui il sito c'è: ciò che non riesce si segnala e si ritenta dalla sua pagina
    const result: Outcome = {
      domain,
      credentials: [],
      linked: [],
      problems: [],
      warning: created.warning,
      jobId: null,
      git: null,
    };
    const link = async (instanceId: string, name: string) => {
      const { error } = await post("/api/sites/databases/link", { domain, instanceId, name });
      if (error) result.problems.push(`Il database ${name} non è stato collegato al sito: ${error}`);
      else result.linked.push(name);
    };
    for (const { instance, name, username, password } of databases) {
      setProgress(`Creo il database ${name}…`);
      const { error } = await post("/api/db/databases/create", {
        instanceId: instance.appId,
        name,
        username,
        password,
      });
      if (error) {
        result.problems.push(`Il database ${name} non è stato creato: ${error}`);
        continue;
      }
      result.credentials.push({ instance, username, password, database: name });
      await link(instance.appId, name);
    }
    for (const item of linked) {
      setProgress(`Collego il database ${item.name}…`);
      await link(item.instanceId, item.name);
    }
    if (repository) {
      setProgress("Collego la repository…");
      const saved = await postGit<{ jobId: string | null }>(
        "save",
        savePayload(domain, repository, true),
      );
      if (saved.data) {
        const token = (await loadGit(domain)).data?.repositories[0]?.webhookToken;
        result.git = {
          jobId: saved.data.jobId,
          webhook: token && repository.mode !== "off" ? webhookUrl(token) : null,
          url: repository.url,
        };
      } else {
        result.problems.push(`La repository non è stata collegata: ${saved.error}`);
      }
    }
    if (letsencrypt && !manual) {
      setProgress("Chiedo il certificato…");
      const issued = await post("/api/sites/ssl-issue", { domain, email: email.trim() || null });
      if (issued.error) result.problems.push(`Il certificato non è stato chiesto: ${issued.error}`);
      result.jobId = issued.jobId;
    }
    setProgress(null);
    setOutcome(result);
    onCreated();
  };

  if (outcome) {
    const site = sites.find((item) => item.domain === outcome.domain);
    const filesUrl = site ? siteFilesUrl(site) : null;
    const linkedOnly = outcome.linked.filter(
      (name) => !outcome.credentials.some((item) => item.database === name),
    );
    return (
      <Dialog open onOpenChange={(open) => !open && onClose()}>
        <DialogContent
          className="max-h-[90vh] overflow-y-auto sm:max-w-xl"
          // un clic fuori farebbe perdere le password
          onInteractOutside={(event) => event.preventDefault()}
        >
          <DialogHeader>
            <DialogTitle>{outcome.domain} è pronto</DialogTitle>
            <DialogDescription>
              {outcome.credentials.length > 0
                ? "Copia le password adesso: Nyra non le conserva e non potrà mostrarle di nuovo. Se le perdi, ne imposti altre."
                : outcome.git
                  ? "Il primo deploy è partito."
                  : "Ora puoi caricare i file del sito."}
            </DialogDescription>
          </DialogHeader>
          {outcome.problems.length > 0 ? (
            <div
              role="alert"
              className="flex flex-col gap-1 rounded-lg border border-destructive/50 bg-destructive/10 px-4 py-3 text-sm whitespace-pre-wrap text-destructive"
            >
              {outcome.problems.map((problem) => (
                <p key={problem}>{problem}</p>
              ))}
              <p>Puoi riprovare dalla pagina del sito.</p>
            </div>
          ) : null}
          {outcome.warning ? (
            <div className="rounded-lg border border-amber-500/50 bg-amber-500/10 px-4 py-3 text-sm whitespace-pre-wrap text-amber-700 dark:text-amber-400">
              {outcome.warning}
            </div>
          ) : null}
          {outcome.credentials.map((item) => (
            <CredentialsList key={`${item.instance.appId}/${item.database}`} credentials={item} />
          ))}
          {linkedOnly.length > 0 ? (
            <p className="text-sm">Database collegati: {linkedOnly.join(", ")}.</p>
          ) : null}
          {outcome.git ? (
            <div className="flex flex-col gap-2 text-sm">
              <p>
                Nyra sta pubblicando la repository.{" "}
                <button
                  type="button"
                  className="font-medium underline underline-offset-4"
                  onClick={() => setDeployOpen(true)}
                >
                  Guarda a che punto è
                </button>
              </p>
              {outcome.git.webhook ? (
                <>
                  <p>Per aggiornare il sito a ogni push manca solo il webhook:</p>
                  <WebhookBox url={outcome.git.webhook} repositoryUrl={outcome.git.url} />
                </>
              ) : null}
            </div>
          ) : null}
          {outcome.jobId ? (
            <p className="text-sm">
              Il certificato è in arrivo.{" "}
              <button
                type="button"
                className="font-medium underline underline-offset-4"
                onClick={() => setJobOpen(true)}
              >
                Guarda a che punto è
              </button>
            </p>
          ) : null}
          <DialogFooter className="sticky -bottom-4 z-10 flex-wrap bg-popover">
            {site ? (
              <Button variant="outline" asChild>
                <a href={siteUrl(site)} target="_blank" rel="noreferrer">
                  <ExternalLinkIcon data-icon="inline-start" />
                  Apri il sito
                </a>
              </Button>
            ) : null}
            {filesUrl ? (
              // in un'altra scheda: qui ci sono le password da copiare
              <Button variant="outline" asChild>
                <a href={filesUrl} target="_blank" rel="noreferrer">
                  <FolderIcon data-icon="inline-start" />
                  File
                </a>
              </Button>
            ) : null}
            <Button variant="outline" asChild>
              <Link to={sitePageUrl(outcome.domain)}>
                <SettingsIcon data-icon="inline-start" />
                Impostazioni
              </Link>
            </Button>
            <Button onClick={onClose}>
              {outcome.credentials.length > 0 ? "Ho copiato i dati" : "Fatto"}
            </Button>
          </DialogFooter>
          <JobLogDialog
            open={jobOpen}
            onOpenChange={setJobOpen}
            jobId={outcome.jobId}
            title={`Certificato Let's Encrypt — ${outcome.domain}`}
            pollPath="/api/sites/job"
            onSettled={onCreated}
          />
          <JobLogDialog
            open={deployOpen}
            onOpenChange={setDeployOpen}
            jobId={outcome.git?.jobId ?? null}
            title={`Deploy — ${outcome.domain}`}
            pollPath="/api/sites/git/job"
          />
        </DialogContent>
      </Dialog>
    );
  }

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent
        className="max-h-[90vh] overflow-y-auto sm:max-w-2xl"
        onInteractOutside={(event) => event.preventDefault()}
      >
        <form
          className="flex flex-col gap-5"
          onSubmit={(event) => {
            event.preventDefault();
            if (valid && !busy) void create();
          }}
        >
          <DialogHeader>
            <DialogTitle>Nuovo sito</DialogTitle>
            <DialogDescription>
              Tutto si può cambiare in seguito, tranne il dominio principale.
            </DialogDescription>
          </DialogHeader>

          <fieldset disabled={busy} className="flex min-w-0 flex-col gap-5">
            <div className="flex flex-col gap-2">
              <Label htmlFor="site-domains">Domini, uno per riga</Label>
              <Textarea
                id="site-domains"
                autoFocus
                autoComplete="off"
                spellCheck={false}
                placeholder="miosito.it"
                value={domainText}
                onChange={(event) => setDomainText(event.target.value)}
              />
              {domainError ? (
                <p className="text-xs text-destructive">{domainError}</p>
              ) : (
                <p className="text-xs text-muted-foreground">
                  {aliases.length > 0
                    ? `${domain} è il principale e dà il nome alla cartella.`
                    : "Il primo è il principale e dà il nome alla cartella."}
                </p>
              )}
              {suggestWww ? (
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  className="self-start"
                  onClick={() => setDomainText([domain, www, ...aliases].join("\n"))}
                >
                  <PlusIcon data-icon="inline-start" />
                  {www}
                </Button>
              ) : null}
            </div>

            <BackendFields value={backend} options={options} onChange={setBackend} />

            {backend.kind === "proxy" ? null : (
              <div className="flex flex-col gap-2">
                <span className="text-sm font-medium">Git</span>
                <Label className="font-normal">
                  <Checkbox
                    checked={git !== null}
                    onCheckedChange={(value) => setGit(value === true ? newDraft() : null)}
                  />
                  Pubblica i file da una repository (GitHub, GitLab…)
                </Label>
                {git === null ? null : gitError ? (
                  <p className="text-xs text-destructive">{gitError}</p>
                ) : gitStatus === null ? (
                  <p className="text-xs text-muted-foreground">Controllo se git è installato…</p>
                ) : !gitStatus.supported ? (
                  <GitUnavailable status={gitStatus} isAdmin onInstalled={() => void checkGit()} />
                ) : (
                  <div className="flex min-w-0 flex-col gap-4 rounded-lg border p-3">
                    <GitAccessFields value={git} onChange={changeGit} />
                    <Collapsible className="group/deploy flex flex-col gap-4">
                      <CollapsibleTrigger className="flex items-center gap-1 self-start text-sm font-medium">
                        <ChevronRightIcon className="size-4 transition-transform group-data-[state=open]/deploy:rotate-90" />
                        Script e opzioni di deploy
                      </CollapsibleTrigger>
                      <CollapsibleContent className="flex flex-col gap-4">
                        <GitDeployFields value={git} onChange={changeGit} kind={backend.kind} worker={backendSettings(backend).worker !== "none"} />
                      </CollapsibleContent>
                    </Collapsible>
                    {gitProblem ? <p className="text-xs text-destructive">{gitProblem}</p> : null}
                  </div>
                )}
              </div>
            )}

            <div className="flex flex-col gap-2">
              <span className="text-sm font-medium">Database</span>
              {instancesError ? (
                <p className="text-xs text-destructive">{instancesError}</p>
              ) : instances === null ? (
                <p className="text-xs text-muted-foreground">Cerco i database installati…</p>
              ) : usable.length === 0 ? (
                <p className="text-xs text-muted-foreground">
                  Per creare un database serve MariaDB, MySQL, PostgreSQL o MongoDB, installato dall&apos;
                  <Link to="/apps" className="font-medium underline underline-offset-4">
                    App Store
                  </Link>{" "}
                  e in esecuzione.
                </p>
              ) : (
                <>
                  {databases.map((item) => (
                    <div key={item.key} className="flex flex-col gap-3 rounded-lg border p-3">
                      <div className="flex items-center gap-2 text-sm font-medium">
                        <DatabaseIcon className="size-4" />
                        Nuovo database
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon"
                          className="ml-auto size-7"
                          aria-label={`Togli il database ${item.name}`}
                          onClick={() =>
                            setNewDatabases((rows) => rows.filter((row) => row.key !== item.key))
                          }
                        >
                          <XIcon />
                        </Button>
                      </div>
                      <div className="grid gap-3 sm:grid-cols-2">
                        {usable.length > 1 ? (
                          <div className="flex flex-col gap-2 sm:col-span-2">
                            <Label htmlFor={`db-instance-${item.key}`}>Dove</Label>
                            <Select
                              value={item.instance.appId}
                              onValueChange={(instanceId) => changeDatabase(item.key, { instanceId })}
                            >
                              <SelectTrigger id={`db-instance-${item.key}`} className="w-full">
                                <SelectValue />
                              </SelectTrigger>
                              <SelectContent>
                                <SelectGroup>
                                  {usable.map((instance) => (
                                    <SelectItem key={instance.appId} value={instance.appId}>
                                      {instance.name}
                                    </SelectItem>
                                  ))}
                                </SelectGroup>
                              </SelectContent>
                            </Select>
                          </div>
                        ) : null}
                        <div className="flex flex-col gap-2">
                          <Label htmlFor={`db-name-${item.key}`}>Nome</Label>
                          <Input
                            id={`db-name-${item.key}`}
                            autoComplete="off"
                            spellCheck={false}
                            placeholder="dal dominio"
                            value={item.name}
                            onChange={(event) =>
                              changeDatabase(item.key, { name: event.target.value })
                            }
                          />
                        </div>
                        <div className="flex flex-col gap-2">
                          <Label htmlFor={`db-user-${item.key}`}>Utente</Label>
                          <Input
                            id={`db-user-${item.key}`}
                            autoComplete="off"
                            spellCheck={false}
                            placeholder="come il nome"
                            value={item.username}
                            onChange={(event) =>
                              changeDatabase(item.key, { username: event.target.value })
                            }
                          />
                        </div>
                      </div>
                      <PasswordField
                        id={`db-password-${item.key}`}
                        value={item.password}
                        onChange={(password) => changeDatabase(item.key, { password })}
                      />
                      {item.problem ? (
                        <p className="text-xs text-destructive">{item.problem}</p>
                      ) : null}
                    </div>
                  ))}
                  {linked.map((item) => (
                    <div
                      key={`${item.instanceId}/${item.name}`}
                      className="flex items-center gap-2 rounded-lg border px-3 py-1.5 text-sm"
                    >
                      <LinkIcon className="size-4" />
                      <span className="font-medium">{item.name}</span>
                      <span className="text-muted-foreground">
                        {usable.find((instance) => instance.appId === item.instanceId)?.name}
                      </span>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon"
                        className="ml-auto size-7"
                        aria-label={`Togli il database ${item.name}`}
                        onClick={() => setLinked((list) => list.filter((other) => other !== item))}
                      >
                        <XIcon />
                      </Button>
                    </div>
                  ))}
                  <div className="flex flex-wrap gap-2">
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => {
                        const instanceId = newDatabases.at(-1)?.instanceId ?? usable[0]?.appId;
                        if (!instanceId) return;
                        const key = nextKey.current++;
                        setNewDatabases((rows) => [
                          ...rows,
                          { key, instanceId, name: null, username: null, password: randomPassword() },
                        ]);
                      }}
                    >
                      <PlusIcon data-icon="inline-start" />
                      {newDatabases.length === 0 ? "Crea un database" : "Creane un altro"}
                    </Button>
                    {linkable.length > 0 ? (
                      // sempre vuoto: ogni scelta si aggiunge all'elenco qui sopra
                      <Select
                        value=""
                        onValueChange={(value) => {
                          const item = linkable[Number(value)];
                          if (item) {
                            setLinked((list) => [
                              ...list,
                              { instanceId: item.instanceId, name: item.name },
                            ]);
                          }
                        }}
                      >
                        <SelectTrigger size="sm" aria-label="Collega un database che c'è già">
                          <SelectValue placeholder="Collegane uno che c'è già" />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectGroup>
                            {linkable.map((item, index) => (
                              <SelectItem
                                key={`${item.instanceId}/${item.name}`}
                                value={String(index)}
                              >
                                {item.name} ({item.instanceName})
                              </SelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                    ) : null}
                  </div>
                </>
              )}
            </div>

            {manual ? null : nginxPending ? (
              <div className="flex flex-col gap-2">
                <span className="text-sm font-medium">HTTPS</span>
                <p className="text-xs text-muted-foreground">
                  Il certificato gratuito di Let&apos;s Encrypt si chiede dopo aver installato nginx. Se
                  il sito ne ha già uno su questo server, indicalo nelle altre opzioni qui sotto.
                </p>
              </div>
            ) : (
              <div className="flex flex-col gap-2">
                <span className="text-sm font-medium">HTTPS</span>
                <Label className="font-normal">
                  <Checkbox
                    checked={letsencrypt}
                    onCheckedChange={(value) => setLetsencrypt(value === true)}
                  />
                  Chiedi subito il certificato gratuito di Let&apos;s Encrypt
                </Label>
                {letsencrypt ? (
                  <>
                    <Input
                      type="email"
                      autoComplete="off"
                      aria-label="Email per gli avvisi di scadenza"
                      placeholder="Email per gli avvisi di scadenza (facoltativa)"
                      value={email}
                      onChange={(event) => setEmail(event.target.value)}
                    />
                    <p className="text-xs text-muted-foreground">
                      Tutti i domini indicati devono già puntare a questo server ed essere
                      raggiungibili sulla porta 80.
                    </p>
                  </>
                ) : null}
              </div>
            )}

            <Collapsible className="group/advanced flex flex-col gap-4">
              <CollapsibleTrigger className="flex items-center gap-1 self-start text-sm font-medium">
                <ChevronRightIcon className="size-4 transition-transform group-data-[state=open]/advanced:rotate-90" />
                {usesEngine(backend.kind)
                  ? "Cartella pubblica, riscrittura e altre opzioni"
                  : "Altre opzioni"}
              </CollapsibleTrigger>
              <CollapsibleContent className="flex flex-col gap-4">
                {usesEngine(backend.kind) ? (
                  <ServingFields
                    value={backend}
                    installed={options.engines}
                    onChange={setBackend}
                  />
                ) : null}
                <Label className="font-normal">
                  <Checkbox checked={manual} onCheckedChange={(value) => setManual(value === true)} />
                  Usa un certificato che è già su questo server
                </Label>
                {manual ? (
                  <div className="grid gap-3 sm:grid-cols-2">
                    <div className="flex flex-col gap-2">
                      <Label htmlFor="site-cert">Certificato (fullchain)</Label>
                      <Input
                        id="site-cert"
                        autoComplete="off"
                        placeholder="/percorso/fullchain.pem"
                        value={certPath}
                        onChange={(event) => setCertPath(event.target.value)}
                      />
                    </div>
                    <div className="flex flex-col gap-2">
                      <Label htmlFor="site-key">Chiave privata</Label>
                      <Input
                        id="site-key"
                        autoComplete="off"
                        placeholder="/percorso/privkey.pem"
                        value={keyPath}
                        onChange={(event) => setKeyPath(event.target.value)}
                      />
                    </div>
                  </div>
                ) : null}
              </CollapsibleContent>
            </Collapsible>
          </fieldset>

          {error ? (
            <p role="alert" className="text-sm whitespace-pre-wrap text-destructive">
              {error}
            </p>
          ) : null}
          <DialogFooter className="sticky -bottom-4 z-10 bg-popover">
            <Button type="button" variant="outline" disabled={busy} onClick={onClose}>
              Annulla
            </Button>
            <Button type="submit" disabled={!valid || busy}>
              {progress ?? "Crea sito"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
