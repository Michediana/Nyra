import { useEffect, useState } from "react";
import { CloudUploadIcon, RefreshCwIcon, SettingsIcon, UnplugIcon } from "lucide-react";
import { CopyButton } from "~/components/db-dialogs";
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
import { apiFetch } from "~/lib/api";

/** DbBackupRemote in @nyra/protocol. */
export type Remote = {
  kind: "s3" | "sftp";
  folder: string;
  keep: number;
  endpoint: string;
  region: string;
  bucket: string;
  accessKey: string;
  host: string;
  port: number;
  username: string;
  hostKey: string;
  auth: "password" | "key";
  known: boolean;
  lastSuccess: string | null;
  lastAttempt: string | null;
  lastError: string | null;
};

const formatTime = (date: string) =>
  new Date(date).toLocaleString("it-IT", { dateStyle: "medium", timeStyle: "short" });

async function post<T>(path: string, payload: object): Promise<T> {
  const response = await apiFetch(`/api/db/backups/${path}`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify(payload),
  }).catch(() => {
    throw new Error("server non raggiungibile");
  });
  const body = (await response.json().catch(() => null)) as (T & { error?: string }) | null;
  if (!response.ok || !body) {
    throw new Error(body?.error ?? `operazione fallita (HTTP ${response.status})`);
  }
  return body;
}

const messageOf = (error: unknown) => (error instanceof Error ? error.message : String(error));

function Field({
  id,
  label,
  hint,
  ...input
}: { id: string; label: string; hint?: string } & React.ComponentProps<"input">) {
  return (
    <div className="flex flex-col gap-2">
      <Label htmlFor={id}>{label}</Label>
      <Input id={id} autoComplete="off" spellCheck={false} {...input} />
      {hint ? <p className="text-xs text-muted-foreground">{hint}</p> : null}
    </div>
  );
}

function RemoteDialog({
  remote,
  onClose,
  onSaved,
}: {
  remote: Remote | null;
  onClose: () => void;
  onSaved: (jobId: string | null) => void;
}) {
  const [kind, setKind] = useState(remote?.kind ?? "s3");
  const [auth, setAuth] = useState(remote?.auth ?? "password");
  const [form, setForm] = useState({
    folder: remote?.folder ?? `nyra-${window.location.hostname.replace(/[^A-Za-z0-9.-]/g, "")}`,
    endpoint: remote?.endpoint ?? "",
    region: remote?.region ?? "",
    bucket: remote?.bucket ?? "",
    accessKey: remote?.accessKey ?? "",
    secretKey: "",
    host: remote?.host ?? "",
    port: String(remote?.port || 22),
    username: remote?.username ?? "",
    password: "",
  });
  const [keepAll, setKeepAll] = useState(remote?.keep === 0);
  const [keep, setKeep] = useState(String(remote?.keep || 30));
  const [hostKey, setHostKey] = useState<string | null>(null); // da confermare
  const [publicKey, setPublicKey] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const needsKey = kind === "sftp" && auth === "key" && publicKey === null;
  useEffect(() => {
    if (!needsKey) return;
    post<{ publicKey: string }>("remote/key", {}).then(
      (result) => setPublicKey(result.publicKey),
      (failure: unknown) => setError(messageOf(failure)),
    );
  }, [needsKey]);

  const bind = (name: keyof typeof form) => ({
    id: `remote-${name}`,
    value: form[name],
    onChange: (event: React.ChangeEvent<HTMLInputElement>) => {
      setForm({ ...form, [name]: event.target.value });
      setHostKey(null);
    },
  });
  // senza riscriverlo resta quello salvato, che l'agent usa solo se il resto non cambia
  const sameS3 =
    remote?.kind === "s3" &&
    remote.endpoint === form.endpoint.replace(/\/$/, "") &&
    remote.accessKey === form.accessKey;
  const sameHost =
    remote?.kind === "sftp" && remote.host === form.host && String(remote.port) === form.port;
  const samePassword =
    sameHost && remote.username === form.username && remote.auth === "password";
  const keepNumber = keepAll ? 0 : Number(keep);
  const valid =
    form.folder !== "" &&
    (keepAll || (Number.isInteger(keepNumber) && keepNumber >= 1 && keepNumber <= 3650)) &&
    (kind === "s3"
      ? /^https?:\/\/[^/]+\/?$/.test(form.endpoint) &&
        form.region !== "" &&
        form.bucket !== "" &&
        form.accessKey !== "" &&
        (sameS3 || form.secretKey !== "")
      : form.host !== "" &&
        Number(form.port) >= 1 &&
        Number(form.port) <= 65535 &&
        form.username !== "" &&
        (auth === "key" ? publicKey !== null : samePassword || form.password !== ""));

  const save = async (confirmed: string | null) => {
    setBusy(true);
    setError(null);
    try {
      const secret = kind === "s3" ? form.secretKey : form.password;
      const known = confirmed ?? (sameHost ? remote.hostKey : "");
      const result = await post<{ saved: boolean; hostKey: string | null; jobId: string | null }>(
        "remote",
        kind === "s3"
          ? {
              kind,
              folder: form.folder,
              keep: keepNumber,
              endpoint: form.endpoint,
              region: form.region,
              bucket: form.bucket,
              accessKey: form.accessKey,
              ...(secret ? { secretKey: secret } : {}),
            }
          : {
              kind,
              folder: form.folder,
              keep: keepNumber,
              host: form.host,
              port: Number(form.port),
              username: form.username,
              auth,
              ...(auth === "password" && secret ? { password: secret } : {}),
              ...(known ? { hostKey: known } : {}),
            },
      );
      if (result.saved) onSaved(result.jobId);
      else setHostKey(result.hostKey);
    } catch (failure) {
      setError(messageOf(failure));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-h-[90svh] overflow-y-auto sm:max-w-lg">
        <form
          className="flex flex-col gap-4"
          onSubmit={(event) => {
            event.preventDefault();
            if (valid && !busy) void save(hostKey);
          }}
        >
          <DialogHeader>
            <DialogTitle>Copie fuori dal server</DialogTitle>
            <DialogDescription>
              Ogni backup viene copiato anche lì, appena è pronto. Le credenziali restano su questo
              server, leggibili solo da root.
            </DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-2">
            <Label htmlFor="remote-kind">Destinazione</Label>
            <Select
              value={kind}
              onValueChange={(value) => {
                setKind(value === "sftp" ? "sftp" : "s3");
                setHostKey(null);
              }}
            >
              <SelectTrigger id="remote-kind" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="s3">S3 o compatibile (Amazon, Cloudflare R2, Backblaze…)</SelectItem>
                  <SelectItem value="sftp">SFTP (un altro server o uno spazio di backup)</SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
          </div>
          {kind === "s3" ? (
            <>
              <Field
                {...bind("endpoint")}
                label="Indirizzo"
                placeholder="https://s3.eu-central-1.amazonaws.com"
                hint={
                  form.endpoint.startsWith("http://")
                    ? "Con http i backup viaggiano in chiaro: usalo solo in una rete privata."
                    : "Quello del servizio, senza il nome del bucket."
                }
              />
              <div className="grid grid-cols-2 gap-4">
                <Field {...bind("region")} label="Regione" placeholder="eu-central-1" />
                <Field {...bind("bucket")} label="Bucket" />
              </div>
              <Field {...bind("accessKey")} label="Chiave di accesso" />
              <Field
                {...bind("secretKey")}
                label="Chiave segreta"
                type="password"
                autoComplete="new-password"
                placeholder={sameS3 ? "Quella salvata" : undefined}
              />
            </>
          ) : (
            <>
              <div className="grid grid-cols-[1fr_6rem] gap-4">
                <Field {...bind("host")} label="Server" placeholder="backup.esempio.it" />
                <Field {...bind("port")} label="Porta" type="number" min={1} max={65535} />
              </div>
              <Field {...bind("username")} label="Utente" />
              <div className="flex flex-col gap-2">
                <Label htmlFor="remote-auth">Accesso con</Label>
                <Select
                  value={auth}
                  onValueChange={(value) => setAuth(value === "key" ? "key" : "password")}
                >
                  <SelectTrigger id="remote-auth" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value="password">Password</SelectItem>
                      <SelectItem value="key">Chiave SSH di Nyra</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </div>
              {auth === "password" ? (
                <Field
                  {...bind("password")}
                  label="Password"
                  type="password"
                  autoComplete="new-password"
                  placeholder={samePassword ? "Quella salvata" : undefined}
                />
              ) : publicKey ? (
                <div className="flex flex-col gap-2 text-sm">
                  <p>Aggiungi questa riga alle chiavi autorizzate dell&apos;altro server:</p>
                  <div className="flex items-center gap-2 rounded-lg border px-3 py-1.5">
                    <code id="remote-public-key" className="min-w-0 flex-1 text-xs break-all">
                      {publicKey}
                    </code>
                    <CopyButton label="la chiave" value={publicKey} />
                  </div>
                </div>
              ) : null}
            </>
          )}
          <Field
            {...bind("folder")}
            label="Cartella"
            hint="Se copi più server nello stesso posto, usa una cartella diversa per ognuno. Se reinstalli questo, riscrivi la stessa per ritrovare i backup."
          />
          <div className="flex flex-col gap-2">
            <Label htmlFor="remote-keep">Backup automatici da tenere lì, per ogni database</Label>
            <div className="flex items-center gap-4">
              <Input
                id="remote-keep"
                type="number"
                min={1}
                max={3650}
                className="w-28"
                disabled={keepAll}
                value={keepAll ? "" : keep}
                onChange={(event) => setKeep(event.target.value)}
              />
              <Label className="font-normal">
                <Checkbox
                  checked={keepAll}
                  onCheckedChange={(value) => setKeepAll(value === true)}
                />
                Tutti
              </Label>
            </div>
            <p className="text-xs text-muted-foreground">
              Quelli fatti a mano e quelli di sicurezza non si eliminano mai da soli.
            </p>
          </div>
          {hostKey ? (
            <div
              role="alert"
              className="flex flex-col gap-1 rounded-lg border border-amber-500/50 bg-amber-500/10 px-4 py-3 text-sm"
            >
              <p className="font-medium">
                {sameHost ? "La chiave di questo server è cambiata" : "È il server giusto?"}
              </p>
              <p>
                {sameHost
                  ? "Se non è stato reinstallato, qualcuno potrebbe essersi messo in mezzo. "
                  : ""}
                Confronta l&apos;impronta con quella indicata dal fornitore o da chi lo gestisce:
              </p>
              <code className="text-xs break-all">{hostKey}</code>
            </div>
          ) : null}
          {error ? (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          ) : null}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose}>
              Annulla
            </Button>
            <Button type="submit" disabled={!valid || busy}>
              {busy ? "Provo…" : hostKey ? "È quello giusto, salva" : "Prova e salva"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function RemoteCard({
  remote,
  isAdmin,
  canSync,
  onJob,
  onChanged,
}: {
  remote: Remote | null;
  isAdmin: boolean;
  canSync: boolean;
  onJob: (jobId: string, title: string) => void;
  onChanged: () => void;
}) {
  const [editing, setEditing] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [failure, setFailure] = useState<string | null>(null);

  return (
    <Card>
      <CardHeader>
        <CardTitle>Copie fuori dal server</CardTitle>
        <CardDescription>
          {remote
            ? `${remote.kind === "s3" ? `${remote.bucket} su ${remote.endpoint.replace(/^https?:\/\//, "")}` : `${remote.host} (SFTP)`}, cartella ${remote.folder} · ${remote.keep === 0 ? "tiene tutto" : `tiene ${remote.keep} backup automatici per database`}`
            : "Oggi i backup sono solo su questo server: se si guasta, si perdono insieme ai database."}
        </CardDescription>
      </CardHeader>
      {remote || failure ? (
        <CardContent className="flex flex-col gap-1 text-sm">
          {failure ? (
            <p role="alert" className="text-destructive">
              {failure}
            </p>
          ) : null}
          {remote?.lastError ? (
            <p className="text-destructive">
              Ultima copia non riuscita
              {remote.lastAttempt ? ` (${formatTime(remote.lastAttempt)})` : ""}: {remote.lastError}
            </p>
          ) : null}
          {remote && !remote.known && !remote.lastError ? (
            <p>Sto leggendo l&apos;elenco delle copie…</p>
          ) : null}
          {remote?.lastSuccess ? (
            <p className="text-xs text-muted-foreground">
              Ultima verifica riuscita: {formatTime(remote.lastSuccess)}
            </p>
          ) : null}
        </CardContent>
      ) : null}
      <CardFooter className="flex flex-wrap gap-2">
        {remote ? (
          <>
            <Button
              size="sm"
              disabled={!canSync}
              onClick={() => {
                setFailure(null);
                post<{ jobId: string }>("remote/sync", {}).then(
                  ({ jobId }) => onJob(jobId, "Copia fuori dal server"),
                  (error: unknown) => setFailure(messageOf(error)),
                );
              }}
            >
              <RefreshCwIcon data-icon="inline-start" />
              Copia ora
            </Button>
            <Button variant="outline" size="sm" disabled={!isAdmin} onClick={() => setEditing(true)}>
              <SettingsIcon data-icon="inline-start" />
              Modifica
            </Button>
            <Button
              variant="outline"
              size="sm"
              disabled={!isAdmin}
              onClick={() => setRemoving(true)}
            >
              <UnplugIcon data-icon="inline-start" />
              Scollega
            </Button>
          </>
        ) : (
          <Button size="sm" disabled={!isAdmin} onClick={() => setEditing(true)}>
            <CloudUploadIcon data-icon="inline-start" />
            Configura
          </Button>
        )}
      </CardFooter>

      {editing ? (
        <RemoteDialog
          remote={remote}
          onClose={() => setEditing(false)}
          onSaved={(jobId) => {
            setEditing(false);
            if (jobId) onJob(jobId, "Copia fuori dal server");
            else onChanged();
          }}
        />
      ) : null}
      <AlertDialog open={removing} onOpenChange={setRemoving}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Scollegare la destinazione?</AlertDialogTitle>
            <AlertDialogDescription>
              I prossimi backup resteranno solo su questo server. Le copie già fatte non si toccano:
              per ritrovarle basterà configurare la stessa destinazione.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                setFailure(null);
                post("remote/remove", {}).then(onChanged, (error: unknown) =>
                  setFailure(messageOf(error)),
                );
              }}
            >
              Scollega
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Card>
  );
}
