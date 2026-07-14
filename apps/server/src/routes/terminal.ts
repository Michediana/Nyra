import os from "node:os";
import { spawn, type IPty } from "node-pty";
import type { FastifyPluginAsyncZod } from "fastify-type-provider-zod";
import { z } from "zod";

/** Messaggi che il client può inviare sul WebSocket del terminale. */
const ClientMessage = z.union([
  z.object({ type: z.literal("input"), data: z.string() }),
  z.object({
    type: z.literal("resize"),
    cols: z.number().int().min(1).max(500),
    rows: z.number().int().min(1).max(300),
  }),
]);

function defaultShell(): string {
  if (os.platform() === "win32") {
    return process.env.COMSPEC ?? "powershell.exe";
  }
  return process.env.SHELL ?? "/bin/bash";
}

export const terminalRoutes: FastifyPluginAsyncZod = async (app) => {
  app.get("/api/terminal/ws", { websocket: true }, (socket, request) => {
    /* La shell gira con l'utenza (non privilegiata) del server, ma resta
     * un accesso arbitrario al sistema: riservata agli admin. */
    if (request.currentUser?.role !== "admin") {
      socket.close(4403, "forbidden");
      return;
    }

    const shell = defaultShell();
    let term: IPty;
    try {
      term = spawn(shell, os.platform() === "win32" ? [] : ["-l"], {
        name: "xterm-256color",
        cols: 80,
        rows: 24,
        cwd: os.homedir(),
        env: { ...process.env, TERM: "xterm-256color" } as Record<string, string>,
      });
    } catch (error) {
      request.log.error({ err: error }, "impossibile avviare la shell del terminale");
      socket.close(1011, "shell spawn failed");
      return;
    }

    request.log.info(
      { username: request.currentUser.username, shell, pid: term.pid },
      "sessione terminale aperta",
    );

    const onData = term.onData((data) => {
      if (socket.readyState === socket.OPEN) {
        socket.send(data);
      }
    });

    const onExit = term.onExit(({ exitCode }) => {
      if (socket.readyState === socket.OPEN) {
        socket.close(1000, `exit ${exitCode}`);
      }
    });

    socket.on("message", (raw: Buffer) => {
      let parsed: z.infer<typeof ClientMessage>;
      try {
        parsed = ClientMessage.parse(JSON.parse(raw.toString("utf8")));
      } catch {
        return;
      }
      if (parsed.type === "input") {
        term.write(parsed.data);
      } else {
        term.resize(parsed.cols, parsed.rows);
      }
    });

    socket.on("close", () => {
      onData.dispose();
      onExit.dispose();
      try {
        term.kill();
      } catch {
        /* già terminato */
      }
    });
  });
};
