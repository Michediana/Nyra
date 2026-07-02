import type { FastifyRequest } from "fastify";
import "./types.js";

export async function startSession(request: FastifyRequest, userId: string): Promise<void> {
  const rawUserAgent = request.headers["user-agent"];
  await request.session.regenerate();
  request.session.userId = userId;
  request.session.ip = request.ip;
  request.session.userAgent = Array.isArray(rawUserAgent) ? rawUserAgent[0] : rawUserAgent;
  await request.session.save();
}
