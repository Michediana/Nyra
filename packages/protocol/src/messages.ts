import { z } from "zod";
import { Operation } from "./operations.js";

export const Role = z.enum(["admin", "operator", "viewer"]);
export type Role = z.infer<typeof Role>;

export const Identity = z.object({
  userId: z.string(),
  username: z.string(),
  role: Role,
});

export type Identity = z.infer<typeof Identity>;

export const AgentRequest = z.object({
  id: z.string(),
  identity: Identity,
  operation: Operation,
});

export type AgentRequest = z.infer<typeof AgentRequest>;

export const AgentResponse = z.object({
  id: z.string(),
  ok: z.boolean(),
  result: z.unknown().optional(),
  error: z.string().optional(),
});

export type AgentResponse = z.infer<typeof AgentResponse>;

export const AgentStreamChunk = z.object({
  id: z.string(),
  chunk: z.string(),
  done: z.boolean(),
});

export type AgentStreamChunk = z.infer<typeof AgentStreamChunk>;
