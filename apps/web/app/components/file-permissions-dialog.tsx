import { useEffect, useState } from "react";
import { Button } from "~/components/ui/button";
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
import { apiFetch } from "~/lib/api";
import { startFileJob, waitFileJob } from "~/lib/archives";

export type PermissionTarget = {
  name: string;
  type: "directory" | "file";
  permissions: string;
  owner: string | null;
  group: string | null;
};

type Accounts = { users: string[]; groups: string[]; site: { owner: string; group: string } | null };

const WHO = ["Proprietario", "Gruppo", "Altri"];
const WHAT = ["Lettura", "Scrittura", "Esecuzione"];

/** "drwxr-x---" → "750" */
function toOctal(permissions: string): string {
  const bits = permissions.slice(-9);
  return [0, 3, 6]
    .map((start) => [4, 2, 1].reduce((sum, value, index) => sum + (bits[start + index] === "-" ? 0 : value), 0))
    .join("");
}

const valid = (mode: string) => /^[0-7]{3}$/.test(mode);

/** Il valore comune a tutte le voci, altrimenti fallback. */
function common(values: string[], fallback: string): string {
  return values.length > 0 && values.every((value) => value === values[0]) ? values[0]! : fallback;
}

function ModeEditor({ id, title, enabled, onEnabled, mode, onMode }: {
  id: string;
  title: string;
  enabled: boolean;
  onEnabled: (enabled: boolean) => void;
  mode: string;
  onMode: (mode: string) => void;
}) {
  const digits = valid(mode) ? [...mode].map(Number) : [0, 0, 0];
  return (
    <fieldset className="flex flex-col gap-2 rounded-lg border p-3">
      <div className="flex items-center justify-between gap-2">
        <Label>
          <Checkbox checked={enabled} onCheckedChange={(checked) => onEnabled(checked === true)} />
          {title}
        </Label>
        <Input
          id={id}
          aria-label={`${title}, in cifre`}
          className="h-8 w-20 font-mono"
          value={mode}
          disabled={!enabled}
          inputMode="numeric"
          maxLength={3}
          autoComplete="off"
          pattern="[0-7]{3}"
          title="Tre cifre da 0 a 7, per esempio 644"
          required={enabled}
          onChange={(event) => onMode(event.target.value)}
        />
      </div>
      {enabled ? (
        <div className="grid grid-cols-4 items-center gap-y-2 text-sm">
          <span />
          {WHAT.map((what) => (
            <span key={what} className="text-xs text-muted-foreground">{what}</span>
          ))}
          {WHO.map((who, row) => (
            <div key={who} className="contents">
              <span>{who}</span>
              {[4, 2, 1].map((bit, column) => (
                <Checkbox
                  key={bit}
                  aria-label={`${title}: ${who}, ${WHAT[column]}`}
                  checked={(digits[row]! & bit) !== 0}
                  onCheckedChange={() =>
                    onMode(digits.map((digit, index) => (index === row ? digit ^ bit : digit)).join(""))
                  }
                />
              ))}
            </div>
          ))}
        </div>
      ) : null}
    </fieldset>
  );
}

function PermissionsForm({ path, targets, isAdmin, onClose, onDone }: {
  path: string;
  targets: PermissionTarget[];
  isAdmin: boolean;
  onClose: () => void;
  onDone: () => void;
}) {
  const folders = targets.filter((target) => target.type === "directory");
  const files = targets.filter((target) => target.type === "file");
  const [recursive, setRecursive] = useState(false);
  const [changeFolders, setChangeFolders] = useState(folders.length > 0);
  const [changeFiles, setChangeFiles] = useState(files.length > 0);
  const [folderMode, setFolderMode] = useState(() => common(folders.map((item) => toOctal(item.permissions)), "755"));
  const [fileMode, setFileMode] = useState(() => common(files.map((item) => toOctal(item.permissions)), "644"));
  const initialOwner = common(targets.map((target) => target.owner ?? ""), "");
  const initialGroup = common(targets.map((target) => target.group ?? ""), "");
  const [changeOwner, setChangeOwner] = useState(false);
  const [owner, setOwner] = useState(initialOwner);
  const [group, setGroup] = useState(initialGroup);
  const [accounts, setAccounts] = useState<Accounts | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const first = `${path === "/" ? "" : path}/${targets[0]!.name}`;
  useEffect(() => {
    if (!isAdmin) return;
    let cancelled = false;
    // senza elenco i nomi si possono comunque scrivere a mano
    apiFetch(`/api/files/accounts?path=${encodeURIComponent(first)}`)
      .then(async (response) => {
        if (response.ok && !cancelled) setAccounts((await response.json()) as Accounts);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [isAdmin, first]);

  const showFiles = files.length > 0 || recursive;
  const sendFolders = folders.length > 0 && changeFolders;
  const sendFiles = showFiles && changeFiles;
  const sendOwner = changeOwner && (owner.trim() !== "" || group.trim() !== "");
  const loose = [sendFolders ? folderMode : "", sendFiles ? fileMode : ""].some(
    (mode) => valid(mode) && (Number(mode[2]) & 2) !== 0,
  );

  const apply = async () => {
    setBusy(true);
    setError(null);
    try {
      const jobId = await startFileJob("permissions", {
        path,
        names: targets.map((target) => target.name),
        recursive,
        ...(sendFolders ? { folderMode } : {}),
        ...(sendFiles ? { fileMode } : {}),
        ...(changeOwner && owner.trim() ? { owner: owner.trim() } : {}),
        ...(changeOwner && group.trim() ? { group: group.trim() } : {}),
      });
      if (jobId) await waitFileJob(jobId);
      onDone();
      onClose();
    } catch (reason) {
      setError((reason as Error).message);
      onDone(); // una parte può essere già cambiata
    }
    setBusy(false);
  };

  return (
    <form
      className="contents"
      onSubmit={(event) => {
        event.preventDefault();
        void apply();
      }}
    >
      <DialogHeader>
        <DialogTitle>Permessi e proprietario</DialogTitle>
        <DialogDescription className="break-all">
          {targets.length === 1 ? first : `${targets.length} elementi in ${path}`}
        </DialogDescription>
      </DialogHeader>
      <div className="flex max-h-[65vh] flex-col gap-3 overflow-y-auto">
        {folders.length > 0 ? (
          <Label className="items-start rounded-lg border p-3 font-normal">
            <Checkbox
              checked={recursive}
              onCheckedChange={(checked) => setRecursive(checked === true)}
            />
            <span>
              Applica anche a tutto il contenuto
              <span className="block text-xs text-muted-foreground">
                Sottocartelle e file compresi. I valori di prima non si possono recuperare.
              </span>
            </span>
          </Label>
        ) : null}
        {folders.length > 0 ? (
          <ModeEditor
            id="folder-mode"
            title="Permessi delle cartelle"
            enabled={changeFolders}
            onEnabled={setChangeFolders}
            mode={folderMode}
            onMode={setFolderMode}
          />
        ) : null}
        {showFiles ? (
          <ModeEditor
            id="file-mode"
            title="Permessi dei file"
            enabled={changeFiles}
            onEnabled={setChangeFiles}
            mode={fileMode}
            onMode={setFileMode}
          />
        ) : null}
        {isAdmin ? (
          <fieldset className="flex flex-col gap-3 rounded-lg border p-3">
            <Label>
              <Checkbox checked={changeOwner} onCheckedChange={(checked) => setChangeOwner(checked === true)} />
              Proprietario
            </Label>
            {changeOwner ? (
              <>
                <div className="grid gap-3 sm:grid-cols-2">
                  {[
                    { id: "owner-user", label: "Utente", value: owner, set: setOwner, list: accounts?.users },
                    { id: "owner-group", label: "Gruppo", value: group, set: setGroup, list: accounts?.groups },
                  ].map((field) => (
                    <div key={field.id} className="flex flex-col gap-2">
                      <Label htmlFor={field.id} className="text-xs font-normal text-muted-foreground">{field.label}</Label>
                      <Input
                        id={field.id}
                        list={`${field.id}-list`}
                        value={field.value}
                        placeholder="lascia com'è"
                        autoComplete="off"
                        data-1p-ignore
                        onChange={(event) => field.set(event.target.value)}
                      />
                      <datalist id={`${field.id}-list`}>
                        {field.list?.map((name) => <option key={name} value={name} />)}
                      </datalist>
                    </div>
                  ))}
                </div>
                {accounts?.site ? (
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    className="self-start"
                    onClick={() => {
                      setOwner(accounts.site!.owner);
                      setGroup(accounts.site!.group);
                    }}
                  >
                    Usa l'utente del sito
                  </Button>
                ) : null}
              </>
            ) : null}
          </fieldset>
        ) : null}
        {loose ? (
          <p className="text-sm text-amber-700 dark:text-amber-400">
            Con la scrittura per "Altri" qualsiasi utente del server può modificare questi elementi.
          </p>
        ) : null}
        {error ? <p role="alert" className="text-sm text-destructive">{error}</p> : null}
      </div>
      <DialogFooter>
        <Button type="button" variant="outline" onClick={onClose}>Annulla</Button>
        <Button type="submit" disabled={busy || !(sendFolders || sendFiles || sendOwner)}>
          {busy ? "Applico…" : "Applica"}
        </Button>
      </DialogFooter>
    </form>
  );
}

export function FilePermissionsDialog({ path, targets, isAdmin, onClose, onDone }: {
  path: string;
  /** null: chiusa. */
  targets: PermissionTarget[] | null;
  isAdmin: boolean;
  onClose: () => void;
  onDone: () => void;
}) {
  return (
    <Dialog open={targets !== null} onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent>
        {targets ? (
          <PermissionsForm path={path} targets={targets} isAdmin={isAdmin} onClose={onClose} onDone={onDone} />
        ) : null}
      </DialogContent>
    </Dialog>
  );
}
