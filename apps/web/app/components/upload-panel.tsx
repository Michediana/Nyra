import { useState } from "react";
import { CheckIcon, ChevronDownIcon, ChevronUpIcon, RotateCwIcon, TriangleAlertIcon, UploadIcon, XIcon } from "lucide-react";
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
import { Progress } from "~/components/ui/progress";
import { formatBytes, formatUptime } from "~/lib/format";
import { cancelUploads, retryFailedUploads, useUploads } from "~/lib/uploads";

const percent = (sent: number, size: number) => (size > 0 ? Math.min(100, (sent / size) * 100) : 0);

/** Resta visibile in tutte le pagine finché ci sono caricamenti. */
export function UploadPanel() {
  const uploads = useUploads();
  const [open, setOpen] = useState(true);
  const [confirm, setConfirm] = useState(false);
  if (uploads.total === 0) return null;

  const { running, done, total, sentBytes, totalBytes, bytesPerSecond, active, failures, failed } = uploads;
  const left = bytesPerSecond > 0 ? (totalBytes - sentBytes) / bytesPerSecond : null;
  const title = running
    ? `Caricamento ${Math.min(done + failed + 1, total)} di ${total}`
    : failed > 0
      ? `${failed} non caricat${failed === 1 ? "o" : "i"} su ${total}`
      : `${total} caricat${total === 1 ? "o" : "i"}`;

  return (
    <section
      aria-label="Caricamenti"
      className="fixed right-4 bottom-4 z-40 w-[min(24rem,calc(100vw-2rem))] rounded-xl border bg-popover text-popover-foreground shadow-lg"
    >
      <div className="flex items-center gap-2 px-3 py-2">
        {running ? (
          <UploadIcon className="size-4 text-muted-foreground" />
        ) : failed > 0 ? (
          <TriangleAlertIcon className="size-4 text-destructive" />
        ) : (
          <CheckIcon className="size-4 text-muted-foreground" />
        )}
        <span className="text-sm font-medium tabular-nums">{title}</span>
        <div className="ml-auto flex">
          <Button variant="ghost" size="icon" className="size-8" onClick={() => setOpen(!open)}>
            {open ? <ChevronDownIcon /> : <ChevronUpIcon />}
            <span className="sr-only">{open ? "Riduci" : "Espandi"}</span>
          </Button>
          <Button
            variant="ghost"
            size="icon"
            className="size-8"
            onClick={() => (running ? setConfirm(true) : cancelUploads())}
          >
            <XIcon />
            <span className="sr-only">{running ? "Annulla caricamenti" : "Chiudi"}</span>
          </Button>
        </div>
      </div>
      {running ? (
        <div className="px-3 pb-2">
          <Progress value={percent(sentBytes, totalBytes)} aria-label="Avanzamento totale" />
          <p className="mt-1.5 text-xs text-muted-foreground tabular-nums">
            {formatBytes(sentBytes)} di {formatBytes(totalBytes)}
            {bytesPerSecond > 0 ? ` · ${formatBytes(bytesPerSecond)}/s` : ""}
            {left !== null ? ` · ${left < 60 ? "meno di 1m" : formatUptime(left)}` : ""}
          </p>
        </div>
      ) : null}
      {open && (active.length > 0 || failed > 0) ? (
        <ul className="flex max-h-64 flex-col gap-2 overflow-y-auto border-t px-3 py-2 text-xs">
          {active.map((file) => (
            <li key={file.id}>
              <div className="flex gap-2">
                <span className="truncate" title={file.name}>{file.name}</span>
                <span className="ml-auto shrink-0 text-muted-foreground tabular-nums">
                  {file.retrying ? "riprovo…" : `${Math.floor(percent(file.sent, file.size))}%`}
                </span>
              </div>
              <Progress className="mt-1" value={percent(file.sent, file.size)} aria-label={file.name} />
            </li>
          ))}
          {failures.map((failure) => (
            <li key={failure.id} className="text-destructive">
              <p className="truncate font-medium" title={failure.name}>{failure.name}</p>
              <p>{failure.error}</p>
            </li>
          ))}
          {failed > failures.length ? <li className="text-destructive">e altri {failed - failures.length}</li> : null}
        </ul>
      ) : null}
      {failed > 0 ? (
        <div className="border-t p-2">
          <Button size="sm" variant="outline" className="w-full" onClick={retryFailedUploads}>
            <RotateCwIcon data-icon="inline-start" />
            Riprova {failed === 1 ? "il file non riuscito" : `i ${failed} non riusciti`}
          </Button>
        </div>
      ) : null}

      <AlertDialog open={confirm && running} onOpenChange={setConfirm}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Annullare i caricamenti?</AlertDialogTitle>
            <AlertDialogDescription>
              I file già completati restano sul server, quelli a metà vengono eliminati.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Continua a caricare</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={cancelUploads}>
              Annulla caricamenti
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </section>
  );
}
