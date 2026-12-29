import { useCallback, useEffect, useState } from "react";
import { Link } from "react-router";
import {
  CloudDownloadIcon,
  GitBranchIcon,
  PlusIcon,
  RocketIcon,
  SettingsIcon,
  Trash2Icon,
} from "lucide-react";
import { CopyButton } from "~/components/db-dialogs";
import { GitAccessFields, GitDeployFields, GitUnavailable, WebhookBox } from "~/components/git-fields";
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
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";
import { apiFetch } from "~/lib/api";
import {
  STATE_LABELS,
  draftProblem,
  isActive,
  loadGit,
  newDraft,
  postGit,
  savePayload,
  webhookUrl,
  type GitDeployment,
  type GitRepository,
  type SiteGit,
} from "~/lib/git";
import { sitePageUrl, type Site } from "~/lib/sites";

const short = (commit: string) => commit.slice(0, 8);
const when = (date: string) =>
  new Date(date).toLocaleString("it-IT", { dateStyle: "short", timeStyle: "short" });

function duration({ startedAt, finishedAt }: GitDeployment): string {
  if (!finishedAt) return "";
  const seconds = Math.round((Date.parse(finishedAt) - Date.parse(startedAt)) / 1000);
  return seconds < 60 ? `${seconds} s` : `${Math.floor(seconds / 60)} min ${seconds % 60} s`;
}

function RepositoryDialog({
  site,
  saved,
  onClose,
  onSaved,
}: {
  site: Site;
  saved?: GitRepository;
  onClose: () => void;
  onSaved: (jobId: string | null) => void;
}) {
  const [draft, setDraft] = useState(() => newDraft(saved));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const change = (part: Partial<typeof draft>) => setDraft((current) => ({ ...current, ...part }));
  const problem = draftProblem(draft, saved);

  const save = async () => {
    setBusy(true);
    const result = await postGit<{ jobId: string | null }>(
      "save",
      savePayload(site.domain, draft, !saved && draft.source === "remote", saved?.id),
    );
    setBusy(false);
    setError(result.error);
    if (result.data) onSaved(result.data.jobId);
  };

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent
        className="max-h-[90vh] overflow-y-auto sm:max-w-2xl"
        onInteractOutside={(event) => event.preventDefault()}
      >
        <form
          className="flex min-w-0 flex-col gap-5"
          onSubmit={(event) => {
            event.preventDefault();
            if (problem === null && !busy) void save();
          }}
        >
          <DialogHeader>
            <DialogTitle>{saved ? "Impostazioni della repository" : "Collega una repository"}</DialogTitle>
            <DialogDescription>
              {saved
                ? "Valgono dal prossimo deploy."
                : "I file con lo stesso nome vengono sostituiti; gli altri, come .env e i caricamenti, restano."}
            </DialogDescription>
          </DialogHeader>
          <fieldset disabled={busy} className="flex min-w-0 flex-col gap-5">
            {saved ? null : (
              <div className="grid gap-2 sm:grid-cols-2" role="group" aria-label="Dove sta la repository">
                <Button
                  type="button"
                  variant={draft.source === "remote" ? "default" : "outline"}
                  aria-pressed={draft.source === "remote"}
                  onClick={() => change({ source: "remote" })}
                >
                  GitHub, GitLab e simili
                </Button>
                <Button
                  type="button"
                  variant={draft.source === "push" ? "default" : "outline"}
                  aria-pressed={draft.source === "push"}
                  onClick={() => change({ source: "push", branch: draft.branch || "main" })}
                >
                  Su questo server
                </Button>
              </div>
            )}
            {draft.source === "remote" ? (
              <GitAccessFields value={draft} onChange={change} domain={site.domain} saved={saved} />
            ) : (
              <>
                {saved ? null : (
                  <p className="text-sm text-muted-foreground">
                    Nyra crea una repository vuota a cui fai git push dal tuo computer, senza passare
                    da altri servizi. Serve l&apos;accesso SSH del sito.
                  </p>
                )}
                <div className="flex flex-col gap-2">
                  <Label htmlFor="git-push-branch">Ramo da pubblicare</Label>
                  <Input
                    id="git-push-branch"
                    autoComplete="off"
                    spellCheck={false}
                    value={draft.branch}
                    onChange={(event) => change({ branch: event.target.value })}
                  />
                </div>
              </>
            )}
            <GitDeployFields value={draft} onChange={change} kind={site.kind} worker={site.worker !== "none"} />
          </fieldset>
          {error || problem ? (
            <p role="alert" className="text-sm whitespace-pre-wrap text-destructive">
              {error ?? problem}
            </p>
          ) : null}
          <DialogFooter className="sticky -bottom-4 z-10 bg-popover">
            <Button type="button" variant="outline" disabled={busy} onClick={onClose}>
              Annulla
            </Button>
            <Button type="submit" disabled={busy || problem !== null}>
              {busy
                ? "Salvo…"
                : saved
                  ? "Salva"
                  : draft.source === "remote"
                    ? "Collega e pubblica"
                    : "Crea la repository"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** I comandi per fare push alla repository sul server. */
function PushInstructions({ site, repo }: { site: Site; repo: GitRepository }) {
  const [access, setAccess] = useState<{ username: string | null; port: number | null } | null>(null);
  useEffect(() => {
    void apiFetch(`/api/sites/ssh?domain=${encodeURIComponent(site.domain)}`)
      .then((response) => (response.ok ? response.json() : null))
      .then(setAccess)
      .catch(() => {});
  }, [site.domain]);
  if (!access) return null;
  if (!access.username) {
    return (
      <p className="text-sm">
        Per fare push serve l&apos;accesso SSH:{" "}
        <Link to={sitePageUrl(site.domain, "ssh")} className="font-medium underline underline-offset-4">
          aggiungi una chiave
        </Link>
        .
      </p>
    );
  }
  const port = access.port && access.port !== 22 ? `:${access.port}` : "";
  const commands = [
    `git remote add nyra ssh://${access.username}@${window.location.hostname}${port}${repo.pushPath ?? ""}`,
    `git push nyra ${repo.branch}`,
  ];
  return (
    <div className="flex flex-col gap-1">
      <div className="rounded-lg border px-3 py-1">
        {commands.map((command) => (
          <div key={command} className="flex items-center gap-2 py-1">
            <code className="min-w-0 flex-1 text-xs break-all">{command}</code>
            <CopyButton label="il comando" value={command} />
          </div>
        ))}
      </div>
      <p className="text-xs text-muted-foreground">
        Da lanciare nel tuo progetto, con la chiave SSH del sito caricata (ssh-add).
      </p>
    </div>
  );
}

function StateBadge({ deployment }: { deployment: GitDeployment }) {
  const { state } = deployment;
  return (
    <Badge
      variant={state === "error" ? "destructive" : state === "skipped" ? "outline" : "secondary"}
      className={state === "success" ? "text-emerald-600 dark:text-emerald-400" : undefined}
    >
      {STATE_LABELS[state]}
    </Badge>
  );
}

function RepositoryCard({
  site,
  repo,
  isAdmin,
  canOperate,
  onChange,
  onJob,
}: {
  site: Site;
  repo: GitRepository;
  isAdmin: boolean;
  canOperate: boolean;
  onChange: () => Promise<void>;
  onJob: (jobId: string) => void;
}) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [editing, setEditing] = useState(false);
  const [confirm, setConfirm] = useState<
    { action: "remove" | "webhook" } | { action: "commit"; commit: string; message: string } | null
  >(null);
  const target = { domain: site.domain, id: repo.id };
  const active = repo.deployments.some(isActive);

  const run = async (action: string, payload: object) => {
    setBusy(true);
    const result = await postGit<{ jobId?: string }>(action, payload);
    setError(result.error);
    await onChange();
    setBusy(false);
    if (result.data?.jobId) onJob(result.data.jobId);
  };

  const deployed = repo.commits.findIndex((commit) => commit.id === repo.deployedCommit);
  const waiting = repo.deployedCommit === "" || deployed < 0 ? 0 : deployed;

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex flex-wrap items-center gap-2">
          <GitBranchIcon className="size-4" />
          <span className="break-all">
            {repo.source === "push" ? "Repository su questo server" : repo.url}
          </span>
        </CardTitle>
        <CardDescription className="flex flex-wrap items-center gap-2">
          <Badge variant="outline">{repo.branch}</Badge>
          <Badge variant="outline">
            {repo.mode === "auto" ? "automatico" : repo.mode === "manual" ? "manuale" : "push ignorati"}
          </Badge>
          {repo.path ? <span className="font-mono text-xs">/{repo.path}</span> : null}
          {repo.deployedCommit ? (
            <span>
              Pubblicato <span className="font-mono text-xs">{short(repo.deployedCommit)}</span>
              {waiting > 0
                ? `, ${waiting === 1 ? "1 commit più recente" : `${waiting} commit più recenti`} da pubblicare`
                : ""}
            </span>
          ) : (
            <span>Mai pubblicato</span>
          )}
        </CardDescription>
        {isAdmin ? (
          <CardAction className="flex gap-1">
            <Button
              variant="ghost"
              size="icon"
              aria-label="Impostazioni della repository"
              disabled={busy}
              onClick={() => setEditing(true)}
            >
              <SettingsIcon />
            </Button>
            <Button
              variant="ghost"
              size="icon"
              className="text-destructive"
              aria-label="Scollega la repository"
              disabled={busy}
              onClick={() => setConfirm({ action: "remove" })}
            >
              <Trash2Icon />
            </Button>
          </CardAction>
        ) : null}
      </CardHeader>
      <CardContent className="flex flex-col gap-5">
        {canOperate ? (
          <div className="flex flex-wrap gap-2">
            <Button size="sm" disabled={busy} onClick={() => void run("deploy", target)}>
              <RocketIcon data-icon="inline-start" />
              Pubblica ora
            </Button>
            {repo.source === "remote" ? (
              <Button
                size="sm"
                variant="outline"
                disabled={busy || active}
                onClick={() => void run("fetch", target)}
              >
                <CloudDownloadIcon data-icon="inline-start" />
                Scarica le novità
              </Button>
            ) : null}
          </div>
        ) : null}
        {error ? (
          <p role="alert" className="text-sm whitespace-pre-wrap text-destructive">
            {error}
          </p>
        ) : null}

        {repo.source === "push" ? <PushInstructions site={site} repo={repo} /> : null}
        {repo.source === "remote" && repo.webhookToken && repo.mode !== "off" ? (
          <section className="flex flex-col gap-2">
            <div className="flex items-center gap-2">
              <h3 className="text-sm font-medium">Webhook</h3>
              <Button
                size="sm"
                variant="ghost"
                disabled={busy}
                onClick={() => setConfirm({ action: "webhook" })}
              >
                Cambia indirizzo
              </Button>
            </div>
            <WebhookBox url={webhookUrl(repo.webhookToken)} repositoryUrl={repo.url} />
            {repo.webhooks.length > 0 ? (
              <details className="text-sm">
                <summary className="cursor-pointer text-muted-foreground">
                  Ultimo avviso: {when(repo.webhooks[0]!.at)}, {repo.webhooks[0]!.outcome}
                </summary>
                <ul className="mt-2 flex flex-col gap-1 text-xs">
                  {repo.webhooks.map((item, index) => (
                    <li key={index}>
                      {when(item.at)} · {item.provider}
                      {item.refs.length > 0 ? ` · ${item.refs.join(", ")}` : ""} · {item.outcome}
                    </li>
                  ))}
                </ul>
              </details>
            ) : (
              <p className="text-xs text-muted-foreground">Non è ancora arrivato nessun avviso.</p>
            )}
          </section>
        ) : null}

        {repo.deployments.length > 0 ? (
          <section className="flex flex-col gap-2">
            <h3 className="text-sm font-medium">Deploy</h3>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Quando</TableHead>
                  <TableHead>Versione</TableHead>
                  <TableHead>Esito</TableHead>
                  <TableHead>
                    <span className="sr-only">Azioni</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {repo.deployments.map((item) => (
                  <TableRow key={item.id}>
                    <TableCell>
                      {when(item.startedAt)}
                      <span className="block text-xs text-muted-foreground">
                        {item.trigger === "webhook" ? `webhook ${item.username}` : item.username}
                        {item.finishedAt ? ` · ${duration(item)}` : ""}
                      </span>
                    </TableCell>
                    <TableCell className="max-w-64">
                      <span className="font-mono text-xs">{short(item.commit)}</span>
                      <span className="block truncate text-xs text-muted-foreground" title={item.message}>
                        {item.kind === "fetch" ? "solo scaricato · " : ""}
                        {item.message}
                      </span>
                    </TableCell>
                    <TableCell className="max-w-56">
                      <StateBadge deployment={item} />
                      {item.error ? (
                        <span className="block truncate text-xs text-destructive" title={item.error}>
                          {item.error}
                        </span>
                      ) : null}
                    </TableCell>
                    <TableCell className="text-right">
                      <Button size="sm" variant="ghost" onClick={() => onJob(item.id)}>
                        Log
                      </Button>
                      {canOperate && isActive(item) ? (
                        <Button
                          size="sm"
                          variant="ghost"
                          className="text-destructive"
                          disabled={busy}
                          onClick={() => void run("cancel", { jobId: item.id })}
                        >
                          Annulla
                        </Button>
                      ) : null}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </section>
        ) : null}

        {repo.commits.length > 0 ? (
          <section className="flex flex-col gap-2">
            <h3 className="text-sm font-medium">
              Ultimi commit
              {repo.fetchedAt ? (
                <span className="font-normal text-muted-foreground"> al {when(repo.fetchedAt)}</span>
              ) : null}
            </h3>
            <ul className="max-h-80 overflow-y-auto rounded-lg border">
              {repo.commits.map((commit) => (
                <li
                  key={commit.id}
                  className="flex items-center gap-3 border-b px-3 py-2 text-sm last:border-b-0"
                >
                  <span className="font-mono text-xs">{short(commit.id)}</span>
                  <span className="min-w-0 flex-1">
                    <span className="block truncate" title={commit.message}>
                      {commit.message}
                    </span>
                    <span className="block text-xs text-muted-foreground">
                      {commit.author}, {when(commit.date)}
                    </span>
                  </span>
                  {commit.id === repo.deployedCommit ? (
                    <Badge variant="secondary">pubblicato</Badge>
                  ) : canOperate ? (
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={busy}
                      aria-label={`Pubblica ${short(commit.id)}`}
                      onClick={() =>
                        setConfirm({ action: "commit", commit: commit.id, message: commit.message })
                      }
                    >
                      Pubblica
                    </Button>
                  ) : null}
                </li>
              ))}
            </ul>
          </section>
        ) : null}
      </CardContent>

      {editing ? (
        <RepositoryDialog
          site={site}
          saved={repo}
          onClose={() => setEditing(false)}
          onSaved={() => {
            setEditing(false);
            void onChange();
          }}
        />
      ) : null}
      <AlertDialog open={confirm !== null} onOpenChange={(open) => !open && setConfirm(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {confirm?.action === "remove"
                ? "Scollegare la repository?"
                : confirm?.action === "webhook"
                  ? "Cambiare l'indirizzo del webhook?"
                  : `Pubblicare ${confirm?.action === "commit" ? short(confirm.commit) : ""}?`}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {confirm?.action === "remove"
                ? "I file del sito restano, ma non si aggiornano più. Si perdono la chiave, lo script e lo storico dei deploy." +
                  (repo.source === "push"
                    ? " La repository è su questo server e viene eliminata: assicurati di averne una copia."
                    : "")
                : confirm?.action === "webhook"
                  ? "Quello attuale smette di funzionare: dovrai mettere il nuovo nella repository."
                  : `«${confirm?.action === "commit" ? confirm.message : ""}». I file del sito tornano a quella versione e lo script viene eseguito di nuovo; il database non cambia.` +
                    (repo.mode === "auto" ? " Il prossimo push pubblicherà di nuovo l'ultima." : "")}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              variant={confirm?.action === "commit" ? "default" : "destructive"}
              onClick={() => {
                if (confirm?.action === "remove") void run("remove", target);
                if (confirm?.action === "webhook") void run("webhook-reset", target);
                if (confirm?.action === "commit") {
                  void run("deploy", { ...target, commit: confirm.commit });
                }
                setConfirm(null);
              }}
            >
              {confirm?.action === "remove"
                ? "Scollega"
                : confirm?.action === "webhook"
                  ? "Cambia"
                  : "Pubblica"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Card>
  );
}

export function SiteGitTab({
  site,
  isAdmin,
  canOperate,
}: {
  site: Site;
  isAdmin: boolean;
  canOperate: boolean;
}) {
  const [git, setGit] = useState<SiteGit | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [adding, setAdding] = useState(false);
  const [jobId, setJobId] = useState<string | null>(null);
  const [jobOpen, setJobOpen] = useState(false);

  const load = useCallback(async () => {
    const result = await loadGit(site.domain);
    setError(result.error);
    if (result.data) setGit(result.data);
  }, [site.domain]);
  useEffect(() => void load(), [load]);

  // un deploy può partire da un push, senza che qui si faccia niente
  const active = git?.repositories.some((repo) => repo.deployments.some(isActive)) ?? false;
  const watching = (git?.repositories.length ?? 0) > 0;
  useEffect(() => {
    if (!watching) return;
    const timer = setInterval(
      () => {
        if (!document.hidden) void load();
      },
      active ? 2000 : 10_000,
    );
    return () => clearInterval(timer);
  }, [active, watching, load]);

  const showJob = (id: string) => {
    setJobId(id);
    setJobOpen(true);
  };

  if (site.kind === "proxy") {
    return (
      <p className="text-sm text-muted-foreground">
        Un reverse proxy non ha file da pubblicare: per un&apos;app Node.js crea un sito di quel tipo.
      </p>
    );
  }
  return (
    <div className="flex flex-col gap-4">
      {error ? (
        <p role="alert" className="text-sm whitespace-pre-wrap text-destructive">
          {error}
        </p>
      ) : null}
      {git === null && !error ? (
        <p className="text-sm text-muted-foreground">Caricamento…</p>
      ) : null}
      {git && !git.supported ? (
        <GitUnavailable status={git} isAdmin={isAdmin} onInstalled={() => void load()} />
      ) : null}
      {git?.repositories.map((repo) => (
        <RepositoryCard
          key={repo.id}
          site={site}
          repo={repo}
          isAdmin={isAdmin}
          canOperate={canOperate && git.supported}
          onChange={load}
          onJob={showJob}
        />
      ))}
      {git?.supported && git.repositories.length === 0 ? (
        <Card>
          <CardHeader>
            <CardTitle>Nessuna repository collegata</CardTitle>
            <CardDescription>
              Collega il sito a GitHub, GitLab o a un altro servizio Git: a ogni push si aggiorna da
              solo.
            </CardDescription>
          </CardHeader>
          {isAdmin ? (
            <CardContent>
              <Button onClick={() => setAdding(true)}>
                <PlusIcon data-icon="inline-start" />
                Collega una repository
              </Button>
            </CardContent>
          ) : null}
        </Card>
      ) : git?.supported && isAdmin ? (
        <Button variant="outline" className="self-start" onClick={() => setAdding(true)}>
          <PlusIcon data-icon="inline-start" />
          Collegane un&apos;altra
        </Button>
      ) : null}
      {adding ? (
        <RepositoryDialog
          site={site}
          onClose={() => setAdding(false)}
          onSaved={(id) => {
            setAdding(false);
            void load();
            if (id) showJob(id);
          }}
        />
      ) : null}
      <JobLogDialog
        open={jobOpen}
        onOpenChange={setJobOpen}
        jobId={jobId}
        title={`Deploy — ${site.domain}`}
        pollPath="/api/sites/git/job"
        onSettled={() => void load()}
      />
    </div>
  );
}
