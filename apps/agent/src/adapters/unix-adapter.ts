import { notImplemented, runCommand, type AgentAdapter } from "./agent-adapter.js";
import { fsAdapterMethods } from "./fs-operations.js";

export const unixAdapter: AgentAdapter = {
  platform: "unix (systemd)",

  restartService(operation) {
    return runCommand("systemctl", ["restart", operation.payload.service]);
  },

  async createUser() {
    return notImplemented("user.create", this.platform);
  },

  async addFirewallRule() {
    return notImplemented("firewall.rule.add", this.platform);
  },

  ...fsAdapterMethods,
};
