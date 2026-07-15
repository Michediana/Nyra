import { type RouteConfig, index, layout, route } from "@react-router/dev/routes";

export default [
  layout("routes/dashboard.tsx", [
    index("routes/home.tsx"),
    route("files", "routes/files.tsx"),
    route("apps", "routes/apps.tsx"),
    route("docker", "routes/docker.overview.tsx"),
    route("docker/containers", "routes/docker.containers.tsx"),
    route("docker/images", "routes/docker.images.tsx"),
    route("docker/networks", "routes/docker.networks.tsx"),
    route("docker/volumes", "routes/docker.volumes.tsx"),
    route("docker/compose", "routes/docker.compose.tsx"),
    route("webserver", "routes/webserver.tsx"),
    route("terminal", "routes/terminal.tsx"),
  ]),
  route("apps/job", "routes/apps.job.ts"),
  route("webserver/job", "routes/webserver.job.ts"),
  route("docker/job", "routes/docker.job.ts"),
  route("docker/hub-search", "routes/docker.hub.search.ts"),
  route("docker/hub-tags", "routes/docker.hub.tags.ts"),
  route("docker/logs", "routes/docker.logs.ts"),
  route("docker/compose-file", "routes/docker.compose.file.ts"),
  route("files/download", "routes/files.download.ts"),
  route("files/content", "routes/files.content.ts"),
  route("login", "routes/login.tsx"),
  route("setup", "routes/setup.tsx"),
  route("logout", "routes/logout.tsx"),
] satisfies RouteConfig;
