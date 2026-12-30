import { useState } from "react";
import { useRevalidator } from "react-router";
import { RefreshCwIcon } from "lucide-react";
import { AppIcon } from "~/components/app-icon";
import { JobLogDialog } from "~/components/job-log-dialog";
import { Badge } from "~/components/ui/badge";
import { Button } from "~/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "~/components/ui/card";
import { post } from "~/lib/sites";
import { formatDate, type ComposerVersion } from "~/lib/stack";

/** Composer nell'App Store: arriva da sé con PHP, qui si può solo aggiornare. */
export function ComposerCard({ versions, isAdmin }: { versions: ComposerVersion[]; isAdmin: boolean }) {
  const { revalidate } = useRevalidator();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [jobId, setJobId] = useState<string | null>(null);
  const [jobOpen, setJobOpen] = useState(false);

  const upgrade = async () => {
    setBusy(true);
    const started = await post("/api/stack/composer", {});
    setError(started.error);
    if (started.jobId) {
      setJobId(started.jobId);
      setJobOpen(true);
    }
    setBusy(false);
  };

  return (
    <Card className="flex flex-col">
      <CardHeader className="flex items-start gap-3">
        <AppIcon app="composer" />
        <div className="flex min-w-0 flex-col gap-1">
          <CardTitle>Composer</CardTitle>
          <CardDescription>
            Installa le dipendenze dei siti PHP. Arriva insieme a PHP e vale per tutti i siti: si usa
            dalla scheda Composer del sito, dal terminale, via SSH e negli script di deploy.
          </CardDescription>
        </div>
      </CardHeader>
      <CardContent className="flex flex-1 flex-col items-start gap-3">
        {versions.map((item) => (
          <div key={item.version} className="flex flex-col gap-1">
            <div className="flex flex-wrap gap-1.5">
              <Badge variant="secondary">installato {item.version}</Badge>
              {item.update ? <Badge>disponibile {item.update}</Badge> : null}
            </div>
            {item.supportEndsAt ? (
              <p className="text-xs text-muted-foreground">
                Solo per le versioni di PHP più vecchie. Supporto fino al {formatDate(item.supportEndsAt)}.
              </p>
            ) : null}
          </div>
        ))}
        {versions.some((item) => item.update) ? (
          <Button size="sm" disabled={!isAdmin || busy} onClick={() => void upgrade()}>
            <RefreshCwIcon data-icon="inline-start" />
            Aggiorna
          </Button>
        ) : null}
        {error ? (
          <p role="alert" className="text-sm whitespace-pre-wrap text-destructive">
            {error}
          </p>
        ) : null}
      </CardContent>
      <JobLogDialog
        open={jobOpen}
        onOpenChange={setJobOpen}
        jobId={jobId}
        title="Aggiornamento di Composer"
        pollPath="/api/stack/job"
        onSettled={() => void revalidate()}
      />
    </Card>
  );
}
