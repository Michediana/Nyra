import { useCallback, useEffect, useState } from "react";
import { Link, Outlet, redirect, useLocation } from "react-router";
import { AppSidebar } from "~/components/app-sidebar";
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "~/components/ui/breadcrumb";
import { UploadPanel } from "~/components/upload-panel";
import { Separator } from "~/components/ui/separator";
import { SidebarInset, SidebarProvider, SidebarTrigger } from "~/components/ui/sidebar";
import { apiFetch, getCurrentUser } from "~/lib/api";
import { stackNotices, type DashboardContext, type Stack } from "~/lib/stack";
import type { Route } from "./+types/dashboard";

const pageTitles: Record<string, string> = {
  "/": "Dashboard",
  "/files": "File manager",
  "/files/trash": "File manager — Cestino",
  "/apps": "App Store",
  "/docker": "Docker — Panoramica",
  "/docker/containers": "Docker — Container",
  "/docker/images": "Docker — Immagini",
  "/docker/networks": "Docker — Network",
  "/docker/volumes": "Docker — Volumi",
  "/docker/compose": "Docker — Compose",
  "/webserver": "Siti web",
  "/wordpress": "WordPress",
  "/database": "Database",
  "/backups": "Backup",
  "/memory": "Memoria",
  "/monitor": "Monitor risorse",
  "/firewall": "Firewall",
  "/updates": "Aggiornamenti di sistema",
  "/terminal": "Terminale",
  "/account": "Account e sicurezza",
};

export async function clientLoader() {
  const user = await getCurrentUser();
  if (!user) {
    return redirect("/login");
  }
  return { user };
}

const STACK_REFRESH_MS = 10 * 60_000;
/** Nella dashboard si vede lo stato dei servizi. */
const SERVICES_REFRESH_MS = 10_000;

export default function DashboardLayout({ loaderData }: Route.ComponentProps) {
  const { user } = loaderData;
  const location = useLocation();
  const pageTitle =
    pageTitles[location.pathname] ??
    (location.pathname.startsWith("/webserver/") ? pageTitles["/webserver"] : "Dashboard");

  // Non nel loader: la dashboard lo ripete ogni secondo per le metriche.
  const [stack, setStack] = useState<Stack | null>(null);
  const [stackError, setStackError] = useState<string | null>(null);
  const reloadStack = useCallback(async () => {
    try {
      const response = await apiFetch("/api/stack");
      if (response.ok) {
        setStack((await response.json()) as Stack);
        setStackError(null);
        return;
      }
      const body = (await response.json().catch(() => null)) as { error?: string } | null;
      setStackError(body?.error ?? `lettura non riuscita (HTTP ${response.status})`);
    } catch {
      setStackError("server non raggiungibile");
    }
  }, []);
  const refreshMs = location.pathname === "/" ? SERVICES_REFRESH_MS : STACK_REFRESH_MS;
  useEffect(() => {
    void reloadStack();
    const interval = setInterval(() => {
      if (!document.hidden) void reloadStack();
    }, refreshMs);
    return () => clearInterval(interval);
  }, [reloadStack, refreshMs]);

  return (
    <SidebarProvider>
      <AppSidebar user={user} notices={stackNotices(stack).length} />
      <SidebarInset className="brand-ambient min-w-0">
        <header className="flex h-16 shrink-0 items-center gap-2 transition-[width,height] ease-linear group-has-data-[collapsible=icon]/sidebar-wrapper:h-12">
          <div className="flex items-center gap-2 px-4">
            <SidebarTrigger className="-ml-1" />
            <Separator
              orientation="vertical"
              className="mr-2 data-vertical:h-4 data-vertical:self-auto"
            />
            <Breadcrumb>
              <BreadcrumbList>
                <BreadcrumbItem className="hidden md:block">
                  <BreadcrumbLink asChild>
                    <Link to="/">Nyra</Link>
                  </BreadcrumbLink>
                </BreadcrumbItem>
                <BreadcrumbSeparator className="hidden md:block" />
                <BreadcrumbItem>
                  <BreadcrumbPage>{pageTitle}</BreadcrumbPage>
                </BreadcrumbItem>
              </BreadcrumbList>
            </Breadcrumb>
          </div>
        </header>
        <div className="flex flex-1 flex-col gap-4 p-4 pt-0">
          <Outlet context={{ stack, setStack, stackError, reloadStack } satisfies DashboardContext} />
        </div>
      </SidebarInset>
      <UploadPanel />
    </SidebarProvider>
  );
}
