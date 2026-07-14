import { Link, useRevalidator } from "react-router";
import {
  BoxesIcon,
  ContainerIcon,
  CpuIcon,
  DatabaseIcon,
  GlobeIcon,
  LayersIcon,
  MemoryStickIcon,
  NetworkIcon,
  RefreshCwIcon,
} from "lucide-react";
import { Badge } from "~/components/ui/badge";
import { Card, CardContent, CardHeader, CardTitle } from "~/components/ui/card";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "~/components/ui/empty";
import { Button } from "~/components/ui/button";
import { apiFetch } from "~/lib/api";
import type { Route } from "./+types/docker.overview";

type DockerContainer = {
  id: string;
  name: string;
  image: string;
  state: string;
  status: string;
  ports: string;
  createdAt: string;
};

type DockerContainerStats = {
  id: string;
  name: string;
  cpuPercent: string;
  memUsage: string;
  memPercent: string;
};

type DockerInfo = {
  installed: boolean;
  daemonRunning: boolean;
  version: string | null;
  composeAvailable: boolean;
  message: string | null;
  registries: string[];
};

/** Ogni sorgente è indipendente: se una fallisce le altre restano visibili. */
async function fetchJson<T>(request: Request, path: string): Promise<T | null> {
  try {
    const response = await apiFetch(request, path);
    if (!response.ok) return null;
    return (await response.json()) as T;
  } catch {
    return null;
  }
}

export async function loader({ request }: Route.LoaderArgs) {
  const [info, containers, images, networks, volumes, compose, stats] = await Promise.all([
    fetchJson<DockerInfo>(request, "/api/docker"),
    fetchJson<{ containers: DockerContainer[] }>(request, "/api/docker/containers"),
    fetchJson<{ images: unknown[] }>(request, "/api/docker/images"),
    fetchJson<{ networks: unknown[] }>(request, "/api/docker/networks"),
    fetchJson<{ volumes: unknown[] }>(request, "/api/docker/volumes"),
    fetchJson<{ projects: unknown[] }>(request, "/api/docker/compose"),
    fetchJson<{ stats: DockerContainerStats[] }>(request, "/api/docker/stats"),
  ]);

  return {
    info,
    containers: containers?.containers ?? null,
    imageCount: images ? images.images.length : null,
    networkCount: networks ? networks.networks.length : null,
    volumeCount: volumes ? volumes.volumes.length : null,
    composeCount: compose ? compose.projects.length : null,
    stats: stats?.stats ?? [],
  };
}

function StatCard({
  title,
  value,
  icon,
  to,
}: {
  title: string;
  value: number | null;
  icon: React.ReactNode;
  to?: string;
}) {
  const body = (
    <Card className="h-full gap-2 py-4 transition-colors hover:bg-accent/50">
      <CardHeader className="px-4">
        <CardTitle className="flex items-center gap-2 text-sm font-medium text-muted-foreground">
          {icon}
          {title}
        </CardTitle>
      </CardHeader>
      <CardContent className="px-4">
        <span className="text-2xl font-semibold tabular-nums">{value ?? "—"}</span>
      </CardContent>
    </Card>
  );
  return to ? <Link to={to}>{body}</Link> : body;
}

function StateBadge({ state }: { state: string }) {
  if (state === "running") {
    return (
      <Badge variant="secondary" className="text-emerald-600 dark:text-emerald-400">
        running
      </Badge>
    );
  }
  if (state === "paused") {
    return <Badge variant="secondary">paused</Badge>;
  }
  if (state === "dead" || state === "restarting") {
    return <Badge variant="destructive">{state}</Badge>;
  }
  return <Badge variant="outline">{state || "sconosciuto"}</Badge>;
}

export default function DockerOverview({ loaderData }: Route.ComponentProps) {
  const { info, containers, imageCount, networkCount, volumeCount, composeCount, stats } =
    loaderData;
  const revalidator = useRevalidator();

  const dockerUnavailable = !info || !info.installed || !info.daemonRunning;
  // le statistiche riguardano solo i container in esecuzione: match per nome
  const statsByName = new Map(stats.map((item) => [item.name, item]));
  const runningCount = containers?.filter((c) => c.state === "running").length ?? null;

  return (
    <div className="flex flex-1 flex-col gap-4">
      <div className="flex items-center gap-2">
        <h1 className="text-lg font-semibold">Panoramica</h1>
        {info?.version ? (
          <Badge variant="outline">Docker {info.version}</Badge>
        ) : null}
        <div className="ml-auto">
          <Button
            variant="outline"
            size="sm"
            onClick={() => revalidator.revalidate()}
            disabled={revalidator.state !== "idle"}
          >
            <RefreshCwIcon data-icon="inline-start" />
            Aggiorna
          </Button>
        </div>
      </div>

      {dockerUnavailable ? (
        <div className="rounded-lg border border-destructive/50 bg-destructive/10 px-4 py-3 text-sm text-destructive">
          {info?.message ?? "Docker non è raggiungibile: controlla che sia installato e in esecuzione."}
        </div>
      ) : null}

      <div className="grid grid-cols-2 gap-4 sm:grid-cols-3 xl:grid-cols-5">
        <StatCard
          title="Container"
          value={containers ? containers.length : null}
          icon={<ContainerIcon className="size-4" />}
          to="/docker/containers"
        />
        <StatCard
          title="Compose"
          value={composeCount}
          icon={<LayersIcon className="size-4" />}
          to="/docker/compose"
        />
        <StatCard
          title="Immagini"
          value={imageCount}
          icon={<BoxesIcon className="size-4" />}
          to="/docker/images"
        />
        <StatCard
          title="Network"
          value={networkCount}
          icon={<NetworkIcon className="size-4" />}
          to="/docker/networks"
        />
        <StatCard
          title="Volumi"
          value={volumeCount}
          icon={<DatabaseIcon className="size-4" />}
          to="/docker/volumes"
        />
      </div>

      <div className="flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
        <GlobeIcon className="size-4" />
        <span className="font-medium">Registry:</span>
        {info && info.registries.length > 0 ? (
          info.registries.map((registry) => (
            <Badge key={registry} variant="secondary">
              {registry}
            </Badge>
          ))
        ) : (
          <span>—</span>
        )}
      </div>

      <div className="flex items-center gap-2">
        <h2 className="text-base font-semibold">Container</h2>
        {runningCount !== null && containers ? (
          <span className="text-sm text-muted-foreground">
            {runningCount} in esecuzione su {containers.length}
          </span>
        ) : null}
      </div>

      {!containers || containers.length === 0 ? (
        <Empty className="flex-1 rounded-xl border border-dashed">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <ContainerIcon />
            </EmptyMedia>
            <EmptyTitle>Nessun container</EmptyTitle>
            <EmptyDescription>
              {dockerUnavailable
                ? "Docker non è raggiungibile: controlla che sia installato e in esecuzione."
                : "Avvia un container o un progetto compose per vederlo qui."}
            </EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : (
        <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
          {containers.map((container) => {
            const containerStats = statsByName.get(container.name);
            return (
              <Card key={container.id} className="gap-3 py-4">
                <CardHeader className="px-4">
                  <CardTitle className="flex items-center gap-2 text-sm">
                    <span className="truncate">{container.name}</span>
                    <span className="ml-auto shrink-0">
                      <StateBadge state={container.state} />
                    </span>
                  </CardTitle>
                </CardHeader>
                <CardContent className="flex flex-col gap-2 px-4 text-sm">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-muted-foreground">Immagine</span>
                    <span className="max-w-48 truncate font-mono text-xs">
                      {container.image}
                    </span>
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-muted-foreground">Creato</span>
                    <span className="truncate text-xs">{container.createdAt || "—"}</span>
                  </div>
                  <div className="mt-1 grid grid-cols-2 gap-2">
                    <div className="flex items-center gap-2 rounded-lg border px-3 py-2">
                      <CpuIcon className="size-4 text-muted-foreground" />
                      <div className="flex flex-col">
                        <span className="text-xs text-muted-foreground">CPU</span>
                        <span className="font-medium tabular-nums">
                          {containerStats?.cpuPercent ?? "—"}
                        </span>
                      </div>
                    </div>
                    <div className="flex items-center gap-2 rounded-lg border px-3 py-2">
                      <MemoryStickIcon className="size-4 text-muted-foreground" />
                      <div className="flex flex-col">
                        <span className="text-xs text-muted-foreground">RAM</span>
                        <span
                          className="truncate font-medium tabular-nums"
                          title={containerStats?.memUsage}
                        >
                          {containerStats
                            ? `${containerStats.memPercent} · ${containerStats.memUsage}`
                            : "—"}
                        </span>
                      </div>
                    </div>
                  </div>
                </CardContent>
              </Card>
            );
          })}
        </div>
      )}
    </div>
  );
}
