import { useEffect, useRef, useState } from "react";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "~/components/ui/dialog";

type JobLike = {
  id: string;
  /** queued e skipped ci sono solo per i deploy da Git */
  state: "queued" | "running" | "success" | "error" | "skipped";
  log: string;
  error: string | null;
};

const pending = (job: JobLike) => job.state === "running" || job.state === "queued";

/** Dialog riusabile per i job asincroni dell'agent (pull di immagini, compose,
 * pacchetti): interroga periodicamente le API e mostra il log in tempo reale. */
export function JobLogDialog<Job extends JobLike = JobLike>({
  open,
  onOpenChange,
  jobId,
  title,
  pollPath,
  onSettled,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  jobId: string | null;
  title: string;
  /** Endpoint a cui si aggiunge /<jobId> (es. "/api/docker/job"). */
  pollPath: string;
  /** Invocata una volta quando il job esce dallo stato running. */
  onSettled?: (job: Job) => void;
}) {
  const [job, setJob] = useState<Job | null>(null);
  const logRef = useRef<HTMLPreElement>(null);
  const settledRef = useRef(false);
  const onSettledRef = useRef(onSettled);
  useEffect(() => {
    onSettledRef.current = onSettled;
  }, [onSettled]);
  const settled = job !== null && !pending(job);

  // nuovo job: riparti da zero
  useEffect(() => {
    setJob(null);
    settledRef.current = false;
  }, [jobId]);

  // non dipende da job né da onSettled: a ogni risposta si ripartirebbe subito,
  // senza aspettare l'intervallo
  useEffect(() => {
    if (!open || !jobId || settled) return;

    let cancelled = false;
    const poll = async () => {
      try {
        const response = await fetch(`${pollPath}/${encodeURIComponent(jobId)}`);
        if (!response.ok || cancelled) return;
        const next = (await response.json()) as Job;
        if (cancelled || !next?.id) return;
        setJob(next);
        if (!pending(next) && !settledRef.current) {
          settledRef.current = true;
          onSettledRef.current?.(next);
        }
      } catch {
        // errore transitorio di rete: si ritenta al prossimo giro
      }
    };
    void poll();
    const interval = setInterval(poll, 1500);
    return () => {
      cancelled = true;
      clearInterval(interval);
    };
  }, [open, jobId, settled, pollPath]);

  // il log cresce: tieni la vista ancorata in fondo
  useEffect(() => {
    if (logRef.current) {
      logRef.current.scrollTop = logRef.current.scrollHeight;
    }
  }, [job?.log]);

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>
            {!job || pending(job)
              ? "Operazione in corso: puoi chiudere questa finestra, il job continua sul server."
              : job.state !== "error"
                ? "Operazione completata."
                : `Operazione fallita: ${job.error ?? "errore sconosciuto"}`}
          </DialogDescription>
        </DialogHeader>
        <pre
          ref={logRef}
          className="max-h-80 min-h-40 overflow-auto rounded-lg bg-muted p-3 font-mono text-xs whitespace-pre-wrap"
        >
          {job?.log || "In attesa dell'output…"}
        </pre>
        <DialogFooter>
          {job && !pending(job) ? (
            <Badge variant={job.state === "error" ? "destructive" : "secondary"}>
              {job.state === "error" ? "errore" : "completato"}
            </Badge>
          ) : null}
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            Chiudi
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
