import cookie from "@fastify/cookie";
import rateLimit from "@fastify/rate-limit";
import session from "@fastify/session";
import websocket from "@fastify/websocket";
import Fastify from "fastify";
import {
  serializerCompiler,
  validatorCompiler,
  type ZodTypeProvider,
} from "fastify-type-provider-zod";
import { z } from "zod";
import { sendOperation } from "./agent-client.js";
import { getSessionSecret } from "./auth/session-secret.js";
import { DrizzleSessionStore } from "./auth/session-store.js";
import { loadCurrentUser, requireAuth } from "./auth/current-user.js";
import { runMigrations } from "./db/migrate.js";
import { appsRoutes } from "./routes/apps.js";
import { authRoutes } from "./routes/auth.js";
import { dbRoutes } from "./routes/db.js";
import { dockerRoutes } from "./routes/docker.js";
import { filesRoutes } from "./routes/files.js";
import { setupRoutes } from "./routes/setup.js";
import { sitesRoutes } from "./routes/sites.js";
import { systemRoutes } from "./routes/system.js";
import { terminalRoutes } from "./routes/terminal.js";

runMigrations();

const app = Fastify({ logger: true }).withTypeProvider<ZodTypeProvider>();

app.setValidatorCompiler(validatorCompiler);
app.setSerializerCompiler(serializerCompiler);

await app.register(cookie);
await app.register(rateLimit, { max: 200, timeWindow: "1 minute" });
await app.register(session, {
  secret: getSessionSecret(),
  store: new DrizzleSessionStore(),
  cookie: {
    httpOnly: true,
    secure: process.env.NODE_ENV === "production",
    sameSite: "lax",
    maxAge: 1000 * 60 * 60 * 24 * 7,
  },
});

app.addHook("onRequest", loadCurrentUser);

await app.register(websocket);

await app.register(setupRoutes);
await app.register(authRoutes);
await app.register(filesRoutes);
await app.register(appsRoutes);
await app.register(dbRoutes);
await app.register(dockerRoutes);
await app.register(sitesRoutes);
await app.register(systemRoutes);
await app.register(terminalRoutes);

app.get("/health", async () => ({ status: "ok" }));

app.post(
  "/api/system/service-restart",
  {
    preHandler: requireAuth,
    schema: {
      body: z.object({
        service: z.string(),
      }),
    },
  },
  async (request) => {
    const currentUser = request.currentUser!;
    return sendOperation(
      { type: "service.restart", payload: { service: request.body.service } },
      { userId: currentUser.id, username: currentUser.username, role: currentUser.role },
    );
  },
);

const port = Number(process.env.PORT ?? 4000);
app.listen({ port, host: "0.0.0.0" }).catch((error) => {
  app.log.error(error);
  process.exit(1);
});
