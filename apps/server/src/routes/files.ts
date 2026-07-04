import type { FastifyReply, FastifyRequest } from "fastify";
import type { FastifyPluginAsyncZod } from "fastify-type-provider-zod";
import { z } from "zod";
import {
  FsListResult,
  FsName,
  FsPath,
  FsReadResult,
  type Identity,
  type Operation,
} from "@nyra/protocol";
import { sendOperation } from "../agent-client.js";
import { requireAuth } from "../auth/current-user.js";

/** I viewer possono solo esplorare e scaricare; ogni modifica al filesystem
 * richiede admin o operator. */
async function requireWriteRole(request: FastifyRequest, reply: FastifyReply): Promise<void> {
  const role = request.currentUser?.role;
  if (role !== "admin" && role !== "operator") {
    await reply.code(403).send({ error: "forbidden" });
  }
}

function identityOf(request: FastifyRequest): Identity {
  const currentUser = request.currentUser!;
  return { userId: currentUser.id, username: currentUser.username, role: currentUser.role };
}

async function runFsOperation(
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

export const filesRoutes: FastifyPluginAsyncZod = async (app) => {
  app.get(
    "/api/files/list",
    {
      preHandler: requireAuth,
      schema: {
        querystring: z.object({ path: FsPath }),
      },
    },
    async (request, reply) => {
      const result = await runFsOperation(request, reply, {
        type: "fs.list",
        payload: { path: request.query.path },
      });
      if (reply.sent) return;
      return FsListResult.parse(result);
    },
  );

  app.post(
    "/api/files/mkdir",
    {
      preHandler: [requireAuth, requireWriteRole],
      schema: {
        body: z.object({ path: FsPath, name: FsName }),
      },
    },
    async (request, reply) => {
      await runFsOperation(request, reply, {
        type: "fs.mkdir",
        payload: request.body,
      });
      if (reply.sent) return;
      return { ok: true };
    },
  );

  app.post(
    "/api/files/rename",
    {
      preHandler: [requireAuth, requireWriteRole],
      schema: {
        body: z.object({ path: FsPath, newName: FsName }),
      },
    },
    async (request, reply) => {
      await runFsOperation(request, reply, {
        type: "fs.rename",
        payload: request.body,
      });
      if (reply.sent) return;
      return { ok: true };
    },
  );

  app.post(
    "/api/files/delete",
    {
      preHandler: [requireAuth, requireWriteRole],
      schema: {
        body: z.object({ path: FsPath }),
      },
    },
    async (request, reply) => {
      await runFsOperation(request, reply, {
        type: "fs.delete",
        payload: request.body,
      });
      if (reply.sent) return;
      return { ok: true };
    },
  );

  app.post(
    "/api/files/copy",
    {
      preHandler: [requireAuth, requireWriteRole],
      schema: {
        body: z.object({ source: FsPath, destinationDir: FsPath }),
      },
    },
    async (request, reply) => {
      await runFsOperation(request, reply, {
        type: "fs.copy",
        payload: request.body,
      });
      if (reply.sent) return;
      return { ok: true };
    },
  );

  app.post(
    "/api/files/move",
    {
      preHandler: [requireAuth, requireWriteRole],
      schema: {
        body: z.object({ source: FsPath, destinationDir: FsPath }),
      },
    },
    async (request, reply) => {
      await runFsOperation(request, reply, {
        type: "fs.move",
        payload: request.body,
      });
      if (reply.sent) return;
      return { ok: true };
    },
  );

  app.get(
    "/api/files/download",
    {
      preHandler: requireAuth,
      schema: {
        querystring: z.object({ path: FsPath }),
      },
    },
    async (request, reply) => {
      const result = await runFsOperation(request, reply, {
        type: "fs.read",
        payload: { path: request.query.path },
      });
      if (reply.sent) return;
      const { name, contentBase64 } = FsReadResult.parse(result);
      const content = Buffer.from(contentBase64, "base64");
      return reply
        .header("content-type", "application/octet-stream")
        .header(
          "content-disposition",
          `attachment; filename*=UTF-8''${encodeURIComponent(name)}`,
        )
        .send(content);
    },
  );

  app.post(
    "/api/files/upload",
    {
      preHandler: [requireAuth, requireWriteRole],
      // il default di Fastify è 1 MiB: qui il body contiene fino a
      // MAX_FS_FILE_BYTES di contenuto in base64 (~6,7 MiB) più l'involucro JSON
      bodyLimit: 8 * 1024 * 1024,
      schema: {
        body: z.object({
          path: FsPath,
          name: FsName,
          contentBase64: z.string(),
        }),
      },
    },
    async (request, reply) => {
      await runFsOperation(request, reply, {
        type: "fs.write",
        payload: request.body,
      });
      if (reply.sent) return;
      return { ok: true };
    },
  );
};
