import { type RouteConfig, index, layout, route } from "@react-router/dev/routes";

export default [
  layout("routes/dashboard.tsx", [
    index("routes/home.tsx"),
    route("files", "routes/files.tsx"),
  ]),
  route("files/download", "routes/files.download.ts"),
  route("files/content", "routes/files.content.ts"),
  route("login", "routes/login.tsx"),
  route("setup", "routes/setup.tsx"),
  route("logout", "routes/logout.tsx"),
] satisfies RouteConfig;
