import { useState } from "react";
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
import { Label } from "~/components/ui/label";
import { hasFiles, siteSource } from "~/lib/backups";
import { waitJob } from "~/lib/databases";
import { post, type Site, type SiteDatabase } from "~/lib/sites";

const keyOf = (item: SiteDatabase) => `${item.instanceId}/${item.name}`;

/** Elimina il sito e, solo se lo si chiede, i suoi file e i suoi database. */
export function SiteDeleteDialog({
  site,
  sites,
  onClose,
  onDeleted,
}: {
  site: Site;
  /** Tutti i siti: un database può servire anche ad altri. */
  sites: Site[];
  /** changed: qualche database è stato eliminato, ma il sito c'è ancora. */
  onClose: (changed: boolean) => void;
  onDeleted: (warning: string | null) => void;
}) {
  const [deleteFiles, setDeleteFiles] = useState(false);
  const [selected, setSelected] = useState<string[]>([]);
  const [backup, setBackup] = useState(true);
  const [backupFiles, setBackupFiles] = useState(true);
  const [done, setDone] = useState<string[]>([]); // già eliminati, se poi qualcosa è fallito
  const [step, setStep] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const databases = site.databases.filter((item) => !done.includes(keyOf(item)));
  const usedBy = (item: SiteDatabase) =>
    sites.filter(
      (other) =>
        other.domain !== site.domain &&
        other.databases.some((database) => keyOf(database) === keyOf(item)),
    );

  const remove = async () => {
    setError(null);
    // il sito per ultimo: se un database non si elimina, da qui si può riprovare
    for (const item of databases.filter((other) => selected.includes(keyOf(other)))) {
      setStep(`Elimino il database ${item.name}…`);
      const started = await post("/api/db/databases/delete", { ...item, backup });
      const failure = started.error ?? (started.jobId ? await waitJob(started.jobId) : null);
      if (failure) {
        setError(`Il database ${item.name} non è stato eliminato, e nemmeno il sito.\n${failure}`);
        setStep(null);
        return;
      }
      setDone((current) => [...current, keyOf(item)]);
    }
    if (deleteFiles && backupFiles && hasFiles(site)) {
      setStep("Salvo i file del sito…");
      const started = await post("/api/db/backups/create", {
        instanceId: siteSource(site.domain).appId,
      });
      const failure = started.error ?? (started.jobId ? await waitJob(started.jobId) : null);
      if (failure) {
        setError(`I file non sono stati salvati, quindi il sito non è stato eliminato.\n${failure}`);
        setStep(null);
        return;
      }
    }
    setStep("Elimino il sito…");
    const result = await post("/api/sites/delete", { domain: site.domain, deleteFiles });
    if (result.error) {
      setError(result.error);
      setStep(null);
      return;
    }
    onDeleted(result.warning);
  };

  return (
    <Dialog open onOpenChange={(open) => !open && step === null && onClose(done.length > 0)}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Eliminare {site.domain}?</DialogTitle>
          <DialogDescription>
            {site.kind === "node" ? "L'app viene fermata. " : ""}
            Il sito smette di rispondere e la sua configurazione viene rimossa, insieme agli accessi
            SSH e agli account SFTP. Ciò che non selezioni qui sotto resta sul server.
          </DialogDescription>
        </DialogHeader>
        <fieldset disabled={step !== null} className="flex min-w-0 flex-col gap-3">
          <Label className="items-start font-normal">
            <Checkbox
              checked={deleteFiles}
              onCheckedChange={(value) => setDeleteFiles(value === true)}
            />
            <span>
              Elimina anche i file
              <span className="block font-mono text-xs break-all text-muted-foreground">
                {site.root}
              </span>
              {deleteFiles && !(backupFiles && hasFiles(site)) ? (
                <span className="block text-xs text-destructive">
                  Senza una copia non si recuperano.
                </span>
              ) : null}
            </span>
          </Label>
          {deleteFiles && hasFiles(site) ? (
            <Label className="pl-6 font-normal">
              <Checkbox
                checked={backupFiles}
                onCheckedChange={(value) => setBackupFiles(value === true)}
              />
              Prima salva un backup dei file (consigliato)
            </Label>
          ) : null}
          {databases.map((item) => {
            const others = usedBy(item);
            return (
              <Label key={keyOf(item)} className="items-start font-normal">
                <Checkbox
                  checked={selected.includes(keyOf(item))}
                  onCheckedChange={(value) =>
                    setSelected((current) =>
                      value === true
                        ? [...current, keyOf(item)]
                        : current.filter((key) => key !== keyOf(item)),
                    )
                  }
                />
                <span>
                  Elimina anche il database {item.name}
                  {others.length > 0 ? (
                    <span className="block text-xs text-amber-700 dark:text-amber-400">
                      Lo usa anche {others.map((other) => other.domain).join(", ")}: smetterebbe di
                      funzionare.
                    </span>
                  ) : null}
                </span>
              </Label>
            );
          })}
          {databases.some((item) => selected.includes(keyOf(item))) ? (
            <Label className="font-normal">
              <Checkbox checked={backup} onCheckedChange={(value) => setBackup(value === true)} />
              Prima salva un backup dei database (consigliato)
            </Label>
          ) : null}
        </fieldset>
        {error ? (
          <p role="alert" className="text-sm whitespace-pre-wrap text-destructive">
            {error}
          </p>
        ) : null}
        {step ? (
          <p role="status" className="text-sm text-muted-foreground">
            {step} Non chiudere questa pagina.
          </p>
        ) : null}
        <DialogFooter>
          <Button
            variant="outline"
            disabled={step !== null}
            onClick={() => onClose(done.length > 0)}
          >
            Annulla
          </Button>
          <Button variant="destructive" disabled={step !== null} onClick={() => void remove()}>
            {step ? "Elimino…" : "Elimina"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
