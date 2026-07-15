import type { FastifyReply, FastifyRequest } from "fastify";
import type { FastifyPluginAsyncZod } from "fastify-type-provider-zod";
import { z } from "zod";
import {
  PkgJobId,
  SiteDomain,
  SiteJob,
  SiteJobStartResult,
  SiteLetsencryptEmail,
  SiteListResult,
  SiteMutateResult,
  SiteSettings,
  type Identity,
  type Operation,
} from "@nyra/protocol";
import { sendOperation } from "../agent-client.js";
import { requireAuth } from "../auth/current-user.js";

/** Creare, modificare o eliminare vhost cambia la configurazione di nginx:
 * riservato agli admin. */
async function requireAdminRole(request: FastifyRequest, reply: FastifyReply): Promise<void> {
  if (request.currentUser?.role !== "admin") {
    await reply.code(403).send({ error: "forbidden" });
  }
}

/** Abilitare/disabilitare un sito esistente è operatività ordinaria. */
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

async function runSiteOperation(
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

export const sitesRoutes: FastifyPluginAsyncZod = async (app) => {
  app.get("/api/sites", { preHandler: requireAuth }, async (request, reply) => {
    const result = await runSiteOperation(request, reply, {
      type: "site.list",
      payload: {},
    });
    if (reply.sent) return;
    return SiteListResult.parse(result);
  });

  app.post(
    "/api/sites/create",
    {
      preHandler: [requireAuth, requireAdminRole],
      schema: { body: SiteSettings },
    },
    async (request, reply) => {
      const result = await runSiteOperation(request, reply, {
        type: "site.create",
        payload: request.body,
      });
      if (reply.sent) return;
      return SiteMutateResult.parse(result);
    },
  );

  app.post(
    "/api/sites/update",
    {
      preHandler: [requireAuth, requireAdminRole],
      schema: { body: SiteSettings },
    },
    async (request, reply) => {
      const result = await runSiteOperation(request, reply, {
        type: "site.update",
        payload: request.body,
      });
      if (reply.sent) return;
      return SiteMutateResult.parse(result);
    },
  );

  app.post(
    "/api/sites/toggle",
    {
      preHandler: [requireAuth, requireOperatorRole],
      schema: {
        body: z.object({ domain: SiteDomain, enabled: z.boolean() }),
      },
    },
    async (request, reply) => {
      const result = await runSiteOperation(request, reply, {
        type: "site.toggle",
        payload: request.body,
      });
      if (reply.sent) return;
      return SiteMutateResult.parse(result);
    },
  );

  app.post(
    "/api/sites/ssl-issue",
    {
      preHandler: [requireAuth, requireAdminRole],
      schema: {
        body: z.object({
          domain: SiteDomain,
          email: SiteLetsencryptEmail.nullable().default(null),
        }),
      },
    },
    async (request, reply) => {
      const result = await runSiteOperation(request, reply, {
        type: "site.ssl.issue",
        payload: request.body,
      });
      if (reply.sent) return;
      return SiteJobStartResult.parse(result);
    },
  );

  app.get(
    "/api/sites/job/:jobId",
    {
      preHandler: requireAuth,
      schema: {
        params: z.object({ jobId: PkgJobId }),
      },
    },
    async (request, reply) => {
      const result = await runSiteOperation(request, reply, {
        type: "site.job",
        payload: { jobId: request.params.jobId },
      });
      if (reply.sent) return;
      return SiteJob.parse(result);
    },
  );

  app.post(
    "/api/sites/delete",
    {
      preHandler: [requireAuth, requireAdminRole],
      schema: {
        body: z.object({ domain: SiteDomain }),
      },
    },
    async (request, reply) => {
      const result = await runSiteOperation(request, reply, {
        type: "site.delete",
        payload: request.body,
      });
      if (reply.sent) return;
      return SiteMutateResult.parse(result);
    },
  );
};
