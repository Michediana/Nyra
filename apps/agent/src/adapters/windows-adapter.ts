import { notImplemented, runCommand, type AgentAdapter } from "./agent-adapter.js";
import { fsAdapterMethods } from "./fs-operations.js";

export const windowsAdapter: AgentAdapter = {
  platform: "windows",

  restartService(operation) {
    // Il nome del servizio è già validato dallo schema Operation
    // (^[a-zA-Z0-9][a-zA-Z0-9_.@-]*$): niente spazi, quote o metacaratteri,
    // quindi non può rompere la command line ricostruita da -Command.
    return runCommand("powershell.exe", [
      "-NoProfile",
      "-NonInteractive",
      "-Command",
      "Restart-Service",
      "-Name",
      operation.payload.service,
      "-ErrorAction",
      "Stop",
    ]);
  },

  async createUser() {
    return notImplemented("user.create", this.platform);
  },

  async addFirewallRule() {
    return notImplemented("firewall.rule.add", this.platform);
  },

  ...fsAdapterMethods,
};
