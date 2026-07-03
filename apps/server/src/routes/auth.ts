import { eq } from "drizzle-orm";
import type { FastifyPluginAsyncZod } from "fastify-type-provider-zod";
import QRCode from "qrcode";
import { z } from "zod";
import { requireAuth } from "../auth/current-user.js";
import { isLocked, recordFailedLogin, resetLoginAttempts } from "../auth/lockout.js";
import { hashPassword, verifyPassword } from "../auth/password.js";
import { startSession } from "../auth/start-session.js";
import {
  buildOtpauthUri,
  generateRecoveryCodes,
  generateTotpSecret,
  hashRecoveryCode,
  verifyTotpCode,
} from "../auth/totp.js";
import { db } from "../db/client.js";
import { recoveryCodes, users } from "../db/schema.js";

async function consumeRecoveryCode(userId: string, code: string): Promise<boolean> {
  const hash = hashRecoveryCode(code);
  const row = await db.query.recoveryCodes.findFirst({
    where: (rc, { and, eq: eqOp, isNull }) =>
      and(eqOp(rc.userId, userId), eqOp(rc.codeHash, hash), isNull(rc.usedAt)),
  });
  if (!row) {
    return false;
  }
  await db.update(recoveryCodes).set({ usedAt: new Date() }).where(eq(recoveryCodes.id, row.id));
  return true;
}

export const authRoutes: FastifyPluginAsyncZod = async (app) => {
  app.post(
    "/api/auth/login",
    {
      config: { rateLimit: { max: 10, timeWindow: "1 minute" } },
      schema: {
        body: z.object({
          username: z.string(),
          password: z.string(),
          totpCode: z.string().optional(),
        }),
      },
    },
    async (request, reply) => {
      const { username, password, totpCode } = request.body;
      const user = await db.query.users.findFirst({ where: eq(users.username, username) });
      if (!user) {
        return reply.code(401).send({ error: "invalid credentials" });
      }

      if (isLocked(user)) {
        return reply.code(423).send({ error: "account locked, try again later" });
      }

      const validPassword = await verifyPassword(user.passwordHash, password);
      if (!validPassword) {
        await recordFailedLogin(user.id, user.failedLoginAttempts);
        return reply.code(401).send({ error: "invalid credentials" });
      }

      if (user.totpEnabled) {
        const validTotp = totpCode ? await verifyTotpCode(user.totpSecret!, totpCode) : false;
        const validRecovery =
          !validTotp && totpCode ? await consumeRecoveryCode(user.id, totpCode) : false;

        if (!validTotp && !validRecovery) {
          if (totpCode) {
            await recordFailedLogin(user.id, user.failedLoginAttempts);
          }
          return reply.code(401).send({ error: "totp code required", totpRequired: true });
        }
      }

      await resetLoginAttempts(user.id);
      await startSession(request, user.id);

      return { id: user.id, username: user.username, role: user.role };
    },
  );

  app.post("/api/auth/logout", async (request, reply) => {
    await request.session.destroy();
    return reply.send({ ok: true });
  });

  app.get("/api/auth/me", { preHandler: requireAuth }, async (request) => {
    const currentUser = request.currentUser!;
    const user = await db.query.users.findFirst({ where: eq(users.id, currentUser.id) });
    return {
      id: currentUser.id,
      username: currentUser.username,
      role: currentUser.role,
      totpEnabled: user?.totpEnabled ?? false,
    };
  });

  app.post("/api/auth/totp/setup", { preHandler: requireAuth }, async (request, reply) => {
    const currentUser = request.currentUser!;
    const user = await db.query.users.findFirst({ where: eq(users.id, currentUser.id) });
    if (user?.totpEnabled) {
      return reply.code(409).send({ error: "totp already enabled, disable it first" });
    }

    const secret = generateTotpSecret();
    await db.update(users).set({ totpSecret: secret }).where(eq(users.id, currentUser.id));

    const otpauthUri = buildOtpauthUri(currentUser.username, secret);
    const qrCodeDataUrl = await QRCode.toDataURL(otpauthUri);
    return { secret, otpauthUri, qrCodeDataUrl };
  });

  app.post(
    "/api/auth/totp/enable",
    {
      preHandler: requireAuth,
      schema: { body: z.object({ code: z.string() }) },
    },
    async (request, reply) => {
      const currentUser = request.currentUser!;
      const user = await db.query.users.findFirst({ where: eq(users.id, currentUser.id) });
      if (!user?.totpSecret) {
        return reply.code(400).send({ error: "totp setup not started" });
      }

      const valid = await verifyTotpCode(user.totpSecret, request.body.code);
      if (!valid) {
        return reply.code(401).send({ error: "invalid code" });
      }

      await db.update(users).set({ totpEnabled: true }).where(eq(users.id, user.id));

      const { plain, hashes } = generateRecoveryCodes();
      await db
        .insert(recoveryCodes)
        .values(hashes.map((codeHash) => ({ userId: user.id, codeHash })));

      return { recoveryCodes: plain };
    },
  );

  app.post(
    "/api/auth/totp/disable",
    {
      preHandler: requireAuth,
      schema: { body: z.object({ password: z.string() }) },
    },
    async (request, reply) => {
      const currentUser = request.currentUser!;
      const user = await db.query.users.findFirst({ where: eq(users.id, currentUser.id) });
      if (!user || !(await verifyPassword(user.passwordHash, request.body.password))) {
        return reply.code(401).send({ error: "invalid password" });
      }

      await db
        .update(users)
        .set({ totpSecret: null, totpEnabled: false })
        .where(eq(users.id, user.id));
      await db.delete(recoveryCodes).where(eq(recoveryCodes.userId, user.id));

      return { ok: true };
    },
  );
};
