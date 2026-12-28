import { useState } from "react";
import { Button } from "~/components/ui/button";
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
import { startFileJob } from "~/lib/archives";

type Format = "zip" | "tar.gz";

function CompressForm({ path, names, onStarted, onCancel }: {
  path: string;
  names: string[];
  onStarted: (jobId: string, archive: string) => void;
  onCancel: () => void;
}) {
  const [name, setName] = useState(
    names.length === 1 ? names[0]!.replace(/(.)\.[^.]+$/, "$1") : path.split("/").at(-1) || "archivio",
  );
  const [format, setFormat] = useState<Format>("zip");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const start = async () => {
    const archive = `${name.trim()}.${format}`;
    setBusy(true);
    setError(null);
    try {
      const jobId = await startFileJob("compress", { path, names, name: archive, format });
      if (jobId) onStarted(jobId, archive);
    } catch (reason) {
      setError((reason as Error).message);
    }
    setBusy(false);
  };

  return (
    <form
      className="contents"
      onSubmit={(event) => {
        event.preventDefault();
        void start();
      }}
    >
      <DialogHeader>
        <DialogTitle>Comprimi</DialogTitle>
        <DialogDescription className="break-words">
          {names.length === 1 ? names[0] : `${names.length} elementi`} in un nuovo archivio, nella stessa cartella.
        </DialogDescription>
      </DialogHeader>
      <div className="flex flex-col gap-2">
        <Label htmlFor="compress-name">Nome dell'archivio</Label>
        <div className="flex items-center gap-2">
          <Input
            id="compress-name"
            value={name}
            autoComplete="off"
            required
            onChange={(event) => setName(event.target.value)}
          />
          <Select value={format} onValueChange={(value) => setFormat(value as Format)}>
            <SelectTrigger aria-label="Formato" className="w-28 shrink-0">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                <SelectItem value="zip">.zip</SelectItem>
                <SelectItem value="tar.gz">.tar.gz</SelectItem>
              </SelectGroup>
            </SelectContent>
          </Select>
        </div>
        {error ? <p role="alert" className="text-sm text-destructive">{error}</p> : null}
      </div>
      <DialogFooter>
        <Button type="button" variant="outline" onClick={onCancel}>Annulla</Button>
        <Button type="submit" disabled={busy || name.trim() === ""}>{busy ? "Avvio…" : "Comprimi"}</Button>
      </DialogFooter>
    </form>
  );
}

export function FileCompressDialog({ path, names, onClose, onStarted }: {
  path: string;
  /** null: chiusa. */
  names: string[] | null;
  onClose: () => void;
  onStarted: (jobId: string, archive: string) => void;
}) {
  return (
    <Dialog open={names !== null} onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent>
        {names ? <CompressForm path={path} names={names} onStarted={onStarted} onCancel={onClose} /> : null}
      </DialogContent>
    </Dialog>
  );
}
