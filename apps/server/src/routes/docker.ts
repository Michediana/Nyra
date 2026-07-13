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
      preHandler: requireAuth,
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
