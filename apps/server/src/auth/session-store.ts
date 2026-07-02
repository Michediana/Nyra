import type { Session } from "fastify";
import { eq } from "drizzle-orm";
import { db } from "../db/client.js";
import { sessions } from "../db/schema.js";
import "./types.js";

const DEFAULT_MAX_AGE_MS = 1000 * 60 * 60 * 24 * 7; // 7 giorni

type Callback = (err?: unknown) => void;
type CallbackSession = (err: unknown, result?: Session | null) => void;

export class DrizzleSessionStore {
  set(sessionId: string, session: Session, callback: Callback): void {
    // Nessun utente ancora associato (es. sessione pre-login): non c'è nulla di
    // significativo da persistere, e la tabella richiede comunque uno userId valido.
    if (!session.userId) {
      callback();
      return;
    }

    const expiresAt = session.cookie.expires
      ? session.cookie.expires.getTime()
      : Date.now() + (session.cookie.maxAge ?? DEFAULT_MAX_AGE_MS);

    db.insert(sessions)
      .values({
        id: sessionId,
        userId: session.userId,
        data: JSON.stringify(session),
        ip: session.ip,
        userAgent: session.userAgent,
        createdAt: new Date(),
        expiresAt: new Date(expiresAt),
      })
      .onConflictDoUpdate({
        target: sessions.id,
        set: {
          userId: session.userId,
          data: JSON.stringify(session),
          ip: session.ip,
          userAgent: session.userAgent,
          expiresAt: new Date(expiresAt),
        },
      })
      .then(
        () => callback(),
        (err: unknown) => callback(err),
      );
  }

  get(sessionId: string, callback: CallbackSession): void {
    db.select()
      .from(sessions)
      .where(eq(sessions.id, sessionId))
      .then(
        (rows) => {
          const row = rows[0];
          if (!row || row.expiresAt.getTime() < Date.now()) {
            callback(null, null);
            return;
          }
          callback(null, JSON.parse(row.data) as Session);
        },
        (err: unknown) => callback(err),
      );
  }

  destroy(sessionId: string, callback: Callback): void {
    db.delete(sessions)
      .where(eq(sessions.id, sessionId))
      .then(
        () => callback(),
        (err: unknown) => callback(err),
      );
  }
}
