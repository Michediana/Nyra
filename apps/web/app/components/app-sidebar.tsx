import * as React from "react";
import { Link } from "react-router";
import {
  ContainerIcon,
  DatabaseIcon,
  FolderIcon,
  GlobeIcon,
  LayoutDashboardIcon,
  PackageIcon,
  ServerIcon,
  ShieldIcon,
  TerminalIcon,
} from "lucide-react";
import { NavMain } from "~/components/nav-main";
import { NavUser } from "~/components/nav-user";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarRail,
} from "~/components/ui/sidebar";
import type { CurrentUser } from "~/lib/api";

const navMain = [
  {
    title: "Dashboard",
    url: "/",
    icon: <LayoutDashboardIcon />,
  },
  {
    title: "File manager",
    url: "/files",
    icon: <FolderIcon />,
  },
  {
    title: "App Store",
    url: "/apps",
    icon: <PackageIcon />,
  },
  {
    title: "Docker",
    url: "#",
    icon: <ContainerIcon />,
    items: [
      { title: "Panoramica", url: "/docker" },
      { title: "Container", url: "/docker/containers" },
      { title: "Immagini", url: "/docker/images" },
      { title: "Network", url: "/docker/networks" },
      { title: "Volumi", url: "/docker/volumes" },
      { title: "Compose", url: "/docker/compose" },
    ],
  },
  {
    title: "Servizi",
    url: "#",
    icon: <GlobeIcon />,
    items: [
      { title: "Web server", url: "/webserver" },
      { title: "Cron", url: "#" },
    ],
  },
  {
    title: "Database",
    url: "#",
    icon: <DatabaseIcon />,
    items: [
      { title: "Istanze", url: "/database" },
      { title: "Backup", url: "/backups" },
    ],
  },
  {
    title: "Sicurezza",
    url: "#",
    icon: <ShieldIcon />,
    items: [
      { title: "Firewall", url: "#" },
      { title: "Certificati SSL", url: "#" },
    ],
  },
  {
    title: "Terminale",
    url: "/terminal",
    icon: <TerminalIcon />,
  },
];

export function AppSidebar({
  user,
  notices,
  ...props
}: React.ComponentProps<typeof Sidebar> & {
  user: CurrentUser;
  /** app da aggiornare o con il supporto finito o in scadenza */
  notices: number;
}) {
  return (
    <Sidebar collapsible="icon" {...props}>
      <SidebarHeader>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton size="lg" asChild>
              <Link to="/">
                <div className="flex aspect-square size-8 items-center justify-center rounded-lg bg-sidebar-primary text-sidebar-primary-foreground">
                  <ServerIcon className="size-4" />
                </div>
                <div className="grid flex-1 text-left text-sm leading-tight">
                  <span className="truncate font-medium">Nyra</span>
                  <span className="truncate text-xs">Pannello server</span>
                </div>
              </Link>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarHeader>
      <SidebarContent>
        <NavMain items={navMain} badges={{ "/apps": notices }} />
      </SidebarContent>
      <SidebarFooter>
        <NavUser user={user} />
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>
  );
}
