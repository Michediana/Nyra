import { randomBytes, createHash } from "node:crypto";
import { generateSecret, generateURI, verify } from "otplib";

const ISSUER = "Nyra";
const RECOVERY_CODE_COUNT = 8;

export function generateTotpSecret(): string {
  return generateSecret();
}

export function buildOtpauthUri(username: string, secret: string): string {
  return generateURI({ issuer: ISSUER, label: username, secret });
}

export async function verifyTotpCode(secret: string, code: string): Promise<boolean> {
  // otplib si aspetta un token numerico a 6 cifre e lancia per qualunque altro
  // formato (es. un recovery code) invece di ritornare invalid: filtriamo prima.
  if (!/^\d{6}$/.test(code)) {
    return false;
  }
  const result = await verify({ secret, token: code });
  return result.valid;
}

export function hashRecoveryCode(code: string): string {
  return createHash("sha256").update(code).digest("hex");
}

export function generateRecoveryCodes(): { plain: string[]; hashes: string[] } {
  const plain = Array.from({ length: RECOVERY_CODE_COUNT }, () => {
    const raw = randomBytes(5).toString("hex"); // 10 caratteri hex
    return `${raw.slice(0, 5)}-${raw.slice(5, 10)}`;
  });
  return { plain, hashes: plain.map(hashRecoveryCode) };
}
