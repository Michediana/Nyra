import { useEffect, useState } from "react";
import { ExternalLinkIcon, RefreshCwIcon } from "lucide-react";
import { CopyButton } from "~/components/db-dialogs";
import { JobLogDialog } from "~/components/job-log-dialog";
import { Button } from "~/components/ui/button";
import { Checkbox } from "~/components/ui/checkbox";
import { Input } from "~/components/ui/input";
import { Label } from "~/components/ui/label";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectLabel,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select";
import { Textarea } from "~/components/ui/textarea";
import {
  LARAVEL_STEPS,
  SCRIPT_EXAMPLES,
  accessProblem,
  hasStep,
  isWebUrl,
  postGit,
  providerPages,
  refsPayload,
  toggleStep,
  urlFor,
  webhookReachable,
  type GitAuth,
  type GitDraft,
  type GitMode,
  type GitRefs,
  type GitRepository,
  type SiteGit,
} from "~/lib/git";
import type { SiteKind } from "~/lib/sites";

type Change = (change: Partial<GitDraft>) => void;

/** Perché Git non si può usare; se manca solo il programma lo si installa da qui. */
export function GitUnavailable({
  status,
  isAdmin,
  onInstalled,
}: {
  status: SiteGit;
  isAdmin: boolean;
  onInstalled: () => void;
}) {
  const [jobId, setJobId] = useState<string | null>(null);
  const [open, setOpen] = useState(false);
  const [error, setError] = useState<string | null>(null);
  return (
    <div className="flex flex-col items-start gap-2">
      <p className="text-sm text-muted-foreground">Non disponibile: {status.message}.</p>
      {status.installable && isAdmin ? (
        <Button
          type="button"
          size="sm"
          variant="outline"
          onClick={() =>
            void postGit<{ jobId: string }>("install").then((result) => {
              setError(result.error);
              if (result.data) {
                setJobId(result.data.jobId);
                setOpen(true);
              }
            })
          }
        >
          Installa git
        </Button>
      ) : null}
      {error ? (
        <p role="alert" className="text-sm whitespace-pre-wrap text-destructive">
          {error}
        </p>
      ) : null}
      <JobLogDialog
        open={open}
        onOpenChange={setOpen}
        jobId={jobId}
        title="Installazione di git"
        pollPath="/api/sites/job"
        onSettled={onInstalled}
      />
    </div>
  );
}

function BranchSelect({
  refs,
  value,
  onChange,
}: {
  refs: GitRefs;
  value: string;
  onChange: (value: string) => void;
}) {
  return (
    <Select value={value} onValueChange={onChange}>
      <SelectTrigger id="git-branch" className="w-full">
        <SelectValue placeholder="Scegli" />
      </SelectTrigger>
      <SelectContent>
        <SelectGroup>
          <SelectLabel>Rami</SelectLabel>
          {refs.branches.map((name) => (
            <SelectItem key={name} value={name}>
              {name}
            </SelectItem>
          ))}
        </SelectGroup>
        {refs.tags.length > 0 ? (
          <SelectGroup>
            <SelectLabel>Tag</SelectLabel>
            {refs.tags
              .filter((name) => !refs.branches.includes(name))
              .map((name) => (
                <SelectItem key={name} value={name}>
                  {name}
                </SelectItem>
              ))}
          </SelectGroup>
        ) : null}
      </SelectContent>
    </Select>
  );
}

/** Indirizzo, accesso e ramo. Il ramo si sceglie dopo aver provato l'accesso. */
export function GitAccessFields({
  value,
  onChange,
  domain,
  saved,
}: {
  value: GitDraft;
  onChange: Change;
  domain?: string;
  /** La repository che si sta modificando. */
  saved?: GitRepository;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [keyError, setKeyError] = useState<string | null>(null);
  const problem = accessProblem(value, saved);
  const pages = providerPages(value.url);
  const needsKey = value.auth === "key" && value.publicKey === "";

  const createKey = async () => {
    setKeyError(null);
    const result = await postGit<{ keyId: string; publicKey: string }>("key");
    setKeyError(result.error);
    if (result.data) onChange({ ...result.data, refs: null });
  };
  useEffect(() => {
    if (needsKey) void createKey();
    // una volta sola per scelta: dopo un errore si riprova dal pulsante
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [needsKey]);

  const check = async () => {
    setBusy(true);
    setError(null);
    const result = await postGit<GitRefs>(
      "refs",
      refsPayload(value, saved && domain ? { domain, id: saved.id } : undefined),
    );
    setBusy(false);
    setError(result.error);
    if (!result.data) return;
    const { branches, tags, defaultBranch } = result.data;
    if (branches.length === 0 && tags.length === 0) {
      setError("La repository è vuota: fai prima un commit.");
      return;
    }
    const known = branches.includes(value.branch) || tags.includes(value.branch);
    onChange({
      refs: result.data,
      branch: known ? value.branch : (defaultBranch ?? branches[0] ?? tags[0] ?? ""),
    });
  };

  return (
    <>
      <div className="flex flex-col gap-2">
        <Label htmlFor="git-url">Indirizzo della repository</Label>
        <Input
          id="git-url"
          autoComplete="off"
          spellCheck={false}
          placeholder="https://github.com/utente/progetto.git"
          value={value.url}
          onChange={(event) => {
            const url = event.target.value;
            const text = url.trim();
            // un indirizzo SSH funziona solo con la chiave, uno HTTPS mai
            const ssh = /^(ssh:\/\/|[^/\s]+@[^/\s]+:)/.test(text);
            const auth: GitAuth = ssh
              ? "key"
              : isWebUrl(text) && value.auth === "key"
                ? "none"
                : value.auth;
            onChange({ url, auth, refs: null });
          }}
        />
        {problem ? <p className="text-xs text-destructive">{problem}</p> : null}
      </div>
      <div className="flex flex-col gap-2">
        <Label htmlFor="git-auth">Accesso</Label>
        <Select
          value={value.auth}
          onValueChange={(auth) =>
            onChange({ auth: auth as GitAuth, url: urlFor(auth as GitAuth, value.url), refs: null })
          }
        >
          <SelectTrigger id="git-auth" className="w-full">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              <SelectItem value="none">Pubblica, senza credenziali</SelectItem>
              <SelectItem value="key">Privata, con deploy key (consigliata)</SelectItem>
              <SelectItem value="token">Privata, con token di accesso</SelectItem>
            </SelectGroup>
          </SelectContent>
        </Select>
      </div>

      {value.auth === "token" ? (
        <div className="grid gap-3 sm:grid-cols-2">
          <div className="flex flex-col gap-2">
            <Label htmlFor="git-username">Nome utente</Label>
            <Input
              id="git-username"
              autoComplete="off"
              placeholder="facoltativo su GitHub e GitLab"
              value={value.username}
              onChange={(event) => onChange({ username: event.target.value, refs: null })}
            />
          </div>
          <div className="flex flex-col gap-2">
            <Label htmlFor="git-token">Token</Label>
            <Input
              id="git-token"
              type="password"
              autoComplete="new-password"
              placeholder={saved?.auth === "token" ? "lascia vuoto per non cambiarlo" : ""}
              value={value.token}
              onChange={(event) => onChange({ token: event.target.value, refs: null })}
            />
          </div>
          <p className="text-xs text-muted-foreground sm:col-span-2">
            Basta un token che possa leggere questa repository.
          </p>
        </div>
      ) : null}

      {value.auth === "key" ? (
        <div className="flex flex-col gap-2 rounded-lg border p-3">
          {value.publicKey ? (
            <>
              <div className="flex items-start gap-2">
                <code className="min-w-0 flex-1 text-xs break-all">{value.publicKey}</code>
                <CopyButton label="la deploy key" value={value.publicKey} />
              </div>
              <p className="text-xs text-muted-foreground">
                Aggiungila alle deploy key della repository, in sola lettura
                {pages ? (
                  <>
                    :{" "}
                    <a
                      href={pages.keys}
                      target="_blank"
                      rel="noreferrer"
                      className="inline-flex items-center gap-1 font-medium underline underline-offset-4"
                    >
                      apri {pages.name}
                      <ExternalLinkIcon className="size-3" />
                    </a>
                  </>
                ) : null}
                . Poi carica i rami qui sotto.
              </p>
              {saved?.auth === "key" && !value.keyId ? (
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  className="self-start"
                  onClick={() => void createKey()}
                >
                  Crea una chiave nuova
                </Button>
              ) : null}
            </>
          ) : keyError ? (
            <Button type="button" size="sm" variant="outline" onClick={() => void createKey()}>
              Riprova a creare la chiave
            </Button>
          ) : (
            <p className="text-xs text-muted-foreground">Creo la chiave…</p>
          )}
          {keyError ? <p className="text-xs text-destructive">{keyError}</p> : null}
        </div>
      ) : null}

      <div className="flex flex-col gap-2">
        <Label htmlFor="git-branch">Ramo o tag</Label>
        <div className="flex gap-2">
          <div className="min-w-0 flex-1">
            {value.refs ? (
              <BranchSelect
                refs={value.refs}
                value={value.branch}
                onChange={(branch) => onChange({ branch })}
              />
            ) : (
              <Input
                id="git-branch"
                autoComplete="off"
                spellCheck={false}
                placeholder="caricali, o scrivine uno"
                value={value.branch}
                onChange={(event) => onChange({ branch: event.target.value })}
              />
            )}
          </div>
          <Button
            type="button"
            variant="outline"
            disabled={busy || problem !== null}
            onClick={() => void check()}
          >
            <RefreshCwIcon data-icon="inline-start" />
            {busy ? "Provo…" : value.refs ? "Aggiorna" : "Carica i rami"}
          </Button>
        </div>
        {error ? (
          <p role="alert" className="text-xs whitespace-pre-wrap text-destructive">
            {error}
          </p>
        ) : value.refs ? (
          <p className="text-xs text-muted-foreground">L&apos;accesso funziona.</p>
        ) : null}
      </div>
    </>
  );
}

const MODES: Array<{ value: GitMode; label: string; hint: string }> = [
  { value: "auto", label: "Automatico", hint: "A ogni push il sito si aggiorna da solo." },
  {
    value: "manual",
    label: "Manuale",
    hint: "A ogni push Nyra scarica le novità, ma le pubblichi tu.",
  },
  { value: "off", label: "Spento", hint: "I push vengono ignorati: scarichi e pubblichi tu." },
];

/** Cosa fare a ogni aggiornamento. */
export function GitDeployFields({
  value,
  onChange,
  kind,
  worker,
}: {
  value: GitDraft;
  onChange: Change;
  kind: SiteKind;
  /** l'app resta in memoria, quindi va riavviata */
  worker: boolean;
}) {
  const examples = SCRIPT_EXAMPLES[kind] ?? [];
  const isLaravel = kind === "php" && /\bartisan\b/.test(value.script);
  // togliendo l'ultimo passo le caselle devono restare
  const [laravel, setLaravel] = useState(isLaravel);
  if (isLaravel && !laravel) setLaravel(true);
  return (
    <>
      <div className="grid gap-3 sm:grid-cols-2">
        <div className="flex flex-col gap-2">
          <Label htmlFor="git-mode">Deploy</Label>
          <Select value={value.mode} onValueChange={(mode) => onChange({ mode: mode as GitMode })}>
            <SelectTrigger id="git-mode" className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {MODES.map((mode) => (
                  <SelectItem key={mode.value} value={mode.value}>
                    {mode.label}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
          <p className="text-xs text-muted-foreground">
            {MODES.find((mode) => mode.value === value.mode)?.hint}
          </p>
        </div>
        <div className="flex flex-col gap-2">
          <Label htmlFor="git-path">Cartella di destinazione</Label>
          <Input
            id="git-path"
            autoComplete="off"
            spellCheck={false}
            placeholder="tutto il sito"
            value={value.path}
            onChange={(event) => onChange({ path: event.target.value })}
          />
          <p className="text-xs text-muted-foreground">
            Dentro il sito, ad esempio wp-content/themes/mio-tema.
          </p>
        </div>
      </div>
      <div className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <Label htmlFor="git-script">Script di deploy</Label>
          {value.script.trim() === ""
            ? examples.map((example) => (
                <Button
                  key={example.label}
                  type="button"
                  size="sm"
                  variant="outline"
                  onClick={() => onChange({ script: example.script })}
                >
                  Esempio: {example.label}
                </Button>
              ))
            : null}
        </div>
        {laravel && kind === "php" ? (
          <div className="grid gap-2 rounded-lg border p-3 sm:grid-cols-2">
            {LARAVEL_STEPS.map((step, index) => (
              <Label key={step.label} className="font-normal">
                <Checkbox
                  checked={hasStep(value.script, index)}
                  onCheckedChange={(on) =>
                    onChange({ script: toggleStep(value.script, index, on === true) })
                  }
                />
                {step.label}
              </Label>
            ))}
          </div>
        ) : null}
        <Textarea
          id="git-script"
          className="min-h-28 font-mono text-xs"
          autoComplete="off"
          spellCheck={false}
          placeholder="facoltativo"
          value={value.script}
          onChange={(event) => onChange({ script: event.target.value })}
        />
        <p className="text-xs text-muted-foreground">
          Comandi di bash eseguiti dopo aver aggiornato i file, con l&apos;utente del sito e dalla
          cartella di destinazione. Al primo errore si ferma.
          {kind === "node" || worker ? " Alla fine Nyra riavvia l'app." : ""}
        </p>
      </div>
      <div className="flex flex-col gap-2">
        <Label htmlFor="git-ignored">Percorsi da ignorare, uno per riga</Label>
        <Textarea
          id="git-ignored"
          className="font-mono text-xs"
          autoComplete="off"
          spellCheck={false}
          placeholder={"docs\n*.md"}
          value={value.ignoredPaths}
          onChange={(event) => onChange({ ignoredPaths: event.target.value })}
        />
        <p className="text-xs text-muted-foreground">
          Se un push cambia solo questi, il deploy automatico non parte.
        </p>
      </div>
    </>
  );
}

/** L'indirizzo del webhook, con ciò che serve per aggiungerlo. */
export function WebhookBox({ url, repositoryUrl }: { url: string; repositoryUrl: string }) {
  const pages = providerPages(repositoryUrl);
  return (
    <div className="flex flex-col gap-1">
      <div className="flex items-center gap-2 rounded-lg border px-3 py-1">
        <code className="min-w-0 flex-1 text-xs break-all">{url}</code>
        <CopyButton label="l'indirizzo del webhook" value={url} />
      </div>
      {webhookReachable() ? null : (
        <p className="text-xs text-amber-700 dark:text-amber-400">
          Hai aperto il pannello da un indirizzo della rete locale: nel webhook metti al suo
          posto quello pubblico, altrimenti gli avvisi non arrivano.
        </p>
      )}
      <p className="text-xs text-muted-foreground">
        Aggiungilo ai webhook della repository, per i soli push e con contenuto application/json
        {pages ? (
          <>
            :{" "}
            <a
              href={pages.webhooks}
              target="_blank"
              rel="noreferrer"
              className="inline-flex items-center gap-1 font-medium underline underline-offset-4"
            >
              apri {pages.name}
              <ExternalLinkIcon className="size-3" />
            </a>
          </>
        ) : null}
        . Chi conosce questo indirizzo può far partire un deploy.
      </p>
    </div>
  );
}
