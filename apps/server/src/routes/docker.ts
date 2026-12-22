import type { FastifyReply, FastifyRequest } from "fastify";
import type { FastifyPluginAsyncZod } from "fastify-type-provider-zod";
import { z } from "zod";
import {
  ComposeAction,
  ComposeListResult,
  ComposeProjectName,
  ComposeReadResult,
  DockerContainerAction,
  DockerContainerListResult,
  DockerContainerLogsResult,
  DockerImageListResult,
  DockerImageRef,
  DockerInfoResult,
  DockerJob,
  DockerJobStartResult,
  DockerName,
  DockerNetworkListResult,
  DockerStatsResult,
  DockerVolumeListResult,
  MAX_COMPOSE_FILE_BYTES,
  PkgJobId,
  type Identity,
  type Operation,
} from "@nyra/protocol";
import { sendOperation } from "../agent-client.js";
import { requireAuth } from "../auth/current-user.js";

/** Rimozioni e modifica dei progetti compose sono riservate agli admin. */
async function requireAdminRole(request: FastifyRequest, reply: FastifyReply): Promise<void> {
  if (request.currentUser?.role !== "admin") {
    await reply.code(403).send({ error: "forbidden" });
  }
}

/** Ciclo di vita (start/stop/restart, pull, up/down) è operatività ordinaria. */
async function requireOperatorRole(
  request: FastifyRequest,
  reply: FastifyReply,
): Promise<void> {
  const role = request.currentUser?.role;
  if (role !== "admin" && role !== "operator") {
    await reply.code(403).send({ error: "forbidden" });
  }
}

function identityOf(request: FastifyRequest): Identity {
  const currentUser = request.currentUser!;
  return { userId: currentUser.id, username: currentUser.username, role: currentUser.role };
}

async function runDockerOperation(
  request: FastifyRequest,
  reply: FastifyReply,
  operation: Operation,
): Promise<unknown> {
  const response = await sendOperation(operation, identityOf(request));
  if (!response.ok) {
    return reply.code(400).send({ error: response.error ?? "operation failed" });
  }
  return response.result;
}

export const dockerRoutes: FastifyPluginAsyncZod = async (app) => {
  app.get("/api/docker", { preHandler: requireAuth }, async (request, reply) => {
    const result = await runDockerOperation(request, reply, {
      type: "docker.info",
      payload: {},
    });
    if (reply.sent) return;
    return DockerInfoResult.parse(result);
  });

  app.get(
    "/api/docker/containers",
    { preHandler: requireAuth },
    async (request, reply) => {
      const result = await runDockerOperation(request, reply, {
        type: "docker.container.list",
        payload: {},
      });
      if (reply.sent) return;
      return DockerContainerListResult.parse(result);
    },
  );

  app.post(
    "/api/docker/containers/action",
    {
      preHandler: [requireAuth, requireOperatorRole],
      schema: {
        body: z.object({ id: DockerName, action: DockerContainerAction }),
      },
    },
    async (request, reply) => {
      // la rimozione è distruttiva: solo admin, il resto anche operator
      if (request.body.action === "remove" && request.currentUser?.role !== "admin") {
        return reply.code(403).send({ error: "forbidden" });
      }
      await runDockerOperation(request, reply, {
        type: "docker.container.action",
        payload: request.body,
      });
      if (reply.sent) return;
      return { ok: true };
    },
  );

  app.get(
    "/api/docker/containers/logs",
    {
      preHandler: requireAuth,
      schema: {
        querystring: z.object({
          id: DockerName,
          tail: z.coerce.number().int().min(1).max(5000).default(200),
        }),
      },
    },
    async (request, reply) => {
      const result = await runDockerOperation(request, reply, {
        type: "docker.container.logs",
        payload: request.query,
      });
      if (reply.sent) return;
      return DockerContainerLogsResult.parse(result);
    },
  );

  app.get("/api/docker/images", { preHandler: requireAuth }, async (request, reply) => {
    const result = await runDockerOperation(request, reply, {
      type: "docker.image.list",
      payload: {},
    });
    if (reply.sent) return;
    return DockerImageListResult.parse(result);
  });

  app.get(
    "/api/docker/hub/search",
    {
      preHandler: requireAuth,
      schema: {
        querystring: z.object({ q: z.string().trim().min(1).max(128) }),
      },
    },
    async (request, reply) => {
      // Proxy verso il Docker Hub: il browser non può chiamarlo direttamente (CORS)
      // e così evitiamo anche di esporre l'endpoint esterno al client.
      const url = new URL("https://hub.docker.com/v2/search/repositories");
      url.searchParams.set("query", request.query.q);
      url.searchParams.set("page_size", "25");
      let response: Response;
      try {
        response = await fetch(url, { signal: AbortSignal.timeout(10_000) });
      } catch {
        return reply.code(502).send({ error: "Docker Hub non raggiungibile" });
      }
      if (!response.ok) {
        return reply
          .code(502)
          .send({ error: `Docker Hub ha risposto HTTP ${response.status}` });
      }
      const body = (await response.json().catch(() => null)) as {
        results?: Array<{
          repo_name?: string;
          short_description?: string;
          star_count?: number;
          pull_count?: number;
          is_official?: boolean;
        }>;
      } | null;
      const results = (body?.results ?? []).flatMap((item) =>
        item.repo_name
          ? [
              {
                name: item.repo_name,
                description: item.short_description ?? "",
                stars: item.star_count ?? 0,
                pulls: item.pull_count ?? 0,
                official: item.is_official ?? false,
              },
            ]
          : [],
      );
      return { results };
    },
  );

  app.get(
    "/api/docker/hub/tags",
    {
      preHandler: requireAuth,
      schema: {
        querystring: z.object({
          // repository come lo restituisce la ricerca: "nginx" (ufficiale) o "utente/repo"
          name: z
            .string()
            .trim()
            .min(1)
            .max(255)
            .regex(/^[a-zA-Z0-9][a-zA-Z0-9_.-]*(\/[a-zA-Z0-9][a-zA-Z0-9_.-]*)?$/),
          // filtro sul nome del tag: il Docker Hub lo applica lato suo, così
          // qualunque versione è raggiungibile anche oltre la prima pagina
          q: z.string().trim().max(128).optional(),
        }),
      },
    },
    async (request, reply) => {
      // Le immagini ufficiali vivono sotto il namespace implicito "library".
      const repo = request.query.name.includes("/")
        ? request.query.name
        : `library/${request.query.name}`;
      const url = new URL(
        `https://hub.docker.com/v2/repositories/${repo}/tags`,
      );
      url.searchParams.set("page_size", "50");
      if (request.query.q) {
        url.searchParams.set("name", request.query.q);
      }
      let response: Response;
      try {
        response = await fetch(url, { signal: AbortSignal.timeout(10_000) });
      } catch {
        return reply.code(502).send({ error: "Docker Hub non raggiungibile" });
      }
      if (!response.ok) {
        return reply
          .code(502)
          .send({ error: `Docker Hub ha risposto HTTP ${response.status}` });
      }
      const body = (await response.json().catch(() => null)) as {
        results?: Array<{ name?: string }>;
      } | null;
      // Esclude gli artefatti di firma (cosign) tipo "sha256-<digest>.sig":
      // non sono versioni scaricabili sensate per l'utente.
      const tags = (body?.results ?? []).flatMap((item) =>
        item.name && !item.name.startsWith("sha256-") ? [item.name] : [],
      );
      return { tags };
    },
  );

  app.post(
    "/api/docker/images/pull",
    {
      preHandler: [requireAuth, requireOperatorRole],
      schema: {
        body: z.object({ reference: DockerImageRef }),
      },
    },
    async (request, reply) => {
      const result = await runDockerOperation(request, reply, {
        type: "docker.image.pull",
        payload: request.body,
      });
      if (reply.sent) return;
      return DockerJobStartResult.parse(result);
    },
  );

  app.post(
    "/api/docker/images/remove",
    {
      preHandler: [requireAuth, requireAdminRole],
      schema: {
        body: z.object({ reference: DockerImageRef }),
      },
    },
    async (request, reply) => {
      await runDockerOperation(request, reply, {
        type: "docker.image.remove",
        payload: request.body,
      });
      if (reply.sent) return;
      return { ok: true };
    },
  );

  app.get("/api/docker/stats", { preHandler: requireAuth }, async (request, reply) => {
    const result = await runDockerOperation(request, reply, {
      type: "docker.stats",
      payload: {},
    });
    if (reply.sent) return;
    return DockerStatsResult.parse(result);
  });

  app.get("/api/docker/networks", { preHandler: requireAuth }, async (request, reply) => {
    const result = await runDockerOperation(request, reply, {
      type: "docker.network.list",
      payload: {},
    });
    if (reply.sent) return;
    return DockerNetworkListResult.parse(result);
  });

  app.post(
    "/api/docker/networks/create",
    {
      preHandler: [requireAuth, requireOperatorRole],
      schema: {
        body: z.object({ name: DockerName }),
      },
    },
    async (request, reply) => {
      await runDockerOperation(request, reply, {
        type: "docker.network.create",
        payload: request.body,
      });
      if (reply.sent) return;
      return { ok: true };
    },
  );

  app.post(
    "/api/docker/networks/remove",
    {
      preHandler: [requireAuth, requireAdminRole],
      schema: {
        body: z.object({ name: DockerName }),
      },
    },
    async (request, reply) => {
      await runDockerOperation(request, reply, {
        type: "docker.network.remove",
        payload: request.body,
      });
      if (reply.sent) return;
      return { ok: true };
    },
  );

  app.get("/api/docker/volumes", { preHandler: requireAuth }, async (request, reply) => {
    const result = await runDockerOperation(request, reply, {
      type: "docker.volume.list",
      payload: {},
    });
    if (reply.sent) return;
    return DockerVolumeListResult.parse(result);
  });

  app.post(
    "/api/docker/volumes/create",
    {
      preHandler: [requireAuth, requireOperatorRole],
      schema: {
        body: z.object({ name: DockerName }),
      },
    },
    async (request, reply) => {
      await runDockerOperation(request, reply, {
        type: "docker.volume.create",
        payload: request.body,
      });
      if (reply.sent) return;
      return { ok: true };
    },
  );

  app.post(
    "/api/docker/volumes/remove",
    {
      preHandler: [requireAuth, requireAdminRole],
      schema: {
        body: z.object({ name: DockerName }),
      },
    },
    async (request, reply) => {
      await runDockerOperation(request, reply, {
        type: "docker.volume.remove",
        payload: request.body,
      });
      if (reply.sent) return;
      return { ok: true };
    },
  );

  app.get("/api/docker/compose", { preHandler: requireAuth }, async (request, reply) => {
    const result = await runDockerOperation(request, reply, {
      type: "docker.compose.list",
      payload: {},
    });
    if (reply.sent) return;
    return ComposeListResult.parse(result);
  });

  app.get(
    "/api/docker/compose/file",
    {
      // un file compose contiene spesso password: niente viewer
      preHandler: [requireAuth, requireOperatorRole],
      schema: {
        querystring: z.object({ name: ComposeProjectName }),
      },
    },
    async (request, reply) => {
      const result = await runDockerOperation(request, reply, {
        type: "docker.compose.read",
        payload: request.query,
      });
      if (reply.sent) return;
      return ComposeReadResult.parse(result);
    },
  );

  app.post(
    "/api/docker/compose/file",
    {
      preHandler: [requireAuth, requireAdminRole],
      bodyLimit: MAX_COMPOSE_FILE_BYTES + 64 * 1024,
      schema: {
        body: z.object({
          name: ComposeProjectName,
          content: z.string().min(1).max(MAX_COMPOSE_FILE_BYTES),
        }),
      },
    },
    async (request, reply) => {
      await runDockerOperation(request, reply, {
        type: "docker.compose.write",
        payload: request.body,
      });
      if (reply.sent) return;
      return { ok: true };
    },
  );

  app.post(
    "/api/docker/compose/delete",
    {
      preHandler: [requireAuth, requireAdminRole],
      schema: {
        body: z.object({ name: ComposeProjectName }),
      },
    },
    async (request, reply) => {
      await runDockerOperation(request, reply, {
        type: "docker.compose.delete",
        payload: request.body,
      });
      if (reply.sent) return;
      return { ok: true };
    },
  );

  app.post(
    "/api/docker/compose/action",
    {
      preHandler: [requireAuth, requireOperatorRole],
      schema: {
        body: z.object({ name: ComposeProjectName, action: ComposeAction }),
      },
    },
    async (request, reply) => {
      const result = await runDockerOperation(request, reply, {
        type: "docker.compose.action",
        payload: request.body,
      });
      if (reply.sent) return;
      return DockerJobStartResult.parse(result);
    },
  );

  app.get(
    "/api/docker/job/:jobId",
    {
      preHandler: requireAuth,
      schema: {
        params: z.object({ jobId: PkgJobId }),
      },
    },
    async (request, reply) => {
      const result = await runDockerOperation(request, reply, {
        type: "docker.job",
        payload: { jobId: request.params.jobId },
      });
      if (reply.sent) return;
      return DockerJob.parse(result);
    },
  );
};
