import { randomUUID } from "node:crypto";
import { count } from "drizzle-orm";
import type { FastifyPluginAsyncZod } from "fastify-type-provider-zod";
import { z } from "zod";
import { hashPassword } from "../auth/password.js";
import { startSession } from "../auth/start-session.js";
import { db } from "../db/client.js";
import { users } from "../db/schema.js";

async function usersCount(): Promise<number> {
  const [row] = await db.select({ value: count() }).from(users);
  return row?.value ?? 0;
}

export const setupRoutes: FastifyPluginAsyncZod = async (app) => {
  app.get("/api/setup/status", async () => {
    return { needsSetup: (await usersCount()) === 0 };
  });

  app.post(
    "/api/setup",
    {
      schema: {
        body: z.object({
          username: z
            .string()
            .min(3)
            .max(32)
            .regex(/^[a-z0-9_-]+$/i),
          password: z.string().min(8),
        }),
      },
    },
    async (request, reply) => {
      if ((await usersCount()) !== 0) {
        return reply.code(403).send({ error: "setup already completed" });
      }

      const { username, password } = request.body;
      const id = randomUUID();
      await db.insert(users).values({
        id,
        username,
        passwordHash: await hashPassword(password),
        role: "admin",
        createdAt: new Date(),
      });

      await startSession(request, id);

      return { id, username, role: "admin" as const };
    },
  );
};
