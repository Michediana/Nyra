import { eq } from "drizzle-orm";
import { db } from "../db/client.js";
import { users } from "../db/schema.js";

const MAX_ATTEMPTS = 5;
const LOCKOUT_MS = 5 * 60 * 1000;

export function isLocked(user: { lockedUntil: Date | null }): boolean {
  return user.lockedUntil !== null && user.lockedUntil.getTime() > Date.now();
}

export async function recordFailedLogin(userId: string, currentAttempts: number): Promise<void> {
  const attempts = currentAttempts + 1;
  if (attempts >= MAX_ATTEMPTS) {
    await db
      .update(users)
      .set({ failedLoginAttempts: 0, lockedUntil: new Date(Date.now() + LOCKOUT_MS) })
      .where(eq(users.id, userId));
    return;
  }
  await db.update(users).set({ failedLoginAttempts: attempts }).where(eq(users.id, userId));
}

export async function resetLoginAttempts(userId: string): Promise<void> {
  await db
    .update(users)
    .set({ failedLoginAttempts: 0, lockedUntil: null })
    .where(eq(users.id, userId));
}
