import type { FastifyReply, FastifyRequest } from "fastify";
import { eq } from "drizzle-orm";
import { db } from "../db/client.js";
import { users } from "../db/schema.js";
import "./types.js";

export async function loadCurrentUser(request: FastifyRequest): Promise<void> {
  const userId = request.session.userId;
  if (!userId) {
    return;
  }

  const user = await db.query.users.findFirst({ where: eq(users.id, userId) });
  if (user) {
    request.currentUser = { id: user.id, username: user.username, role: user.role };
  }
}

export async function requireAuth(request: FastifyRequest, reply: FastifyReply): Promise<void> {
  if (!request.currentUser) {
    await reply.code(401).send({ error: "unauthorized" });
  }
}
