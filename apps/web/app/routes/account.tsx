import { useCallback, useEffect, useState, type FormEvent, type ReactNode } from "react";
import { useRevalidator, useRouteLoaderData } from "react-router";
import { CircleCheckIcon, ShieldAlertIcon, ShieldCheckIcon } from "lucide-react";
import { CopyButton } from "~/components/db-dialogs";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "~/components/ui/card";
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
import { browserName, LOGIN_OUTCOME, send, type Login, type Session } from "~/lib/account";
import type { CurrentUser } from "~/lib/api";
import { readJson } from "~/lib/read";
import type { clientLoader as dashboardLoader } from "./dashboard";

const formatDate = (seconds: number) =>
  new Date(seconds * 1000).toLocaleString("it-IT", { dateStyle: "medium", timeStyle: "short" });

type Message = { ok: boolean; text: string } | null;

function Outcome({ message }: { message: Message }) {
  if (!message) return null;
  return (
    <p
      role={message.ok ? "status" : "alert"}
      className={message.ok ? "text-sm text-muted-foreground" : "text-sm text-destructive"}
    >
      {message.text}
    </p>
  );
}

function PasswordField({
  id,
  label,
  value,
  onChange,
  fresh = false,
}: {
  id: string;
  label: string;
  value: string;
  onChange: (value: string) => void;
  /** una password nuova, non quella attuale */
  fresh?: boolean;
}) {
  return (
    <div className="flex flex-col gap-1.5">
      <Label htmlFor={id}>{label}</Label>
      <Input
        id={id}
        type="password"
        required
        minLength={fresh ? 8 : undefined}
        autoComplete={fresh ? "new-password" : "current-password"}
        value={value}
        onChange={(event) => onChange(event.target.value)}
      />
    </div>
  );
}

// ------------------------------------------------------------------- 2FA

type Enrollment = { secret: string; qrCodeDataUrl: string };

function TwoFactorCard({ user }: { user: CurrentUser }) {
  const { revalidate } = useRevalidator();
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [enrollment, setEnrollment] = useState<Enrollment | null>(null);
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<Message>(null);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setMessage(null);
    if (enrollment) {
      const result = await send<{ recoveryCodes: string[] }>("POST", "/api/auth/totp/enable", {
        code: code.replace(/\s/g, ""),
      });
      if (result.error !== null) {
        setMessage({ ok: false, text: result.error });
      } else {
        setRecoveryCodes(result.data.recoveryCodes);
        setEnrollment(null);
        void revalidate();
      }
      setCode("");
    } else if (user.totpEnabled) {
      const result = await send("POST", "/api/auth/totp/disable", { password });
      if (result.error !== null) {
        setMessage({ ok: false, text: result.error });
      } else {
        setRecoveryCodes(null);
        setMessage({ ok: true, text: "Verifica in due passaggi disattivata." });
        void revalidate();
      }
      setPassword("");
    } else {
      const result = await send<Enrollment>("POST", "/api/auth/totp/setup", { password });
      if (result.error !== null) setMessage({ ok: false, text: result.error });
      else setEnrollment(result.data);
      setPassword("");
    }
    setBusy(false);
  };

  let content: ReactNode;
  if (recoveryCodes) {
    content = (
      <div className="flex flex-col gap-3 text-sm">
        <p>
          <strong>Salva questi codici adesso: non si potranno rileggere.</strong> Ognuno vale una
          volta, al posto del codice dell&apos;app, se perdi il telefono.
        </p>
        <div className="flex items-start gap-2 rounded-lg border p-3">
          <ul className="grid flex-1 grid-cols-2 gap-x-6 gap-y-1 font-mono">
            {recoveryCodes.map((item) => (
              <li key={item}>{item}</li>
            ))}
          </ul>
          <CopyButton label="codici di recupero" value={recoveryCodes.join("\n")} />
        </div>
        <Button className="self-start" onClick={() => setRecoveryCodes(null)}>
          Li ho salvati
        </Button>
      </div>
    );
  } else if (enrollment) {
    content = (
      <form onSubmit={(event) => void submit(event)} className="flex flex-col gap-4 text-sm">
        <p>
          Inquadra il codice con un&apos;app come Google Authenticator, 1Password o Aegis, poi scrivi
          le 6 cifre che mostra.
        </p>
        <div className="flex flex-wrap items-center gap-4">
          {/* fondo bianco anche con il tema scuro: alcune app non leggono i QR invertiti */}
          <img
            src={enrollment.qrCodeDataUrl}
            alt="Codice QR per l'app di autenticazione"
            className="size-44 rounded-lg bg-white p-2 [image-rendering:pixelated]"
          />
          <div className="flex min-w-0 flex-1 basis-52 flex-col gap-1">
            <span className="text-muted-foreground">Oppure inserisci a mano questa chiave:</span>
            <span className="flex items-center gap-1">
              <code className="break-all">{enrollment.secret}</code>
              <CopyButton label="chiave" value={enrollment.secret} />
            </span>
          </div>
        </div>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor="totp-code">Codice a 6 cifre</Label>
          <Input
            id="totp-code"
            required
            autoFocus
            inputMode="numeric"
            autoComplete="one-time-code"
            value={code}
            onChange={(event) => setCode(event.target.value)}
          />
        </div>
        <Outcome message={message} />
        <div className="flex gap-2">
          <Button type="submit" disabled={busy}>
            Attiva
          </Button>
          <Button
            type="button"
            variant="outline"
            disabled={busy}
            onClick={() => {
              setEnrollment(null);
              setMessage(null);
            }}
          >
            Annulla
          </Button>
        </div>
      </form>
    );
  } else {
    content = (
      <form onSubmit={(event) => void submit(event)} className="flex flex-col gap-4">
        <PasswordField
          id="totp-password"
          label="Password attuale"
          value={password}
          onChange={setPassword}
        />
        <Outcome message={message} />
        <Button
          type="submit"
          className="self-start"
          variant={user.totpEnabled ? "destructive" : "default"}
          disabled={busy}
        >
          {user.totpEnabled ? "Disattiva" : "Attiva"}
        </Button>
      </form>
    );
  }

  const Icon = user.totpEnabled ? ShieldCheckIcon : ShieldAlertIcon;
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <Icon className="size-4 shrink-0" />
          Verifica in due passaggi (2FA)
          <Badge variant={user.totpEnabled ? "default" : "outline"}>
            {user.totpEnabled ? "Attiva" : "Non attiva"}
          </Badge>
        </CardTitle>
        <CardDescription>
          Oltre alla password chiede un codice del tuo telefono: chi ruba la password non entra.
        </CardDescription>
      </CardHeader>
      <CardContent>{content}</CardContent>
    </Card>
  );
}

// -------------------------------------------------------------- password

function PasswordCard({ user, onChanged }: { user: CurrentUser; onChanged: () => void }) {
  const [current, setCurrent] = useState("");
  const [password, setPassword] = useState("");
  const [again, setAgain] = useState("");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<Message>(null);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (password !== again) {
      setMessage({ ok: false, text: "le due password nuove sono diverse" });
      return;
    }
    setBusy(true);
    setMessage(null);
    const result = await send("POST", "/api/auth/password", { current, password });
    if (result.error !== null) {
      setMessage({ ok: false, text: result.error });
    } else {
      setCurrent("");
      setPassword("");
      setAgain("");
      setMessage({ ok: true, text: "Password cambiata. Le altre sessioni sono state chiuse." });
      onChanged();
    }
    setBusy(false);
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle>Password</CardTitle>
        <CardDescription>
          Cambiandola si chiudono tutte le altre sessioni. Se la dimentichi, sul server c&apos;è{" "}
          <code>sudo nyra reset-password</code>.
        </CardDescription>
      </CardHeader>
      <CardContent>
        <form onSubmit={(event) => void submit(event)} className="flex flex-col gap-4">
          {/* per i gestori di password */}
          <input type="text" autoComplete="username" value={user.username} readOnly hidden />
          <PasswordField id="current" label="Password attuale" value={current} onChange={setCurrent} />
          <PasswordField id="new" label="Nuova password" value={password} onChange={setPassword} fresh />
          <PasswordField id="again" label="Ripeti la nuova password" value={again} onChange={setAgain} fresh />
          <Outcome message={message} />
          <Button type="submit" className="self-start" disabled={busy}>
            Cambia password
          </Button>
        </form>
      </CardContent>
    </Card>
  );
}

// -------------------------------------------------- indirizzo del pannello

function EntryCard({
  entry,
  setEntry,
}: {
  entry: string | null;
  setEntry: (entry: string) => void;
}) {
  const [draft, setDraft] = useState("");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<Message>(null);

  useEffect(() => {
    void readJson<{ entry: string }>("/api/panel/entry").then(({ data, error }) => {
      if (data) {
        setEntry(data.entry);
        setDraft(data.entry);
      } else {
        setMessage({ ok: false, text: error ?? "lettura non riuscita" });
      }
    });
  }, [setEntry]);

  /** null ne crea uno nuovo, vuoto lo toglie */
  const save = async (value: string | null) => {
    setBusy(true);
    setMessage(null);
    const result = await send<{ entry: string }>("PUT", "/api/panel/entry", { entry: value });
    if (result.error !== null) {
      setMessage({ ok: false, text: result.error });
    } else {
      setEntry(result.data.entry);
      setDraft(result.data.entry);
      setMessage({
        ok: true,
        text: result.data.entry
          ? "Salvato. Aggiorna il segnalibro: il vecchio indirizzo non vale più."
          : "Tolto: la pagina di accesso risponde a chiunque.",
      });
    }
    setBusy(false);
  };

  const address = entry ? `${location.origin}/${entry}` : null;
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          Indirizzo segreto
          {entry !== null ? (
            <Badge variant={entry ? "default" : "outline"}>{entry ? "Attivo" : "Non attivo"}</Badge>
          ) : null}
        </CardTitle>
        <CardDescription>
          Chi non conosce l&apos;indirizzo completo riceve un errore 404 e non vede nemmeno la pagina
          di accesso. Chi lo ha aperto una volta non deve ripeterlo per 30 giorni.
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        {address ? (
          <div className="flex items-center gap-2 rounded-lg border px-3 py-1.5 text-sm">
            <code className="min-w-0 flex-1 break-all">{address}</code>
            <CopyButton label="indirizzo" value={address} />
          </div>
        ) : null}
        <form
          className="flex flex-col gap-4"
          onSubmit={(event) => {
            event.preventDefault();
            void save(draft);
          }}
        >
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="entry">Ultima parte dell&apos;indirizzo</Label>
            <Input
              id="entry"
              required
              minLength={8}
              maxLength={64}
              pattern="[A-Za-z0-9_\-]+"
              title="lettere, numeri, _ e -"
              autoComplete="off"
              spellCheck={false}
              placeholder="almeno 8 caratteri"
              disabled={entry === null}
              value={draft}
              onChange={(event) => setDraft(event.target.value)}
            />
            <p className="text-xs text-muted-foreground">
              Se lo dimentichi, sul server c&apos;è <code>sudo nyra info</code>.
            </p>
          </div>
          <Outcome message={message} />
          <div className="flex flex-wrap gap-2">
            <Button type="submit" disabled={busy || entry === null || draft === entry}>
              Salva
            </Button>
            <Button
              type="button"
              variant="outline"
              disabled={busy || entry === null}
              onClick={() => void save(null)}
            >
              Generane uno
            </Button>
            {entry ? (
              <Button type="button" variant="destructive" disabled={busy} onClick={() => void save("")}>
                Togli
              </Button>
            ) : null}
          </div>
        </form>
      </CardContent>
    </Card>
  );
}

// --------------------------------------------------- dominio del pannello

type PanelDomain = { domain: string; expiresAt: number | null; error: string | null };

function DomainCard({ entry }: { entry: string | null }) {
  const [current, setCurrent] = useState<PanelDomain | null>(null);
  const [draft, setDraft] = useState("");
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<Message>(null);

  useEffect(() => {
    void readJson<PanelDomain>("/api/panel/domain").then(({ data, error }) => {
      if (data) {
        setCurrent(data);
        setDraft(data.domain);
      } else {
        setMessage({ ok: false, text: error ?? "lettura non riuscita" });
      }
    });
  }, []);

  /** vuoto lo toglie */
  const save = async (domain: string) => {
    setBusy(true);
    setMessage(null);
    const result = await send<PanelDomain>("PUT", "/api/panel/domain", { domain });
    if (result.error !== null) {
      setMessage({ ok: false, text: result.error });
    } else {
      setCurrent(result.data);
      setDraft(result.data.domain);
      setMessage({
        ok: true,
        text: domain
          ? "Certificato ottenuto: si rinnova da solo."
          : "Tolto: il pannello si apre dall'indirizzo IP.",
      });
    }
    setBusy(false);
  };

  const port = location.port ? `:${location.port}` : "";
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          Dominio
          {current ? (
            <Badge variant={current.domain ? "default" : "outline"}>
              {current.domain ? "Attivo" : "Facoltativo"}
            </Badge>
          ) : null}
        </CardTitle>
        <CardDescription>
          Con un dominio e un certificato gratuito di Let&apos;s Encrypt il browser non avvisa più che
          la connessione non è sicura. L&apos;indirizzo IP continua a funzionare.
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        {current?.domain ? (
          <p className="text-sm">
            <a
              className="text-primary underline-offset-4 hover:underline"
              href={`https://${current.domain}${port}/${entry ?? ""}`}
            >
              https://{current.domain}
              {port}
            </a>
            {current.expiresAt ? (
              <span className="text-muted-foreground">
                {" "}
                · certificato valido fino al {formatDate(current.expiresAt)}
              </span>
            ) : null}
          </p>
        ) : null}
        {current?.error ? (
          <p role="alert" className="text-sm text-destructive">
            Ultimo rinnovo non riuscito, si riprova da solo: {current.error}
          </p>
        ) : null}
        <form
          className="flex flex-col gap-4"
          onSubmit={(event) => {
            event.preventDefault();
            void save(draft.trim());
          }}
        >
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="panel-domain">Nome</Label>
            <Input
              id="panel-domain"
              required
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              placeholder="pannello.example.com"
              disabled={current === null || busy}
              value={draft}
              onChange={(event) => setDraft(event.target.value)}
            />
            <p className="text-xs text-muted-foreground">
              Prima crea un record DNS di tipo A verso questo server. La porta 80 deve essere
              raggiungibile da Internet. Il nome compare nei registri pubblici dei certificati:
              conviene tenere attivo l&apos;indirizzo segreto.
            </p>
          </div>
          <Outcome message={busy ? { ok: true, text: "Chiedo il certificato, può volerci un minuto…" } : message} />
          <div className="flex flex-wrap gap-2">
            <Button type="submit" disabled={busy || current === null || draft.trim() === current.domain}>
              Attiva
            </Button>
            {current?.domain ? (
              <Button type="button" variant="destructive" disabled={busy} onClick={() => void save("")}>
                Togli
              </Button>
            ) : null}
          </div>
        </form>
      </CardContent>
    </Card>
  );
}

// ---------------------------------------------------- sessioni e accessi

function SessionsCard({
  sessions,
  error,
  reload,
}: {
  sessions: Session[] | null;
  error: string | null;
  reload: () => Promise<void>;
}) {
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState<Message>(null);
  /** vuoto: tutte tranne questa */
  const close = async (id: string) => {
    setBusy(true);
    const result = await send("POST", "/api/auth/sessions/revoke", { id });
    setMessage(result.error === null ? null : { ok: false, text: result.error });
    await reload();
    setBusy(false);
  };
  return (
    <Card>
      <CardHeader>
        <CardTitle>Sessioni aperte</CardTitle>
        <CardDescription>
          I browser da cui sei dentro. Chiudendone una si chiudono anche i suoi terminali.
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <Outcome message={message ?? (error ? { ok: false, text: error } : null)} />
        {sessions ? (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Browser</TableHead>
                <TableHead>Indirizzo IP</TableHead>
                <TableHead>Entrato il</TableHead>
                <TableHead>
                  <span className="sr-only">Azioni</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {sessions.map((session) => (
                <TableRow key={session.id}>
                  <TableCell title={session.userAgent}>{browserName(session.userAgent)}</TableCell>
                  <TableCell className="font-mono">{session.ip}</TableCell>
                  <TableCell>{formatDate(session.createdAt)}</TableCell>
                  <TableCell className="text-right">
                    {session.current ? (
                      <Badge variant="secondary">Questa</Badge>
                    ) : (
                      <Button
                        size="sm"
                        variant="outline"
                        disabled={busy}
                        onClick={() => void close(session.id)}
                      >
                        Chiudi
                      </Button>
                    )}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        ) : null}
        {sessions && sessions.length > 1 ? (
          <Button
            variant="destructive"
            className="self-start"
            disabled={busy}
            onClick={() => void close("")}
          >
            Chiudi tutte le altre
          </Button>
        ) : null}
      </CardContent>
    </Card>
  );
}

function LoginsCard({ logins, error, isAdmin }: { logins: Login[] | null; error: string | null; isAdmin: boolean }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>Ultimi accessi</CardTitle>
        <CardDescription>
          Gli ultimi 50 riusciti e gli ultimi 50 rifiutati{isAdmin ? ", di tutti gli utenti" : ""}.
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <Outcome message={error ? { ok: false, text: error } : null} />
        {logins?.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            Ancora nessuno: si registrano dalla versione 0.1.2.
          </p>
        ) : null}
        {logins && logins.length > 0 ? (
          <div className="max-h-96 overflow-y-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>Quando</TableHead>
                  <TableHead>Esito</TableHead>
                  <TableHead>Utente</TableHead>
                  <TableHead>Indirizzo IP</TableHead>
                  <TableHead>Browser</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {logins.map((login, index) => (
                  <TableRow key={index}>
                    <TableCell>{formatDate(login.at)}</TableCell>
                    <TableCell>
                      <span
                        className={
                          login.outcome === "ok"
                            ? "flex items-center gap-1.5"
                            : "flex items-center gap-1.5 text-destructive"
                        }
                      >
                        {login.outcome === "ok" ? (
                          <CircleCheckIcon className="size-4 shrink-0" />
                        ) : (
                          <ShieldAlertIcon className="size-4 shrink-0" />
                        )}
                        {LOGIN_OUTCOME[login.outcome]}
                      </span>
                    </TableCell>
                    <TableCell>{login.username || "—"}</TableCell>
                    <TableCell className="font-mono">{login.ip}</TableCell>
                    <TableCell title={login.userAgent}>{browserName(login.userAgent)}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        ) : null}
      </CardContent>
    </Card>
  );
}

export default function Account() {
  const user = useRouteLoaderData<typeof dashboardLoader>("routes/dashboard")?.user;
  const [sessions, setSessions] = useState<{ data: Session[] | null; error: string | null }>({
    data: null,
    error: null,
  });
  const [logins, setLogins] = useState<{ data: Login[] | null; error: string | null }>({
    data: null,
    error: null,
  });
  const [entry, setEntry] = useState<string | null>(null);
  const reload = useCallback(async () => {
    const [open, past] = await Promise.all([
      readJson<{ sessions: Session[] }>("/api/auth/sessions"),
      readJson<{ logins: Login[] }>("/api/auth/logins"),
    ]);
    setSessions({ data: open.data?.sessions ?? null, error: open.error });
    setLogins({ data: past.data?.logins ?? null, error: past.error });
  }, []);
  useEffect(() => void reload(), [reload]);

  if (!user) return null;
  const isAdmin = user.role === "admin";
  return (
    <>
      <div className="grid items-start gap-4 lg:grid-cols-2">
        <div className="flex min-w-0 flex-col gap-4">
          <TwoFactorCard user={user} />
          {isAdmin ? <EntryCard entry={entry} setEntry={setEntry} /> : null}
        </div>
        <div className="flex min-w-0 flex-col gap-4">
          <PasswordCard user={user} onChanged={() => void reload()} />
          {isAdmin ? <DomainCard entry={entry} /> : null}
        </div>
      </div>
      <SessionsCard sessions={sessions.data} error={sessions.error} reload={reload} />
      <LoginsCard logins={logins.data} error={logins.error} isAdmin={isAdmin} />
    </>
  );
}
