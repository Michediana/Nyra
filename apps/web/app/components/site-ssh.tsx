import { useCallback, useEffect, useState } from "react";
import { DownloadIcon, KeyRoundIcon, PlusIcon, Trash2Icon } from "lucide-react";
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
import { Textarea } from "~/components/ui/textarea";
import { apiFetch } from "~/lib/api";
import { post, type Site } from "~/lib/sites";

type SshKey = { name: string; type: string; fingerprint: string; createdAt: string };

type SshAccess = {
  supported: boolean;
  message: string | null;
  username: string | null;
  port: number | null;
  warning: string | null;
  keys: SshKey[];
};

function CommandRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex items-center gap-2 border-b py-1.5 last:border-b-0">
      <dt className="w-24 shrink-0 text-muted-foreground">{label}</dt>
      <dd className="min-w-0 flex-1 font-mono text-xs break-all">{value}</dd>
      <CopyButton label={label} value={value} />
    </div>
  );
}

function KeyDialog({
  domain,
  onClose,
  onAdded,
}: {
  domain: string;
  onClose: () => void;
  onAdded: () => void;
}) {
  const [name, setName] = useState("");
  const [mode, setMode] = useState<"generate" | "paste">("generate");
  const [publicKey, setPublicKey] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [privateKey, setPrivateKey] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);
  const fileName = `nyra-${domain}`;
  const pasted = publicKey.trim();

  const add = async () => {
    setBusy(true);
    const result = await post("/api/sites/ssh/key-add", {
      domain,
      name: name.trim(),
      ...(mode === "paste" ? { publicKey: pasted } : {}),
    });
    setBusy(false);
    setError(result.error);
    if (result.error) return;
    onAdded();
    if (result.privateKey) setPrivateKey(result.privateKey);
    else onClose();
  };

  const download = () => {
    const url = URL.createObjectURL(new Blob([privateKey ?? ""], { type: "text/plain" }));
    const link = document.createElement("a");
    link.href = url;
    link.download = fileName;
    link.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    setSaved(true);
  };

  if (privateKey) {
    return (
      <Dialog open onOpenChange={(open) => !open && saved && onClose()}>
        <DialogContent showCloseButton={false}>
          <DialogHeader>
            <DialogTitle>Scarica la chiave privata</DialogTitle>
            <DialogDescription>
              Nyra non la conserva: chiusa questa finestra non si può più recuperare. Chi ha questo
              file entra nel sito.
            </DialogDescription>
          </DialogHeader>
          <Button onClick={download}>
            <DownloadIcon data-icon="inline-start" />
            Scarica {fileName}
          </Button>
          <p className="text-xs text-muted-foreground">
            Su Mac e Linux spostala in <span className="font-mono">~/.ssh</span> e proteggila con{" "}
            <span className="font-mono">chmod 600 ~/.ssh/{fileName}</span>: altrimenti ssh la
            rifiuta.
          </p>
          <DialogFooter>
            <Button variant="outline" disabled={!saved} onClick={onClose}>
              Fatto
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    );
  }

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent>
        <form
          className="flex min-w-0 flex-col gap-4"
          onSubmit={(event) => {
            event.preventDefault();
            void add();
          }}
        >
          <DialogHeader>
            <DialogTitle>Nuova chiave SSH</DialogTitle>
            <DialogDescription>
              Una per persona o computer: così se ne può togliere una senza cambiare le altre.
            </DialogDescription>
          </DialogHeader>
          <fieldset disabled={busy} className="flex min-w-0 flex-col gap-4">
            <div className="flex flex-col gap-2">
              <Label htmlFor="ssh-key-name">Nome</Label>
              <Input
                id="ssh-key-name"
                autoComplete="off"
                maxLength={64}
                placeholder="es. Portatile di Anna"
                value={name}
                onChange={(event) => setName(event.target.value)}
              />
            </div>
            <div className="grid gap-2 sm:grid-cols-2" role="group" aria-label="Da dove arriva la chiave">
              <Button
                type="button"
                variant={mode === "generate" ? "default" : "outline"}
                aria-pressed={mode === "generate"}
                onClick={() => setMode("generate")}
              >
                Creala per me
              </Button>
              <Button
                type="button"
                variant={mode === "paste" ? "default" : "outline"}
                aria-pressed={mode === "paste"}
                onClick={() => setMode("paste")}
              >
                Ne ho già una
              </Button>
            </div>
            {mode === "paste" ? (
              <div className="flex flex-col gap-2">
                <Label htmlFor="ssh-public-key">Chiave pubblica</Label>
                <Textarea
                  id="ssh-public-key"
                  className="font-mono text-xs break-all"
                  autoComplete="off"
                  spellCheck={false}
                  placeholder="ssh-ed25519 AAAA…"
                  value={publicKey}
                  onChange={(event) => setPublicKey(event.target.value)}
                />
                <p className="text-xs text-muted-foreground">
                  Il contenuto del file che finisce con .pub, di solito{" "}
                  <span className="font-mono">~/.ssh/id_ed25519.pub</span>.
                </p>
              </div>
            ) : (
              <p className="text-xs text-muted-foreground">
                Nyra crea la coppia e ti fa scaricare la chiave privata, una volta sola.
              </p>
            )}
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
            <Button
              type="submit"
              disabled={busy || name.trim() === "" || (mode === "paste" && pasted === "")}
            >
              {busy ? "Preparo l'accesso…" : mode === "paste" ? "Aggiungi" : "Crea chiave"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function SiteSsh({ site, isAdmin }: { site: Site; isAdmin: boolean }) {
  const { domain } = site;
  const [access, setAccess] = useState<SshAccess | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState<SshKey | null>(null);
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    try {
      const response = await apiFetch(`/api/sites/ssh?domain=${encodeURIComponent(domain)}`);
      const body = (await response.json().catch(() => null)) as
        | (SshAccess & { error?: string })
        | null;
      if (response.ok && body) {
        setAccess(body);
        setError(null);
      } else {
        setError(body?.error ?? `impossibile leggere l'accesso SSH (HTTP ${response.status})`);
      }
    } catch {
      setError("server non raggiungibile");
    }
  }, [domain]);
  useEffect(() => void load(), [load]);

  const remove = async (key: SshKey) => {
    setBusy(true);
    const result = await post("/api/sites/ssh/key-remove", {
      domain,
      fingerprint: key.fingerprint,
    });
    await load();
    setError(result.error);
    setBusy(false);
  };

  const keys = access?.keys ?? [];
  const port = access?.port ?? 22;
  const target = `${access?.username ?? ""}@${window.location.hostname}`;
  const identity = `-i ~/.ssh/nyra-${domain}`;

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          Accesso SSH
          {access?.supported ? (
            keys.length > 0 ? (
              <Badge variant="secondary" className="text-emerald-600 dark:text-emerald-400">
                attivo
              </Badge>
            ) : (
              <Badge variant="outline">spento</Badge>
            )
          ) : null}
        </CardTitle>
        <CardDescription>
          Per lanciare comandi e copiare file. Chi entra vede solo questo sito: non gli altri, né la
          configurazione del server. Per dare solo i file usa la scheda SFTP.
        </CardDescription>
        {isAdmin && access?.supported ? (
          <CardAction>
            <Button size="sm" disabled={busy} onClick={() => setAdding(true)}>
              <PlusIcon data-icon="inline-start" />
              Aggiungi chiave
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
        {access?.warning ? (
          <div className="rounded-lg border border-amber-500/50 bg-amber-500/10 px-4 py-3 text-sm whitespace-pre-wrap text-amber-700 dark:text-amber-400">
            {access.warning}
          </div>
        ) : null}

        {access?.supported && keys.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            Si entra solo con una chiave, mai con una password. L&apos;accesso si accende con la
            prima chiave e si spegne quando togli l&apos;ultima.
          </p>
        ) : null}

        {access?.supported && access.username ? (
          <>
            <dl className="rounded-lg border px-3 py-1 text-sm">
              <CommandRow
                label="Terminale"
                value={`ssh ${identity} ${port === 22 ? "" : `-p ${port} `}${target}`}
              />
              <CommandRow
                label="File (SFTP)"
                value={`sftp ${identity} ${port === 22 ? "" : `-P ${port} `}${target}`}
              />
            </dl>
            <p className="text-xs text-muted-foreground">
              Dopo -i va il percorso della tua chiave privata. Se il pannello è dietro un proxy, come
              Cloudflare, al posto di {window.location.hostname} usa l&apos;IP del server. Si parte
              dalla cartella del sito e ci sono php, node, npm e mysql, se installati
              dall&apos;App Store; i programmi che metti in ~/bin, come Composer o WP-CLI, si usano
              col loro nome.
            </p>
          </>
        ) : null}

        {keys.length > 0 ? (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Chiave</TableHead>
                <TableHead>Impronta</TableHead>
                <TableHead>Aggiunta</TableHead>
                <TableHead className="w-12">
                  <span className="sr-only">Azioni</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {keys.map((key) => (
                <TableRow key={key.fingerprint}>
                  <TableCell className="font-medium">
                    <span className="flex items-center gap-2">
                      <KeyRoundIcon className="size-4 text-muted-foreground" />
                      {key.name}
                    </span>
                  </TableCell>
                  <TableCell>
                    <span className="block text-xs text-muted-foreground">{key.type}</span>
                    <span className="font-mono text-xs">{key.fingerprint}</span>
                  </TableCell>
                  <TableCell>{new Date(key.createdAt).toLocaleDateString("it-IT")}</TableCell>
                  <TableCell>
                    <Button
                      variant="ghost"
                      size="icon"
                      className="size-8 text-destructive"
                      disabled={!isAdmin || busy || !access?.supported}
                      aria-label={`Togli la chiave ${key.name}`}
                      onClick={() => setRemoving(key)}
                    >
                      <Trash2Icon />
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        ) : null}
      </CardContent>

      {adding ? (
        <KeyDialog domain={domain} onClose={() => setAdding(false)} onAdded={() => void load()} />
      ) : null}
      <AlertDialog open={removing !== null} onOpenChange={(open) => !open && setRemoving(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Togliere la chiave {removing?.name}?</AlertDialogTitle>
            <AlertDialogDescription>
              Chi la usa non entra più. Si chiudono tutte le sessioni SSH aperte su questo sito, anche
              quelle con altre chiavi.
              {keys.length === 1 ? " È l'ultima: l'accesso SSH si spegne." : ""}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Annulla</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                if (removing) void remove(removing);
                setRemoving(null);
              }}
            >
              Togli
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Card>
  );
}
