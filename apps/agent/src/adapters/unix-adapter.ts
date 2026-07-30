import { notImplemented, runCommand, type AgentAdapter } from "./agent-adapter.js";
import { fsAdapterMethods } from "./fs-operations.js";
import { pkgAdapterMethods } from "../pkg/manager.js";
import { dbAdapterMethods } from "../db-instances.js";
import { dockerAdapterMethods } from "../docker.js";
import { siteAdapterMethods } from "../sites.js";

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
  ...pkgAdapterMethods,
  ...dbAdapterMethods,
  // il CLI docker è identico su ogni piattaforma: metodi condivisi
  ...dockerAdapterMethods,
  ...siteAdapterMethods,
};
