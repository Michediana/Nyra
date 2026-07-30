import { notImplemented, runCommand, type AgentAdapter } from "./agent-adapter.js";
import { fsAdapterMethods } from "./fs-operations.js";
import { pkgAdapterMethods } from "../pkg/manager.js";
import { dbAdapterMethods } from "../db-instances.js";
import { dockerAdapterMethods } from "../docker.js";
import { siteAdapterMethods } from "../sites.js";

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

  // Su Windows pkgAdapterMethods usa il gestore simulato (nessun apt):
  // utile in sviluppo, mai operazioni reali sul sistema.
  ...fsAdapterMethods,
  ...pkgAdapterMethods,
  ...dbAdapterMethods,
  // il CLI docker è identico su ogni piattaforma: metodi condivisi
  ...dockerAdapterMethods,
  // su Windows non c'è una directory vhost nginx: la lista risulta
  // "supported: false" e le mutazioni vengono rifiutate dal modulo stesso
  ...siteAdapterMethods,
};
