import type { Role } from "@nyra/protocol";

declare module "fastify" {
  interface Session {
    userId?: string;
    ip?: string;
    userAgent?: string;
  }

  interface FastifyRequest {
    currentUser?: {
      id: string;
      username: string;
      role: Role;
    };
  }
}

export {};
