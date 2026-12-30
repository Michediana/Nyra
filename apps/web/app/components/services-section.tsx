import { useState } from "react";
import { Link, useRouteLoaderData } from "react-router";
import { TriangleAlertIcon } from "lucide-react";
import { AppIcon } from "~/components/app-icon";
import { ServiceDialog } from "~/components/service-dialog";
import { ServiceStatus } from "~/components/service-status";
import { Badge } from "~/components/ui/badge";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "~/components/ui/card";
import { Skeleton } from "~/components/ui/skeleton";
import { CARD_BUTTON, CLICKABLE_CARD } from "~/lib/clickable-card";
import { formatBytes, formatElapsed } from "~/lib/format";
import {
  serviceStatus,
  stackServices,
  useDashboardContext,
  type ServiceTone,
  type StackInstance,
} from "~/lib/stack";
import { cn } from "~/lib/utils";
import type { clientLoader as dashboardLoader } from "~/routes/dashboard";

const GRID = "grid auto-rows-fr gap-4 md:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4";

function ServiceCard({ instance, onOpen }: { instance: StackInstance; onOpen: () => void }) {
  const details = [
    instance.startedAt ? `attivo da ${formatElapsed(instance.startedAt)}` : null,
    instance.memoryBytes !== null ? `${formatBytes(instance.memoryBytes)} di RAM` : null,
  ].filter(Boolean);
  return (
    <Card
      className={cn(
        CLICKABLE_CARD,
        serviceStatus(instance).tone === "problem" && "bg-destructive/5 ring-destructive/40",
      )}
    >
      <CardHeader className="flex items-start gap-3">
        <AppIcon app={instance.app} />
        <div className="flex min-w-0 flex-1 flex-col gap-1">
          <CardTitle className="flex items-center gap-2">
            <button
              type="button"
              className={cn(CARD_BUTTON, "truncate text-left")}
              aria-label={`${instance.name}: apri dettagli e configurazione`}
              aria-haspopup="dialog"
              onClick={onOpen}
            >
              {instance.name}
            </button>
            {instance.update ? (
              <Badge variant="outline" className="ml-auto">
                da aggiornare
              </Badge>
            ) : null}
          </CardTitle>
          <CardDescription>{instance.version}</CardDescription>
        </div>
      </CardHeader>
      <CardContent className="mt-auto flex flex-col gap-1">
        <ServiceStatus instance={instance} />
        {instance.problem ? <p className="text-xs">{instance.problem}</p> : null}
        {details.length > 0 ? (
          <p className="text-xs text-muted-foreground">{details.join(" · ")}</p>
        ) : null}
      </CardContent>
    </Card>
  );
}

const SUMMARY: { tone: ServiceTone; label: string }[] = [
  { tone: "ok", label: "online" },
  { tone: "problem", label: "con problemi" },
  { tone: "stopped", label: "offline" },
  { tone: "pending", label: "in avvio o in arresto" },
];

/** I servizi installati sotto /nyra, con lo stato aggiornato dal layout. */
export function ServicesSection() {
  const { stack, stackError, reloadStack } = useDashboardContext();
  const user = useRouteLoaderData<typeof dashboardLoader>("routes/dashboard")?.user;
  const [openId, setOpenId] = useState<string | null>(null);

  const services = stack ? stackServices(stack) : [];
  const opened = services.find(({ instance }) => instance.id === openId);
  const summary = SUMMARY.flatMap(({ tone, label }) => {
    const count = services.filter(({ instance }) => serviceStatus(instance).tone === tone).length;
    return count > 0 ? [`${count} ${label}`] : [];
  });

  return (
    <section className="flex flex-col gap-4">
      <div className="flex items-baseline gap-2">
        <h2 className="font-heading text-sm font-medium">Servizi</h2>
        <span className="text-xs text-muted-foreground">{summary.join(" · ")}</span>
        {services.length > 0 ? (
          <Link to="/memory" className="ml-auto text-xs text-primary underline-offset-4 hover:underline">
            La RAM basta?
          </Link>
        ) : null}
      </div>
      {stackError ? (
        <p role="alert" className="flex items-center gap-2 text-sm text-destructive">
          <TriangleAlertIcon className="size-4 shrink-0" />
          Stato dei servizi non disponibile: {stackError}.
          {stack ? " Questo è l'ultimo conosciuto." : ""}
        </p>
      ) : null}
      {services.length > 0 ? (
        <div className={cn(GRID, stackError && "opacity-60")}>
          {services.map(({ instance }) => (
            <ServiceCard
              key={instance.id}
              instance={instance}
              onOpen={() => setOpenId(instance.id)}
            />
          ))}
        </div>
      ) : stack ? (
        <p className="text-sm text-muted-foreground">
          {stack.supported ? (
            <>
              Nessun servizio installato.{" "}
              <Link to="/apps" className="text-primary underline-offset-4 hover:underline">
                Apri l&apos;App Store
              </Link>
            </>
          ) : (
            stack.message
          )}
        </p>
      ) : stackError ? null : (
        <div className={GRID}>
          {[0, 1, 2].map((item) => (
            <Skeleton key={item} className="h-32 rounded-xl" />
          ))}
        </div>
      )}
      {opened ? (
        <ServiceDialog
          key={opened.instance.id}
          app={opened.app}
          instance={opened.instance}
          isAdmin={user?.role === "admin"}
          canOperate={user?.role === "admin" || user?.role === "operator"}
          onChanged={reloadStack}
          onClose={() => setOpenId(null)}
        />
      ) : null}
    </section>
  );
}
