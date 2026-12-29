import { useCallback, useEffect, useState } from "react";
import { SearchIcon } from "lucide-react";
import { JobLogDialog } from "~/components/job-log-dialog";
import { Badge } from "~/components/ui/badge";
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
import { apiFetch } from "~/lib/api";
import { post } from "~/lib/sites";
import { cn } from "~/lib/utils";

/** StackExtensionsResult in @nyra/protocol. */
type Extension = {
  name: string;
  description: string;
  enabled: boolean;
  unavailable: string | null;
};
type Data = { modules: string[]; extensions: Extension[]; update: string | null };

/** Le estensioni di una versione di PHP (PHP-FPM, LSPHP o FrankenPHP), comuni a
 * tutti i siti che la usano. */
export function PhpExtensionsDialog({
  app,
  series,
  name,
  isAdmin,
  onChanged,
  onClose,
}: {
  app: string;
  series: string;
  /** "PHP 8.5" */
  name: string;
  isAdmin: boolean;
  onChanged?: () => void;
  onClose: () => void;
}) {
  const [data, setData] = useState<Data | null>(null);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [search, setSearch] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [jobId, setJobId] = useState<string | null>(null);

  const load = useCallback(async () => {
    setError(null);
    try {
      const query = new URLSearchParams({ app, series });
      const response = await apiFetch(`/api/stack/extensions?${query}`);
      const body = (await response.json().catch(() => null)) as (Data & { error?: string }) | null;
      if (!response.ok || !body?.extensions) {
        setError(body?.error ?? `lettura non riuscita (HTTP ${response.status})`);
        return;
      }
      // prima quelle aggiunte; l'ordine non cambia mentre si sceglie
      body.extensions.sort((a, b) => Number(b.enabled) - Number(a.enabled));
      setData(body);
      setSelected(new Set(body.extensions.filter((item) => item.enabled).map((item) => item.name)));
    } catch {
      setError("server non raggiungibile");
    }
  }, [app, series]);
  useEffect(() => void load(), [load]);

  const added = data?.extensions.filter((item) => !item.enabled && selected.has(item.name)) ?? [];
  const removed = data?.extensions.filter((item) => item.enabled && !selected.has(item.name)) ?? [];
  const changes = [
    added.length > 0 ? `${added.length} da aggiungere` : null,
    removed.length > 0 ? `${removed.length} da togliere` : null,
  ].filter(Boolean);

  const words = search.trim().toLowerCase();
  const matches = (text: string) => text.toLowerCase().includes(words);
  const listed =
    data?.extensions.filter((item) => matches(item.name) || matches(item.description)) ?? [];
  const included = words ? (data?.modules.filter(matches) ?? []) : (data?.modules ?? []);

  const apply = async () => {
    setBusy(true);
    setError(null);
    const started = await post("/api/stack/extensions", { app, series, extensions: [...selected] });
    setBusy(false);
    if (started.error) setError(started.error);
    else setJobId(started.jobId);
  };

  if (jobId) {
    return (
      <JobLogDialog
        open
        onOpenChange={(open) => !open && onClose()}
        jobId={jobId}
        title={`Estensioni di ${name}`}
        pollPath="/api/stack/job"
        onSettled={onChanged}
      />
    );
  }

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="flex max-h-[85vh] flex-col sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>Estensioni di {name}</DialogTitle>
          <DialogDescription>
            Valgono per tutti i siti che usano {name}. Mentre Nyra le attiva, quei siti possono non
            rispondere per qualche secondo; se PHP non le carica torna tutto com&apos;era.
          </DialogDescription>
        </DialogHeader>
        {error ? (
          <p role="alert" className="text-sm whitespace-pre-wrap text-destructive">
            {error}
          </p>
        ) : null}
        {data ? (
          <>
            <div className="relative">
              <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
              <Input
                type="search"
                className="pl-8"
                placeholder="Cerca un'estensione, come imagick"
                aria-label="Cerca un'estensione"
                value={search}
                onChange={(event) => setSearch(event.target.value)}
              />
            </div>
            <div className="-mx-1 flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-1">
              {listed.length > 0 ? (
                <ul className="divide-y rounded-lg border">
                  {listed.map((item) => {
                    const checked = selected.has(item.name);
                    const locked = !isAdmin || busy || (item.unavailable !== null && !checked);
                    return (
                      <li key={item.name}>
                        <label
                          className={cn(
                            "flex items-start gap-3 px-3 py-2 text-sm",
                            locked ? "cursor-not-allowed" : "cursor-pointer hover:bg-muted/50",
                          )}
                        >
                          <Checkbox
                            className="mt-0.5"
                            checked={checked}
                            disabled={locked}
                            onCheckedChange={(value) =>
                              setSelected((current) => {
                                const next = new Set(current);
                                if (value === true) next.add(item.name);
                                else next.delete(item.name);
                                return next;
                              })
                            }
                          />
                          <span className="flex min-w-0 flex-col">
                            <span className="font-medium">{item.name}</span>
                            <span className="text-xs text-muted-foreground">
                              {[item.description, item.unavailable].filter(Boolean).join(". ")}
                            </span>
                          </span>
                        </label>
                      </li>
                    );
                  })}
                </ul>
              ) : included.length === 0 ? (
                <p className="text-sm text-muted-foreground">
                  Nessuna estensione con questo nome per {name}.
                </p>
              ) : null}
              {included.length > 0 ? (
                <div className="flex flex-col gap-2">
                  <h3 className="text-sm font-medium">Già attive</h3>
                  <div className="flex flex-wrap gap-1">
                    {included.map((module) => (
                      <Badge key={module} variant="outline">
                        {module}
                      </Badge>
                    ))}
                  </div>
                </div>
              ) : null}
            </div>
          </>
        ) : error ? null : (
          <p className="text-sm text-muted-foreground">Leggo le estensioni disponibili…</p>
        )}
        {data?.update && changes.length > 0 ? (
          <p className="text-xs text-amber-700 dark:text-amber-400">
            Le estensioni sono pubblicate solo per l&apos;ultima versione: applicando, {name} passa
            anche alla {data.update}.
          </p>
        ) : null}
        <DialogFooter className="items-center">
          {changes.length > 0 ? (
            <span className="text-xs text-muted-foreground sm:mr-auto">{changes.join(", ")}</span>
          ) : null}
          {error && !data ? (
            <Button variant="outline" onClick={() => void load()}>
              Riprova
            </Button>
          ) : null}
          <Button variant="outline" disabled={busy} onClick={onClose}>
            {isAdmin ? "Annulla" : "Chiudi"}
          </Button>
          {isAdmin ? (
            <Button disabled={busy || changes.length === 0} onClick={() => void apply()}>
              Applica
            </Button>
          ) : null}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
