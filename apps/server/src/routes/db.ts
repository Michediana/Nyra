import type { FastifyPluginAsyncZod } from "fastify-type-provider-zod";
import { DbInstancesResult, type Identity } from "@nyra/protocol";
import { sendOperation } from "../agent-client.js";
import { requireAuth } from "../auth/current-user.js";

export const dbRoutes: FastifyPluginAsyncZod = async (app) => {
  app.get("/api/db/instances", { preHandler: requireAuth }, async (request, reply) => {
    const currentUser = request.currentUser!;
    const identity: Identity = {
      userId: currentUser.id,
      username: currentUser.username,
      role: currentUser.role,
    };
    const response = await sendOperation({ type: "db.instances", payload: {} }, identity);
    if (!response.ok) {
      return reply.code(400).send({ error: response.error ?? "operation failed" });
    }
    return DbInstancesResult.parse(response.result);
  });
};
