import { useCallback, useEffect, useState, type ReactNode } from "react";
import { CodeEditor } from "~/components/code-editor";
import { PhpSessionsForm } from "~/components/php-sessions";
import { StackSettingsForm } from "~/components/stack-settings";
import { Button } from "~/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "~/components/ui/dialog";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "~/components/ui/tabs";
import { apiFetch } from "~/lib/api";
import { waitJob } from "~/lib/databases";
import { post } from "~/lib/sites";
import type { StackApp, StackInstance } from "~/lib/stack";

/** StackConfigFile in @nyra/protocol. */
type ConfigFile = {
  name: string;
  path: string;
  content: string;
  version: string;
  previous: string | null;
};

type Outcome = { ok: boolean; text: string };

/** Il motivo per cui un'app non parte è nel log, non nell'errore. */
export async function jobLog(jobId: string): Promise<string> {
  try {
    const response = await apiFetch(`/api/stack/job/${encodeURIComponent(jobId)}`);
    const body = (await response.json()) as { log?: string };
    return body.log?.trim() ?? "";
  } catch {
    return "";
  }
}

export type ConfigEditorState = { dirty: boolean; busy: boolean };

export const configDescription = (app: StackApp, instance: StackInstance) =>
  app.category === "database"
    ? `Salvando, ${instance.name} viene riavviato: per qualche secondo i siti non lo raggiungono. Se non riparte torna la configurazione di prima.`
    : "La modifica viene verificata prima di attivarla, senza interrompere i siti: se non è valida torna la configurazione di prima.";

const CLEAN: ConfigEditorState = { dirty: false, busy: false };

/** Modulo ed editor scrivono lo stesso file: dopo che uno ha salvato, l'altro lo
 * rilegge, a meno che contenga modifiche ancora da salvare. */
export function useConfigEditors() {
  const [settings, setSettings] = useState(CLEAN);
  const [files, setFiles] = useState(CLEAN);
  const [sessions, setSessions] = useState(CLEAN); // solo per PHP, in un file suo
  const [revisions, setRevisions] = useState({ settings: 0, files: 0 });
  const refresh = (editor: "settings" | "files") =>
    setRevisions((current) => ({ ...current, [editor]: current[editor] + 1 }));
  return {
    settings,
    setSettings,
    files,
    setFiles,
    sessions,
    setSessions,
    revisions,
    dirty: settings.dirty || files.dirty || sessions.dirty,
    busy: settings.busy || files.busy || sessions.busy,
    settingsSaved: () => {
      if (!files.dirty) refresh("files");
    },
    filesSaved: () => {
      if (!settings.dirty) refresh("settings");
    },
  };
}

/** L'editor dei file di un'app: riempie una colonna flex di altezza definita. */
export function StackConfigEditor({
  instance,
  onStateChange,
  onSaved,
  actions,
}: {
  instance: StackInstance;
  /** per chiedere conferma prima di chiudere; va passata una funzione stabile */
  onStateChange: (state: ConfigEditorState) => void;
  onSaved?: () => void;
  /** altri pulsanti, accanto a quello che salva */
  actions?: ReactNode;
}) {
  const [files, setFiles] = useState<ConfigFile[] | null>(null);
  const [failure, setFailure] = useState<string | null>(null);
  const [active, setActive] = useState("");
  const [texts, setTexts] = useState<Record<string, string>>({}); // solo quelli modificati
  const [busy, setBusy] = useState(false);
  const [outcome, setOutcome] = useState<Outcome | null>(null);

  /** saved: il file appena scritto, di cui la bozza non serve più. Va tolta insieme
   * all'arrivo del testo nuovo, altrimenti l'editor torna per un attimo a quello
   * vecchio e lo prende per una modifica. */
  const load = useCallback(async (saved?: string) => {
    try {
      const response = await apiFetch(
        `/api/stack/config?app=${encodeURIComponent(instance.app)}&series=${encodeURIComponent(instance.series)}`,
      );
      const body = (await response.json().catch(() => null)) as
        | { files?: ConfigFile[]; error?: string }
        | null;
      if (!response.ok || !body?.files) {
        setFailure(body?.error ?? `lettura non riuscita (HTTP ${response.status})`);
        return;
      }
      setFailure(null);
      setFiles(body.files);
      if (saved) setTexts(({ [saved]: _, ...others }) => others);
      setActive((current) => current || (body.files?.[0]?.name ?? ""));
    } catch {
      setFailure("server non raggiungibile");
    }
  }, [instance.app, instance.series]);
  useEffect(() => void load(), [load]);

  const file = files?.find((item) => item.name === active);
  const text = file ? (texts[file.name] ?? file.content) : "";
  const isDirty = (item: ConfigFile) =>
    texts[item.name] !== undefined && texts[item.name] !== item.content;
  const running = instance.serviceState === "active";
  const dirty = files?.some(isDirty) ?? false;
  useEffect(() => onStateChange({ dirty, busy }), [onStateChange, dirty, busy]);

  const save = async () => {
    if (!file) return;
    setBusy(true);
    setOutcome(null);
    const started = await post("/api/stack/config", {
      app: instance.app,
      series: instance.series,
      name: file.name,
      content: text,
      version: file.version,
    });
    const error = started.error ?? (started.jobId ? await waitJob(started.jobId) : null);
    if (error) {
      const log = started.jobId ? await jobLog(started.jobId) : "";
      setOutcome({ ok: false, text: log || error });
    } else {
      const log = started.jobId ? await jobLog(started.jobId) : "";
      const warnings = log.split("\n").filter((line) => line.startsWith("attenzione: "));
      await load(file.name);
      setOutcome({
        ok: true,
        text: [
          running ? "Salvato: la nuova configurazione è attiva." : "Salvato.",
          ...warnings,
        ].join("\n"),
      });
    }
    setBusy(false);
    onSaved?.();
  };

  return (
    <>
      {failure ? (
        <p role="alert" className="text-sm text-destructive">
          {failure}
        </p>
      ) : null}
      {files && files.length > 1 ? (
        <Tabs
          value={active}
          onValueChange={(name) => {
            setActive(name);
            setOutcome(null);
          }}
        >
          <TabsList>
            {files.map((item) => (
              <TabsTrigger key={item.name} value={item.name} disabled={busy}>
                {item.name}
                {isDirty(item) ? " •" : ""}
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>
      ) : null}
      {file ? (
        <>
          <p className="font-mono text-xs break-all text-muted-foreground">{file.path}</p>
          <div className="min-h-0 flex-1 overflow-hidden rounded-lg border">
            <CodeEditor
              path={`stack/${instance.id}/${file.name}`}
              label={file.name}
              value={text}
              readOnly={busy}
              onChange={(value) => setTexts((current) => ({ ...current, [file.name]: value }))}
            />
          </div>
        </>
      ) : failure ? null : (
        <p className="flex-1 text-sm text-muted-foreground">Leggo i file…</p>
      )}
      {outcome ? (
        <pre
          role={outcome.ok ? "status" : "alert"}
          className={`max-h-40 shrink-0 overflow-auto rounded-lg bg-muted p-3 font-mono text-xs whitespace-pre-wrap ${outcome.ok ? "text-muted-foreground" : "text-destructive"}`}
        >
          {outcome.text}
        </pre>
      ) : null}
      <DialogFooter>
        {file?.previous && file.previous !== text ? (
          <Button
            variant="outline"
            className="sm:mr-auto"
            disabled={busy}
            title="Mette nell'editor il file com'era prima dell'ultimo salvataggio"
            onClick={() =>
              setTexts((current) => ({ ...current, [file.name]: file.previous ?? "" }))
            }
          >
            Riprendi la versione precedente
          </Button>
        ) : null}
        {actions}
        <Button disabled={busy || !file || !isDirty(file)} onClick={() => void save()}>
          {busy ? "Verifico e applico…" : "Salva e applica"}
        </Button>
      </DialogFooter>
    </>
  );
}

export function StackConfigDialog({
  app,
  instance,
  initialSettings,
  onClose,
}: {
  app: StackApp;
  instance: StackInstance;
  initialSettings?: Record<string, string>;
  onClose: () => void;
}) {
  const [tab, setTab] = useState("settings");
  const editors = useConfigEditors();
  const close = () => {
    if (editors.busy) return;
    if (editors.dirty && !window.confirm("Chiudere senza salvare le modifiche?")) return;
    onClose();
  };
  const actions = (
    <Button variant="outline" disabled={editors.busy} onClick={close}>
      Chiudi
    </Button>
  );

  return (
    <Dialog open onOpenChange={(open) => !open && close()}>
      <DialogContent
        className="flex h-[90vh] flex-col sm:max-w-5xl"
        // Esc chiude prima i pannelli dell'editor, come la ricerca
        onEscapeKeyDown={(event) => tab === "files" && event.preventDefault()}
      >
        <DialogHeader>
          <DialogTitle>Configurazione di {instance.name}</DialogTitle>
          <DialogDescription>{configDescription(app, instance)}</DialogDescription>
        </DialogHeader>
        <Tabs value={tab} onValueChange={setTab} className="min-h-0 flex-1 gap-4">
          <TabsList>
            <TabsTrigger value="settings">Impostazioni{editors.settings.dirty ? " •" : ""}</TabsTrigger>
            {app.category === "php" ? (
              <TabsTrigger value="sessions">Sessioni{editors.sessions.dirty ? " •" : ""}</TabsTrigger>
            ) : null}
            <TabsTrigger value="files">File{editors.files.dirty ? " •" : ""}</TabsTrigger>
          </TabsList>
          {/* restano montati, per non perdere le modifiche cambiando scheda */}
          <TabsContent
            value="settings"
            forceMount
            className="flex min-h-0 flex-col gap-4 data-[state=inactive]:hidden"
          >
            <StackSettingsForm
              key={editors.revisions.settings}
              app={app}
              instance={instance}
              isAdmin
              initial={editors.revisions.settings === 0 ? initialSettings : undefined}
              onStateChange={editors.setSettings}
              onSaved={editors.settingsSaved}
              actions={actions}
            />
          </TabsContent>
          {app.category === "php" ? (
            <TabsContent
              value="sessions"
              forceMount
              className="flex min-h-0 flex-col gap-4 data-[state=inactive]:hidden"
            >
              <PhpSessionsForm
                instance={instance}
                isAdmin
                onStateChange={editors.setSessions}
                actions={actions}
              />
            </TabsContent>
          ) : null}
          <TabsContent
            value="files"
            forceMount
            className="flex min-h-0 flex-col gap-4 data-[state=inactive]:hidden"
          >
            <StackConfigEditor
              key={editors.revisions.files}
              instance={instance}
              onStateChange={editors.setFiles}
              onSaved={editors.filesSaved}
              actions={actions}
            />
          </TabsContent>
        </Tabs>
      </DialogContent>
    </Dialog>
  );
}
