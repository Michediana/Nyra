import type { FastifyReply, FastifyRequest } from "fastify";
import type { FastifyPluginAsyncZod } from "fastify-type-provider-zod";
import { z } from "zod";
import {
  APP_CATALOG,
  AppId,
  PkgAction,
  PkgApplyResult,
  PkgJob,
  PkgJobId,
  PkgStatusResult,
  type Identity,
  type Operation,
} from "@nyra/protocol";
import { sendOperation } from "../agent-client.js";
import { requireAuth } from "../auth/current-user.js";

/** Installare, aggiornare o rimuovere pacchetti cambia il sistema in modo
 * profondo: è riservato agli admin. */
async function requireAdminRole(request: FastifyRequest, reply: FastifyReply): Promise<void> {
  if (request.currentUser?.role !== "admin") {
    await reply.code(403).send({ error: "forbidden" });
  }
}

/** Riavviare un servizio è operatività ordinaria: admin e operator. */
async function requireServiceRole(request: FastifyRequest, reply: FastifyReply): Promise<void> {
  const role = request.currentUser?.role;
  if (role !== "admin" && role !== "operator") {
    await reply.code(403).send({ error: "forbidden" });
  }
}

function identityOf(request: FastifyRequest): Identity {
  const currentUser = request.currentUser!;
  return { userId: currentUser.id, username: currentUser.username, role: currentUser.role };
}

async function runPkgOperation(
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

export const appsRoutes: FastifyPluginAsyncZod = async (app) => {
  app.get(
    "/api/apps",
    { preHandler: requireAuth },
    async (request, reply) => {
      const result = await runPkgOperation(request, reply, {
        type: "pkg.status",
        payload: {},
      });
      if (reply.sent) return;
      const status = PkgStatusResult.parse(result);
      return { catalog: APP_CATALOG, ...status };
    },
  );

  app.post(
    "/api/apps/apply",
    {
      preHandler: [requireAuth, requireAdminRole],
      schema: {
        body: z.object({ appId: AppId, action: PkgAction }),
      },
    },
    async (request, reply) => {
      const result = await runPkgOperation(request, reply, {
        type: "pkg.apply",
        payload: request.body,
      });
      if (reply.sent) return;
      return PkgApplyResult.parse(result);
    },
  );

  app.get(
    "/api/apps/job/:jobId",
    {
      preHandler: requireAuth,
      schema: {
        params: z.object({ jobId: PkgJobId }),
      },
    },
    async (request, reply) => {
      const result = await runPkgOperation(request, reply, {
        type: "pkg.job",
        payload: { jobId: request.params.jobId },
      });
      if (reply.sent) return;
      return PkgJob.parse(result);
    },
  );

  app.post(
    "/api/apps/service-restart",
    {
      preHandler: [requireAuth, requireServiceRole],
      schema: {
        body: z.object({ appId: AppId }),
      },
    },
    async (request, reply) => {
      // Il client indica solo l'app di catalogo: come si riavvia il servizio
      // (systemctl o brew services) lo decide il gestore nell'agent.
      await runPkgOperation(request, reply, {
        type: "pkg.service.restart",
        payload: { appId: request.body.appId },
      });
      if (reply.sent) return;
      return { ok: true };
    },
  );
};
