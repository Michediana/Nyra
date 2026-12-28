import { serviceStatus, type ServiceTone, type StackInstance } from "~/lib/stack";
import { cn } from "~/lib/utils";

const TEXT: Record<ServiceTone, string> = {
  ok: "text-emerald-700 dark:text-emerald-400",
  problem: "text-destructive",
  stopped: "text-muted-foreground",
  pending: "text-amber-700 dark:text-amber-400",
};

const DOT: Record<ServiceTone, string> = {
  ok: "bg-emerald-500",
  problem: "bg-destructive",
  stopped: "border border-muted-foreground",
  pending: "animate-pulse bg-amber-500",
};

/** Lo stato è scritto, il colore lo ripete soltanto. */
export function ServiceStatus({ instance }: { instance: StackInstance }) {
  const { tone, label } = serviceStatus(instance);
  return (
    <span className={cn("inline-flex items-center gap-1.5 text-xs font-medium", TEXT[tone])}>
      <span aria-hidden className={cn("size-2 shrink-0 rounded-full", DOT[tone])} />
      {label}
    </span>
  );
}
