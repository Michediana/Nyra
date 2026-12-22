import { useEffect, useMemo, useState } from "react";
import { ArrowDownIcon, ArrowUpIcon } from "lucide-react";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "~/components/ui/dialog";
import { Input } from "~/components/ui/input";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "~/components/ui/table";
import { formatBytes, formatPercent } from "~/lib/format";
import { cn } from "~/lib/utils";

type ProcessInfo = {
  pid: number;
  name: string;
  user: string | null;
  cpuPercent: number;
  memoryBytes: number;
  threads: number | null;
};

type SortKey = keyof ProcessInfo;
type Sort = { key: SortKey; descending: boolean };

const REFRESH_MS = 2_000;

const COLUMNS: Array<{ key: SortKey; label: string; numeric: boolean }> = [
  { key: "name", label: "Nome", numeric: false },
  { key: "pid", label: "PID", numeric: true },
  { key: "user", label: "Utente", numeric: false },
  { key: "cpuPercent", label: "CPU", numeric: true },
  { key: "memoryBytes", label: "Memoria", numeric: true },
  { key: "threads", label: "Thread", numeric: true },
];

function compareProcesses(a: ProcessInfo, b: ProcessInfo, { key, descending }: Sort): number {
  const left = a[key];
  const right = b[key];
  const order =
    typeof left === "number" && typeof right === "number"
      ? left - right
      : String(left ?? "").localeCompare(String(right ?? ""), "it", { sensitivity: "base" });
  // a parità di valore il PID tiene ferme le righe tra un aggiornamento e l'altro
  return (descending ? -order : order) || a.pid - b.pid;
}

function renderValue(process: ProcessInfo, key: SortKey): string {
  if (key === "cpuPercent") return formatPercent(process.cpuPercent);
  if (key === "memoryBytes") return formatBytes(process.memoryBytes);
  return String(process[key] ?? "—");
}

/** Elenco dei processi in tempo reale. Va montato all'apertura: l'ordinamento
 * iniziale dipende dalla card cliccata e il polling vive quanto il componente. */
export function ProcessesDialog({
  initialSort,
  summary,
  onClose,
}: {
  initialSort: "cpuPercent" | "memoryBytes";
  /** Uso complessivo di CPU e RAM, già aggiornato dalla dashboard. */
  summary: string | null;
  onClose: () => void;
}) {
  const [processes, setProcesses] = useState<ProcessInfo[] | null>(null);
  const [failed, setFailed] = useState(false);
  const [query, setQuery] = useState("");
  const [sort, setSort] = useState<Sort>({ key: initialSort, descending: true });

  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    // il giro successivo parte solo a risposta arrivata: niente richieste accavallate
    const poll = async () => {
      if (!document.hidden) {
        try {
          const response = await fetch("/api/system/processes", { signal: controller.signal });
          if (!response.ok) throw new Error(`HTTP ${response.status}`);
          const body = (await response.json()) as { processes: ProcessInfo[] };
          if (controller.signal.aborted) return;
          setProcesses(body.processes);
          setFailed(false);
        } catch {
          if (controller.signal.aborted) return;
          setFailed(true);
        }
      }
      timer = setTimeout(poll, REFRESH_MS);
    };
    void poll();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, []);

  // utente e thread non sono disponibili su tutti i sistemi operativi
  const columns = useMemo(
    () => COLUMNS.filter(({ key }) => !processes || processes.some((p) => p[key] !== null)),
    [processes],
  );

  const rows = useMemo(() => {
    const needle = query.trim().toLowerCase();
    return (processes ?? [])
      .filter(
        (p) =>
          !needle ||
          p.name.toLowerCase().includes(needle) ||
          String(p.pid).includes(needle) ||
          p.user?.toLowerCase().includes(needle),
      )
      .sort((a, b) => compareProcesses(a, b, sort));
  }, [processes, query, sort]);

  const toggleSort = (key: SortKey, numeric: boolean) =>
    setSort((current) =>
      current.key === key
        ? { key, descending: !current.descending }
        : { key, descending: numeric },
    );

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-4xl">
        <DialogHeader>
          <DialogTitle>Processi</DialogTitle>
          <DialogDescription>
            {processes ? `${processes.length} in esecuzione` : "Lettura in corso"}
            {summary && ` · ${summary}`}
          </DialogDescription>
        </DialogHeader>
        <Input
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          placeholder="Cerca per nome, PID o utente"
          aria-label="Cerca processi"
        />
        {failed && (
          <p role="alert" className="text-sm text-destructive">
            {processes
              ? "Aggiornamento non riuscito: i dati mostrati potrebbero non essere attuali."
              : "Impossibile leggere i processi dal server. Nuovo tentativo in corso."}
          </p>
        )}
        {/* lo scroll sta sul contenitore di Table, altrimenti l'intestazione sticky non aggancia */}
        <div className="min-w-0 rounded-lg border *:data-[slot=table-container]:h-[60vh] *:data-[slot=table-container]:overflow-auto">
          <Table>
            <TableHeader className="sticky top-0 z-10 bg-popover shadow-[inset_0_-1px_0_var(--border)]">
              <TableRow>
                {columns.map(({ key, label, numeric }) => {
                  const active = sort.key === key;
                  const SortIcon = sort.descending ? ArrowDownIcon : ArrowUpIcon;
                  return (
                    <TableHead
                      key={key}
                      aria-sort={
                        active ? (sort.descending ? "descending" : "ascending") : undefined
                      }
                    >
                      <button
                        type="button"
                        onClick={() => toggleSort(key, numeric)}
                        className={cn(
                          "flex w-full cursor-pointer items-center gap-1 rounded-sm outline-none focus-visible:ring-2 focus-visible:ring-ring",
                          numeric && "flex-row-reverse",
                        )}
                      >
                        {label}
                        <SortIcon className={cn("size-3.5", !active && "invisible")} />
                      </button>
                    </TableHead>
                  );
                })}
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((process) => (
                <TableRow key={process.pid}>
                  {columns.map(({ key, numeric }) => (
                    <TableCell
                      key={key}
                      title={key === "name" ? process.name : undefined}
                      className={cn(
                        "py-1.5",
                        numeric && "text-right tabular-nums",
                        key === "name" && "max-w-72 truncate font-medium",
                        sort.key === key && "bg-muted/50",
                      )}
                    >
                      {renderValue(process, key)}
                    </TableCell>
                  ))}
                </TableRow>
              ))}
              {rows.length === 0 && (
                <TableRow>
                  <TableCell
                    colSpan={columns.length}
                    className="py-8 text-center text-muted-foreground"
                  >
                    {processes
                      ? "Nessun processo corrisponde alla ricerca."
                      : failed
                        ? "Processi non disponibili."
                        : "Caricamento dei processi…"}
                  </TableCell>
                </TableRow>
              )}
            </TableBody>
          </Table>
        </div>
      </DialogContent>
    </Dialog>
  );
}
