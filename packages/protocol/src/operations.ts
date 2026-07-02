import { z } from "zod";

const ServiceRestartOperation = z.object({
  type: z.literal("service.restart"),
  payload: z.object({
    service: z.string().regex(/^[a-zA-Z0-9][a-zA-Z0-9_.@-]*$/),
  }),
});

const UserCreateOperation = z.object({
  type: z.literal("user.create"),
  payload: z.object({
    username: z.string().regex(/^[a-z_][a-z0-9_-]{0,31}$/),
    shell: z.string().optional(),
  }),
});

const FirewallRuleAddOperation = z.object({
  type: z.literal("firewall.rule.add"),
  payload: z.object({
    port: z.number().int().min(1).max(65535),
    protocol: z.enum(["tcp", "udp"]),
    action: z.enum(["allow", "deny"]),
  }),
});

export const Operation = z.discriminatedUnion("type", [
  ServiceRestartOperation,
  UserCreateOperation,
  FirewallRuleAddOperation,
]);

export type Operation = z.infer<typeof Operation>;
export type ServiceRestartOperation = z.infer<typeof ServiceRestartOperation>;
export type UserCreateOperation = z.infer<typeof UserCreateOperation>;
export type FirewallRuleAddOperation = z.infer<typeof FirewallRuleAddOperation>;
