import { useState } from "react";
import { CheckIcon, CopyIcon, DicesIcon } from "lucide-react";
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
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "~/components/ui/select";
import type { DbInstance, DbUser } from "~/routes/database";

// come DbNewDatabaseName, DbNewUsername e DbPassword in @nyra/protocol
export const DATABASE_NAME = /^[A-Za-z0-9_][A-Za-z0-9_-]{0,62}$/;
export const USERNAME = /^[A-Za-z0-9_][A-Za-z0-9_-]{0,31}$/;
// eslint-disable-next-line no-control-regex
export const PASSWORD = /^[^\u0000-\u001f\u007f]{8,128}$/;

/** Solo lettere e cifre: così funziona anche dentro un URL o un file .env. */
export function randomPassword(): string {
  const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789";
  const limit = 256 - (256 % alphabet.length); // senza, alcune lettere uscirebbero più spesso
  let out = "";
  while (out.length < 24) {
    for (const byte of crypto.getRandomValues(new Uint8Array(32))) {
      if (byte < limit && out.length < 24) out += alphabet[byte % alphabet.length];
    }
  }
  return out;
}

/** Restituisce l'errore, null se è andata bene. */
export type Submit = (path: string, payload: object) => Promise<string | null>;

export type Credentials = {
  instance: DbInstance;
  username: string;
  password: string;
  database: string | null;
};

export function PasswordField({
  value,
  onChange,
  id = "db-password",
  min = 8,
}: {
  value: string;
  onChange: (value: string) => void;
  id?: string;
  min?: number;
}) {
  return (
    <div className="flex flex-col gap-2">
      <Label htmlFor={id}>Password</Label>
      <div className="flex gap-2">
        <Input
          id={id}
          className="font-mono"
          autoComplete="off"
          spellCheck={false}
          value={value}
          onChange={(event) => onChange(event.target.value)}
        />
        <Button
          type="button"
          variant="outline"
          size="icon"
          aria-label="Genera un'altra password"
          onClick={() => onChange(randomPassword())}
        >
          <DicesIcon />
        </Button>
      </div>
      {value !== "" && (value.length < min || !PASSWORD.test(value)) ? (
        <p className="text-xs text-destructive">Da {min} a 128 caratteri.</p>
      ) : null}
    </div>
  );
}

function DatabaseChoice({
  names,
  selected,
  onChange,
}: {
  names: string[];
  selected: string[];
  onChange: (selected: string[]) => void;
}) {
  return (
    <fieldset className="flex flex-col gap-2">
      <legend className="mb-2 text-sm font-medium">Database a cui può accedere</legend>
      {names.length === 0 ? (
        <p className="text-sm text-muted-foreground">Non ci sono ancora database.</p>
      ) : (
        <div className="flex max-h-48 flex-col gap-2 overflow-y-auto rounded-lg border p-3">
          {names.map((name) => (
            <Label key={name} className="font-normal">
              <Checkbox
                checked={selected.includes(name)}
                onCheckedChange={(value) =>
                  onChange(
                    value === true ? [...selected, name] : selected.filter((item) => item !== name),
                  )
                }
              />
              {name}
            </Label>
          ))}
        </div>
      )}
    </fieldset>
  );
}

function Failure({ message }: { message: string | null }) {
  return message ? (
    <p role="alert" className="text-sm text-destructive">
      {message}
    </p>
  ) : null;
}

/** Invio di un modulo: tiene l'errore nella finestra e i dati scritti. */
function useSubmit(submit: Submit) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const send = async (path: string, payload: object, done: () => void) => {
    setBusy(true);
    setError(null);
    const failure = await submit(path, payload);
    setBusy(false);
    if (failure) setError(failure);
    else done();
  };
  return { busy, error, send };
}

export function NewDatabaseDialog({
  instance,
  defaultName = "",
  submit,
  onClose,
  onCreated,
}: {
  instance: DbInstance;
  defaultName?: string;
  submit: Submit;
  onClose: () => void;
  onCreated: (credentials: Credentials | null) => void;
}) {
  const [name, setName] = useState(defaultName);
  // "new", "none" o "user:<nome>" di un utente che c'è già
  const [access, setAccess] = useState("new");
  const [username, setUsername] = useState<string | null>(null);
  const [password, setPassword] = useState(randomPassword);
  const { busy, error, send } = useSubmit(submit);
  const newUser = username ?? name.slice(0, 32); // finché non lo si cambia segue il database
  const nameValid = DATABASE_NAME.test(name);
  const valid =
    nameValid && (access !== "new" || (USERNAME.test(newUser) && PASSWORD.test(password)));

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-md">
        <form
          className="flex flex-col gap-4"
          onSubmit={(event) => {
            event.preventDefault();
            if (!valid || busy) return;
            const user =
              access === "new"
                ? { username: newUser, password }
                : access === "none"
                  ? {}
                  : { username: access.slice("user:".length) };
            void send(
              "databases/create",
              { instanceId: instance.appId, name, ...user },
              () =>
                onCreated(
                  access === "new" ? { instance, username: newUser, password, database: name } : null,
                ),
            );
          }}
        >
          <DialogHeader>
            <DialogTitle>Nuovo database in {instance.name}</DialogTitle>
            <DialogDescription>
              {instance.engine === "mongodb"
                ? "MongoDB mostra un database solo quando contiene qualcosa: Nyra ci mette una collezione vuota, «nyra», che potrai eliminare."
                : instance.engine === "postgresql"
                  ? "Usa la codifica UTF-8. Gli utenti a cui dai l'accesso condividono tutte le tabelle."
                  : "Usa il set di caratteri utf8mb4."}
            </DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-2">
            <Label htmlFor="db-name">Nome</Label>
            <Input
              id="db-name"
              autoFocus
              autoComplete="off"
              spellCheck={false}
              value={name}
              onChange={(event) => setName(event.target.value)}
            />
            {name !== "" && !nameValid ? (
              <p className="text-xs text-destructive">
                Solo lettere senza accenti, cifre, - e _ (massimo 63).
              </p>
            ) : null}
          </div>
          <div className="flex flex-col gap-2">
            <Label htmlFor="db-access">Chi può usarlo</Label>
            <Select
              value={access}
              onValueChange={(value) => setAccess(value)}
            >
              <SelectTrigger id="db-access" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="new">Un utente nuovo, solo per questo database</SelectItem>
                  {instance.users
                    .filter((user) => user.managed)
                    .map((user) => (
                      <SelectItem key={user.name} value={`user:${user.name}`}>
                        {user.name}
                      </SelectItem>
                    ))}
                  <SelectItem value="none">Nessuno, per ora</SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
          </div>
          {access === "new" ? (
            <>
              <div className="flex flex-col gap-2">
                <Label htmlFor="db-username">Nome utente</Label>
                <Input
                  id="db-username"
                  autoComplete="off"
                  spellCheck={false}
                  value={newUser}
                  onChange={(event) => setUsername(event.target.value)}
                />
                {newUser !== "" && !USERNAME.test(newUser) ? (
                  <p className="text-xs text-destructive">
                    Solo lettere senza accenti, cifre, - e _ (massimo 32).
                  </p>
                ) : null}
              </div>
              <PasswordField value={password} onChange={setPassword} />
            </>
          ) : null}
          <Failure message={error} />
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose}>
              Annulla
            </Button>
            <Button type="submit" disabled={!valid || busy}>
              {busy ? "Creo…" : "Crea"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** Crea un utente o, se user c'è già, ne cambia accessi e password. */
export function UserDialog({
  instance,
  user,
  submit,
  onClose,
  onSaved,
}: {
  instance: DbInstance;
  user: DbUser | null;
  submit: Submit;
  onClose: () => void;
  onSaved: (credentials: Credentials | null) => void;
}) {
  const [username, setUsername] = useState(user?.name ?? "");
  const [changePassword, setChangePassword] = useState(user === null);
  const [password, setPassword] = useState(randomPassword);
  const [selected, setSelected] = useState(user?.databases ?? []);
  const { busy, error, send } = useSubmit(submit);
  const valid =
    (user !== null || USERNAME.test(username)) && (!changePassword || PASSWORD.test(password));
  // anche quelli eliminati fuori da Nyra, se l'accesso c'è ancora
  const names = [
    ...new Set([
      ...instance.databases.filter((item) => !item.system).map((item) => item.name),
      ...(user?.databases ?? []),
    ]),
  ];

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-md">
        <form
          className="flex flex-col gap-4"
          onSubmit={(event) => {
            event.preventDefault();
            if (!valid || busy) return;
            void send(
              user ? "users/update" : "users/create",
              {
                instanceId: instance.appId,
                username,
                ...(changePassword ? { password } : {}),
                ...(user?.allDatabases ? {} : { databases: selected }),
              },
              () =>
                onSaved(
                  changePassword
                    ? { instance, username, password, database: selected[0] ?? null }
                    : null,
                ),
            );
          }}
        >
          <DialogHeader>
            <DialogTitle>
              {user ? `Modifica ${user.name}` : `Nuovo utente in ${instance.name}`}
            </DialogTitle>
            <DialogDescription>
              {user?.allDatabases
                ? "Ha accesso a tutti i database: da qui si può cambiare solo la password."
                : "Entra solo da questo server e nei database scelti ha tutti i permessi."}
            </DialogDescription>
          </DialogHeader>
          {user ? null : (
            <div className="flex flex-col gap-2">
              <Label htmlFor="db-username">Nome utente</Label>
              <Input
                id="db-username"
                autoFocus
                autoComplete="off"
                spellCheck={false}
                value={username}
                onChange={(event) => setUsername(event.target.value)}
              />
              {username !== "" && !USERNAME.test(username) ? (
                <p className="text-xs text-destructive">
                  Solo lettere senza accenti, cifre, - e _ (massimo 32).
                </p>
              ) : null}
            </div>
          )}
          {user?.allDatabases ? null : (
            <DatabaseChoice names={names} selected={selected} onChange={setSelected} />
          )}
          {user ? (
            <Label className="font-normal">
              <Checkbox
                checked={changePassword}
                onCheckedChange={(value) => setChangePassword(value === true)}
              />
              Cambia la password: chi usa quella di adesso non entrerà più
            </Label>
          ) : null}
          {changePassword ? <PasswordField value={password} onChange={setPassword} /> : null}
          <Failure message={error} />
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose}>
              Annulla
            </Button>
            <Button type="submit" disabled={!valid || busy}>
              {busy ? "Salvo…" : user ? "Salva" : "Crea"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** navigator.clipboard c'è solo con HTTPS o su localhost: altrimenti si copia
 * da un campo nascosto, vicino al pulsante perché una finestra trattiene il focus. */
async function copyText(value: string, near: HTMLElement): Promise<boolean> {
  try {
    if (navigator.clipboard) {
      await navigator.clipboard.writeText(value);
      return true;
    }
    const field = document.createElement("textarea");
    field.value = value;
    field.readOnly = true;
    field.style.cssText = "position:fixed;top:0;opacity:0";
    near.after(field);
    field.select();
    const copied = document.execCommand("copy");
    field.remove();
    near.focus();
    return copied;
  } catch {
    return false;
  }
}

export function CopyButton({ label, value }: { label: string; value: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <Button
      type="button"
      variant="ghost"
      size="icon"
      aria-label={`Copia ${label}`}
      onClick={(event) => void copyText(value, event.currentTarget).then(setCopied)}
    >
      {copied ? <CheckIcon /> : <CopyIcon />}
    </Button>
  );
}

export function CopyRow({
  label,
  value,
  copy = true,
}: {
  label: string;
  value: string;
  copy?: boolean;
}) {
  return (
    <div className="flex items-center gap-2 border-b py-1.5 last:border-b-0">
      <dt className="w-24 shrink-0 text-muted-foreground">{label}</dt>
      <dd className="min-w-0 flex-1 font-mono break-all">{value}</dd>
      {copy ? <CopyButton label={label.toLowerCase()} value={value} /> : null}
    </div>
  );
}

/** I dati da scrivere nel sito, pronti da copiare. */
export function CredentialsList({ credentials }: { credentials: Credentials }) {
  const { instance, username, password, database } = credentials;
  const mongo = instance.engine === "mongodb";
  const postgres = instance.engine === "postgresql";
  const login = `${encodeURIComponent(username)}:${encodeURIComponent(password)}@127.0.0.1:${instance.port}`;
  const address = mongo
    ? `mongodb://${login}/${encodeURIComponent(database ?? "")}?authSource=admin`
    : postgres && database
      ? `postgresql://${login}/${encodeURIComponent(database)}`
      : null;
  return (
    <>
      <dl className="rounded-lg border px-3 py-1 text-sm">
        <CopyRow label="Server" value="127.0.0.1" />
        <CopyRow label="Porta" value={String(instance.port ?? "")} />
        {database ? <CopyRow label="Database" value={database} /> : null}
        <CopyRow label="Utente" value={username} />
        <CopyRow label="Password" value={password} />
        {address ? <CopyRow label="Indirizzo" value={address} /> : null}
      </dl>
      <p className="text-xs text-muted-foreground">
        {mongo
          ? "L'utente è definito nel database admin: se i dati si inseriscono uno per uno, authSource è admin."
          : postgres
            ? "WordPress e PrestaShop non funzionano con PostgreSQL: per loro serve MariaDB o MySQL."
            : `Scrivi 127.0.0.1 e non localhost, che cercherebbe un altro database. Per WordPress il server è 127.0.0.1:${instance.port}.`}
      </p>
    </>
  );
}

/** I dati da scrivere nel sito, mostrati una volta sola. */
export function CredentialsDialog({
  credentials,
  onClose,
}: {
  credentials: Credentials;
  onClose: () => void;
}) {
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent
        className="sm:max-w-lg"
        // un clic fuori farebbe perdere la password
        onInteractOutside={(event) => event.preventDefault()}
      >
        <DialogHeader>
          <DialogTitle>Dati di accesso</DialogTitle>
          <DialogDescription>
            Copia la password adesso: Nyra non la conserva e non potrà mostrarla di nuovo. Se la
            perdi, ne imposti un&apos;altra.
          </DialogDescription>
        </DialogHeader>
        <CredentialsList credentials={credentials} />
        <DialogFooter>
          <Button onClick={onClose}>Ho copiato i dati</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
