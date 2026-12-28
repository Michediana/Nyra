import { useCallback, useEffect, useState } from "react";
import {
  DownloadIcon,
  KeyRoundIcon,
  PauseIcon,
  PencilIcon,
  PlayIcon,
  PlusIcon,
  RectangleEllipsisIcon,
  Trash2Icon,
} from "lucide-react";
import { JobLogDialog } from "~/components/job-log-dialog";
import { CopyRow, PasswordField, randomPassword } from "~/components/db-dialogs";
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
import { Checkbox } from "~/components/ui/checkbox";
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
import { Textarea } from "~/components/ui/textarea";
import { apiFetch } from "~/lib/api";
import { cleanPublicDir, post, publicDirValid, type Site } from "~/lib/sites";

type Account = {
  username: string;
  folder: string;
  fingerprint: string | null;
  ftps: boolean;
  enabled: boolean;
  createdAt: string;
  warning: string | null;
};

type Ftps = {
  installed: boolean;
  installable: boolean;
  active: boolean;
  port: number;
  passive: string;
  certificate: string | null;
  fingerprint: string | null;
  warning: string | null;
};

type SftpAccess = {
  supported: boolean;
  message: string | null;
  port: number | null;
  accounts: Account[];
  ftps: Ftps | null;
};

/** Ciò che si vede una volta sola, dopo averlo creato. */
type Credentials = {
  username: string;
  password: string | null;
  privateKey: string | null;
  ftps: boolean;
};

// come SiteSftpUsername e SiteSftpPassword in @nyra/protocol
const USERNAME = /^[a-z][a-z0-9_-]{2,31}$/;
const PASSWORD_MIN = 12;
// eslint-disable-next-line no-control-regex
const PASSWORD = /^[^\u0000-\u001f\u007f]{12,128}$/;

/** "www.esempio.it" → "esempio-it" */
const suggestedName = (domain: string) => {
  const name = domain
    .replace(/^www\./, "")
    .replace(/[^a-z0-9]+/g, "-")
    .slice(0, 32)
    .replace(/-+$/, "");
  return USERNAME.test(name) ? name : "";
};

const MODES = [
  { value: "password", label: "Password" },
  { value: "generate", label: "Chiave nuova" },
  { value: "paste", label: "Chiave mia" },
] as const;
type Mode = (typeof MODES)[number]["value"];

function AccountDialog({
  domain,
  account,
  first,
  ftpsPorts,
  onClose,
  onDone,
}: {
  domain: string;
  /** null: se ne crea uno */
  account: Account | null;
  first: boolean;
  /** Le porte che FTPS apre; null se non è installato. */
  ftpsPorts: string | null;
  onClose: () => void;
  /** Sempre dopo un tentativo, anche fallito: l'account può essere cambiato. */
  onDone: (credentials: Credentials | null, saved: boolean) => void;
}) {
  const [username, setUsername] = useState(account?.username ?? (first ? suggestedName(domain) : ""));
  const [limited, setLimited] = useState(Boolean(account?.folder));
  const [folder, setFolder] = useState(account?.folder ?? "");
  const [changeAccess, setChangeAccess] = useState(account === null);
  const [mode, setMode] = useState<Mode>("password");
  const [password, setPassword] = useState(randomPassword);
  const [publicKey, setPublicKey] = useState("");
  const [wantsFtps, setWantsFtps] = useState(account?.ftps ?? false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const withPassword = changeAccess ? mode === "password" : !account?.fingerprint;
  const ftps = wantsFtps && withPassword && ftpsPorts !== null;
  const target = limited ? cleanPublicDir(folder) : "";
  const folderValid = !limited || (target !== "" && publicDirValid(folder));
  const accessValid =
    !changeAccess ||
    mode === "generate" ||
    (mode === "password" ? PASSWORD.test(password) : publicKey.trim() !== "");
  const valid = USERNAME.test(username) && folderValid && accessValid;

  const save = async () => {
    setBusy(true);
    setError(null);
    const access = !changeAccess
      ? {}
      : mode === "password"
        ? { password }
        : mode === "generate"
          ? { generateKey: true }
          : { publicKey: publicKey.trim() };
    const result = await post(`/api/sites/sftp/${account ? "update" : "create"}`, {
      domain,
      username,
      folder: target,
      ftps,
      ...(account ? { enabled: account.enabled } : {}),
      ...access,
    });
    setBusy(false);
    if (result.error) {
      setError(result.error);
      onDone(null, false);
      return;
    }
    onDone(
      changeAccess
        ? {
            username,
            password: mode === "password" ? password : null,
            privateKey: result.privateKey,
            ftps,
          }
        : null,
      true,
    );
  };

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent>
        <form
          className="flex min-w-0 flex-col gap-4"
          onSubmit={(event) => {
            event.preventDefault();
            if (valid && !busy) void save();
          }}
        >
          <DialogHeader>
            <DialogTitle>{account ? `Modifica ${account.username}` : "Nuovo account SFTP"}</DialogTitle>
            <DialogDescription>
              {account
                ? "Salvando si chiudono le connessioni aperte di questo account."
                : "Uno per persona: così puoi sospenderlo o toglierlo senza cambiare gli altri."}
            </DialogDescription>
          </DialogHeader>
          <fieldset disabled={busy} className="flex min-w-0 flex-col gap-4">
            {account ? null : (
              <div className="flex flex-col gap-2">
                <Label htmlFor="sftp-username">Nome utente</Label>
                <Input
                  id="sftp-username"
                  autoComplete="off"
                  spellCheck={false}
                  maxLength={32}
                  value={username}
                  onChange={(event) => setUsername(event.target.value.toLowerCase())}
                />
                {username !== "" && !USERNAME.test(username) ? (
                  <p className="text-xs text-destructive">
                    Da 3 a 32 caratteri: lettere minuscole senza accenti, cifre, - e _. Inizia con una
                    lettera.
                  </p>
                ) : null}
              </div>
            )}

            <div className="flex flex-col gap-2">
              <Label className="font-normal">
                <Checkbox
                  checked={limited}
                  onCheckedChange={(value) => setLimited(value === true)}
                />
                Mostra solo una cartella del sito
              </Label>
              {limited ? (
                <>
                  <Input
                    aria-label="Cartella"
                    className="font-mono"
                    autoComplete="off"
                    spellCheck={false}
                    placeholder="es. public/immagini"
                    value={folder}
                    onChange={(event) => setFolder(event.target.value)}
                  />
                  {folder !== "" && !folderValid ? (
                    <p className="text-xs text-destructive">
                      Solo lettere senza accenti, cifre, punti, - e _, con / tra una cartella e
                      l&apos;altra.
                    </p>
                  ) : null}
                  <p className="text-xs text-muted-foreground">
                    Deve esistere già. Serve a fare ordine, non a proteggere il resto: chi può caricare
                    un file .php dove il sito lo esegue arriva a tutti i file del sito.
                  </p>
                </>
              ) : null}
            </div>

            {account ? (
              <Label className="font-normal">
                <Checkbox
                  checked={changeAccess}
                  onCheckedChange={(value) => setChangeAccess(value === true)}
                />
                Cambia {account.fingerprint ? "la chiave" : "la password"}: con quella di adesso non si
                entrerà più
              </Label>
            ) : null}

            {changeAccess ? (
              <>
                <div className="grid gap-2 sm:grid-cols-3" role="group" aria-label="Come si entra">
                  {MODES.map((item) => (
                    <Button
                      key={item.value}
                      type="button"
                      variant={mode === item.value ? "default" : "outline"}
                      aria-pressed={mode === item.value}
                      onClick={() => setMode(item.value)}
                    >
                      {item.label}
                    </Button>
                  ))}
                </div>
                {mode === "password" ? (
                  <PasswordField
                    id="sftp-password"
                    min={PASSWORD_MIN}
                    value={password}
                    onChange={setPassword}
                  />
                ) : mode === "generate" ? (
                  <p className="text-xs text-muted-foreground">
                    Più sicura di una password. Nyra crea la coppia e ti fa scaricare la chiave privata,
                    una volta sola.
                  </p>
                ) : (
                  <div className="flex flex-col gap-2">
                    <Label htmlFor="sftp-public-key">Chiave pubblica</Label>
                    <Textarea
                      id="sftp-public-key"
                      className="font-mono text-xs break-all"
                      autoComplete="off"
                      spellCheck={false}
                      placeholder="ssh-ed25519 AAAA…"
                      value={publicKey}
                      onChange={(event) => setPublicKey(event.target.value)}
                    />
                  </div>
                )}
              </>
            ) : null}
            {ftpsPorts !== null ? (
              <div className="flex flex-col gap-2">
                <Label className="font-normal">
                  <Checkbox
                    checked={ftps}
                    disabled={!withPassword}
                    onCheckedChange={(value) => setWantsFtps(value === true)}
                  />
                  Consenti anche FTPS
                </Label>
                <p className="text-xs text-muted-foreground">
                  {withPassword
                    ? `Solo per i programmi che non hanno SFTP. Usa altre porte (${ftpsPorts}), che Nyra apre nel firewall.`
                    : "FTPS funziona solo con una password."}
                </p>
              </div>
            ) : null}
            {error ? (
              <p role="alert" className="text-sm whitespace-pre-wrap text-destructive">
                {error}
              </p>
            ) : null}
          </fieldset>
          <DialogFooter>
            <Button type="button" variant="outline" disabled={busy} onClick={onClose}>
              Annulla
            </Button>
            <Button type="submit" disabled={busy || !valid}>
              {busy ? "Preparo l'accesso…" : account ? "Salva" : "Crea account"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function CredentialsDialog({
  credentials,
  port,
  onClose,
}: {
  credentials: Credentials;
  port: number;
  onClose: () => void;
}) {
  const { username, password, privateKey } = credentials;
  const [saved, setSaved] = useState(privateKey === null);
  const fileName = `nyra-sftp-${username}`;

  const download = () => {
    const url = URL.createObjectURL(new Blob([privateKey ?? ""], { type: "text/plain" }));
    const link = document.createElement("a");
    link.href = url;
    link.download = fileName;
    link.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    setSaved(true);
  };

  // un clic fuori non deve far perdere ciò che non si può più rivedere
  return (
    <Dialog open>
      <DialogContent showCloseButton={false} onEscapeKeyDown={(event) => event.preventDefault()}>
        <DialogHeader>
          <DialogTitle>Dati per entrare</DialogTitle>
          <DialogDescription>
            {password
              ? "Copia la password adesso: Nyra non la conserva e dopo non si può più vedere."
              : privateKey
                ? "Scarica la chiave adesso: Nyra non la conserva e dopo non si può più recuperare."
                : "Si entra con la chiave privata che hai già."}
          </DialogDescription>
        </DialogHeader>
        <dl className="rounded-lg border px-3 py-1 text-sm">
          <CopyRow label="Protocollo" value="SFTP" copy={false} />
          <CopyRow label="Host" value={window.location.hostname} />
          <CopyRow label="Porta" value={String(port)} />
          <CopyRow label="Utente" value={username} />
          {password ? <CopyRow label="Password" value={password} /> : null}
        </dl>
        {credentials.ftps ? (
          <p className="text-xs text-muted-foreground">
            In FTPS cambiano solo il protocollo, «FTP con TLS esplicito», e la porta, 21.
          </p>
        ) : null}
        {privateKey ? (
          <Button onClick={download}>
            <DownloadIcon data-icon="inline-start" />
            Scarica {fileName}
          </Button>
        ) : null}
        <DialogFooter>
          <Button variant="outline" disabled={!saved} onClick={onClose}>
            Fatto
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function FtpsSection({
  site,
  ftps,
  canChange,
  onInstall,
  onCertificate,
}: {
  site: Site;
  ftps: Ftps;
  canChange: boolean;
  onInstall: () => void;
  onCertificate: (domain: string | null) => void;
}) {
  return (
    <div className="flex flex-col gap-3 border-t pt-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="flex items-center gap-2 text-sm font-medium">
          FTPS
          {ftps.installed ? (
            <Badge variant="outline">{ftps.active ? "attivo" : "spento"}</Badge>
          ) : null}
        </h3>
        {!ftps.installed && ftps.installable ? (
          <Button size="sm" variant="outline" disabled={!canChange} onClick={onInstall}>
            Installa
          </Button>
        ) : null}
      </div>
      <p className="text-xs text-muted-foreground">
        FTP cifrato con TLS, per i programmi che non hanno SFTP. L&apos;FTP in chiaro viene sempre
        rifiutato.{" "}
        {ftps.installed
          ? ftps.active
            ? ""
            : "Si accende quando lo consenti a un account, e si spegne da solo quando non lo usa più nessuno."
          : "Serve un piccolo server in più, vsftpd: acceso solo se qualche account lo usa."}
      </p>
      {ftps.warning ? (
        <p className="text-xs whitespace-pre-wrap text-amber-700 dark:text-amber-400">
          {ftps.warning}
        </p>
      ) : null}
      {ftps.active ? (
        <>
          <dl className="rounded-lg border px-3 py-1 text-sm">
            <CopyRow label="Protocollo" value="FTP con TLS esplicito" copy={false} />
            <CopyRow label="Porta" value={String(ftps.port)} />
            <CopyRow
              label="Certificato"
              value={ftps.certificate ? `di ${ftps.certificate}` : "creato da Nyra"}
              copy={false}
            />
            {ftps.fingerprint ? <CopyRow label="Impronta" value={ftps.fingerprint} /> : null}
          </dl>
          <p className="text-xs text-muted-foreground">
            {ftps.certificate
              ? `Chi si collega a ${ftps.certificate} non vede avvisi; con un altro indirizzo il programma chiede conferma.`
              : "La prima volta il programma chiede se fidarsi del certificato: l'impronta SHA-256 dev'essere questa."}{" "}
            Il certificato vale per tutti i siti. Se il server ha anche un firewall del provider, apri lì
            le porte {ftps.port} e {ftps.passive}.
          </p>
          <div className="flex flex-wrap gap-2">
            {site.certificateReady && ftps.certificate !== site.domain ? (
              <Button
                size="sm"
                variant="outline"
                disabled={!canChange}
                onClick={() => onCertificate(site.domain)}
              >
                Usa il certificato di {site.domain}
              </Button>
            ) : null}
            {ftps.certificate ? (
              <Button
                size="sm"
                variant="outline"
                disabled={!canChange}
                onClick={() => onCertificate(null)}
              >
                Torna a quello di Nyra
              </Button>
            ) : null}
          </div>
        </>
      ) : null}
    </div>
  );
}

export function SiteSftp({ site, isAdmin }: { site: Site; isAdmin: boolean }) {
  const { domain } = site;
  const [access, setAccess] = useState<SftpAccess | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [editing, setEditing] = useState<Account | "new" | null>(null);
  const [credentials, setCredentials] = useState<Credentials | null>(null);
  const [removing, setRemoving] = useState<Account | null>(null);
  const [busy, setBusy] = useState(false);
  const [jobId, setJobId] = useState<string | null>(null);
  const [jobOpen, setJobOpen] = useState(false);

  const load = useCallback(async () => {
    try {
      const response = await apiFetch(`/api/sites/sftp?domain=${encodeURIComponent(domain)}`);
      const body = (await response.json().catch(() => null)) as
        | (SftpAccess & { error?: string })
        | null;
      if (response.ok && body) {
        setAccess(body);
        setError(null);
      } else {
        setError(body?.error ?? `impossibile leggere gli account SFTP (HTTP ${response.status})`);
      }
    } catch {
      setError("server non raggiungibile");
    }
  }, [domain]);
  useEffect(() => void load(), [load]);

  const run = async (path: string, payload: object) => {
    setBusy(true);
    const result = await post(`/api/sites/${path}`, { domain, ...payload });
    await load();
    if (result.error) setError(result.error);
    setBusy(false);
  };

  const install = async () => {
    setBusy(true);
    const result = await post("/api/sites/ftps/install", {});
    setBusy(false);
    setError(result.error);
    if (result.jobId) {
      setJobId(result.jobId);
      setJobOpen(true);
    }
  };

  const ftps = access?.ftps ?? null;
  const accounts = access?.accounts ?? [];
  const port = access?.port ?? 22;
  const canChange = isAdmin && access?.supported === true && !busy;

  return (
    <Card>
      <CardHeader>
        <CardTitle>Account SFTP</CardTitle>
        <CardDescription>
          Per caricare e scaricare i file con FileZilla, WinSCP o Cyberduck, come con un account FTP
          ma con la connessione cifrata. Niente terminale: per quello c&apos;è la scheda SSH.
        </CardDescription>
        {isAdmin && access?.supported ? (
          <CardAction>
            <Button size="sm" disabled={busy} onClick={() => setEditing("new")}>
              <PlusIcon data-icon="inline-start" />
              Nuovo account
            </Button>
          </CardAction>
        ) : null}
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        {error ? (
          <p role="alert" className="text-sm whitespace-pre-wrap text-destructive">
            {error}
          </p>
        ) : null}
        {access === null && !error ? (
          <p className="text-sm text-muted-foreground">Caricamento…</p>
        ) : null}
        {access?.message ? (
          <p className="text-sm text-muted-foreground">Non disponibile: {access.message}.</p>
        ) : null}
        {access?.supported && accounts.length === 0 ? (
          <p className="text-sm text-muted-foreground">Non ci sono ancora account.</p>
        ) : null}

        {accounts.length > 0 ? (
          <>
            <dl className="rounded-lg border px-3 py-1 text-sm">
              <CopyRow label="Protocollo" value="SFTP" copy={false} />
              <CopyRow label="Host" value={window.location.hostname} />
              <CopyRow label="Porta" value={String(port)} />
            </dl>
            <p className="text-xs text-muted-foreground">
              Nel client scegli SFTP, non FTP. Se il pannello è dietro un proxy, come Cloudflare, al
              posto di {window.location.hostname} usa l&apos;IP del server. I file sono nella cartella
              /www.
            </p>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Utente</TableHead>
                  <TableHead>Cartella</TableHead>
                  <TableHead>Si entra con</TableHead>
                  <TableHead>Stato</TableHead>
                  <TableHead className="w-28">
                    <span className="sr-only">Azioni</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {accounts.map((account) => (
                  <TableRow key={account.username}>
                    <TableCell className="font-mono text-xs">{account.username}</TableCell>
                    <TableCell className="text-xs break-all whitespace-normal">
                      {account.folder ? (
                        <span className="font-mono">{account.folder}</span>
                      ) : (
                        "Tutto il sito"
                      )}
                    </TableCell>
                    <TableCell>
                      <span
                        className="flex items-center gap-2"
                        title={account.fingerprint ?? undefined}
                      >
                        {account.fingerprint ? (
                          <KeyRoundIcon className="size-4 text-muted-foreground" />
                        ) : (
                          <RectangleEllipsisIcon className="size-4 text-muted-foreground" />
                        )}
                        {account.fingerprint ? "Chiave" : "Password"}
                      </span>
                      {account.ftps ? (
                        <span className="text-xs text-muted-foreground">anche in FTPS</span>
                      ) : null}
                    </TableCell>
                    <TableCell className="whitespace-normal">
                      {account.enabled ? (
                        <Badge variant="secondary" className="text-emerald-600 dark:text-emerald-400">
                          attivo
                        </Badge>
                      ) : (
                        <Badge variant="outline">sospeso</Badge>
                      )}
                      {account.enabled && account.warning ? (
                        <p className="mt-1 text-xs text-amber-700 dark:text-amber-400">
                          {account.warning}
                        </p>
                      ) : null}
                    </TableCell>
                    <TableCell>
                      <div className="flex justify-end">
                        <Button
                          variant="ghost"
                          size="icon"
                          className="size-8"
                          disabled={!canChange}
                          aria-label={`Modifica ${account.username}`}
                          title="Modifica"
                          onClick={() => setEditing(account)}
                        >
                          <PencilIcon />
                        </Button>
                        <Button
                          variant="ghost"
                          size="icon"
                          className="size-8"
                          disabled={!canChange}
                          aria-label={`${account.enabled ? "Sospendi" : "Riattiva"} ${account.username}`}
                          title={account.enabled ? "Sospendi" : "Riattiva"}
                          onClick={() =>
                            void run("sftp/update", {
                              username: account.username,
                              folder: account.folder,
                              enabled: !account.enabled,
                              ftps: account.ftps,
                            })
                          }
                        >
                          {account.enabled ? <PauseIcon /> : <PlayIcon />}
                        </Button>
                        <Button
                          variant="ghost"
                          size="icon"
                          className="size-8 text-destructive"
                          disabled={!canChange}
                          aria-label={`Elimina ${account.username}`}
                          title="Elimina"
                          onClick={() => setRemoving(account)}
                        >
                          <Trash2Icon />
                        </Button>
                      </div>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </>
        ) : null}

        {ftps && (ftps.installed || ftps.installable) ? (
          <FtpsSection
            site={site}
            ftps={ftps}
            canChange={canChange}
            onInstall={() => void install()}
            onCertificate={(chosen) => void run("ftps/certificate", { domain: chosen })}
          />
        ) : null}
      </CardContent>

      {editing ? (
        <AccountDialog
          domain={domain}
          account={editing === "new" ? null : editing}
          first={accounts.length === 0}
          ftpsPorts={ftps?.installed ? `${ftps.port} e ${ftps.passive}` : null}
          onClose={() => setEditing(null)}
          onDone={(created, saved) => {
            if (saved) setEditing(null);
            setCredentials(created);
            void load();
          }}
        />
      ) : null}
      {credentials ? (
        <CredentialsDialog
          credentials={credentials}
          port={port}
          onClose={() => setCredentials(null)}
        />
      ) : null}
      <JobLogDialog
        open={jobOpen}
        onOpenChange={setJobOpen}
        jobId={jobId}
        title="Installazione di FTPS"
        pollPath="/api/sites/job"
        onSettled={() => void load()}
      />
      <AlertDialog open={removing !== null} onOpenChange={(open) => !open && setRemoving(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Eliminare l&apos;account {removing?.username}?</AlertDialogTitle>
            <AlertDialogDescription>
              Chi lo usa non entra più e le sue connessioni aperte si chiudono. I file del sito restano.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                if (removing) void run("sftp/delete", { username: removing.username });
                setRemoving(null);
              }}
            >
              Elimina
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Card>
  );
}
