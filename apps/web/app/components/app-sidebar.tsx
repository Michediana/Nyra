import * as React from "react";
import { Link } from "react-router";
import {
  ChartLineIcon,
  ContainerIcon,
  DatabaseIcon,
  FolderIcon,
  GlobeIcon,
  LayoutDashboardIcon,
  PackageIcon,
  ShieldIcon,
  TerminalIcon,
} from "lucide-react";
import { NyraLogoHorizontal } from "~/components/logo";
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
    title: "Monitor risorse",
    url: "/monitor",
    icon: <ChartLineIcon />,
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
      { title: "Siti web", url: "/webserver" },
      { title: "WordPress", url: "/wordpress" },
      { title: "Memoria", url: "/memory" },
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
      { title: "Firewall", url: "/firewall" },
      { title: "Aggiornamenti", url: "/updates" },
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
                <NyraLogoHorizontal />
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
