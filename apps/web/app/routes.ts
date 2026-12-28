import { type RouteConfig, index, layout, route } from "@react-router/dev/routes";

export default [
  layout("routes/dashboard.tsx", [
    index("routes/home.tsx"),
    route("files", "routes/files.tsx"),
    route("files/trash", "routes/files.trash.tsx"),
    route("apps", "routes/apps.tsx"),
    route("docker", "routes/docker.overview.tsx"),
    route("docker/containers", "routes/docker.containers.tsx"),
    route("docker/images", "routes/docker.images.tsx"),
    route("docker/networks", "routes/docker.networks.tsx"),
    route("docker/volumes", "routes/docker.volumes.tsx"),
    route("docker/compose", "routes/docker.compose.tsx"),
    route("webserver", "routes/webserver.tsx"),
    route("webserver/:domain", "routes/webserver.site.tsx"),
    route("database", "routes/database.tsx"),
    route("backups", "routes/backups.tsx"),
    route("firewall", "routes/firewall.tsx"),
    route("updates", "routes/updates.tsx"),
    route("terminal", "routes/terminal.tsx"),
  ]),
  route("docker/hub-search", "routes/docker.hub.search.ts"),
  route("docker/hub-tags", "routes/docker.hub.tags.ts"),
  route("files/content", "routes/files.content.ts"),
  route("login", "routes/login.tsx"),
  route("setup", "routes/setup.tsx"),
  route("logout", "routes/logout.tsx"),
] satisfies RouteConfig;
