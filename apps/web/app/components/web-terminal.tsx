import * as React from "react";
import "@xterm/xterm/css/xterm.css";

type TerminalStatus = "connecting" | "connected" | "closed" | "error";

const statusLabels: Record<TerminalStatus, string> = {
  connecting: "Connessione…",
  connected: "Connesso",
  closed: "Sessione terminata",
  error: "Errore di connessione",
};

const statusColors: Record<TerminalStatus, string> = {
  connecting: "bg-yellow-500",
  connected: "bg-emerald-500",
  closed: "bg-zinc-500",
  error: "bg-red-500",
};

/** Con un dominio la shell si apre nella cartella del sito, con il suo utente. */
export function WebTerminal({ domain }: { domain?: string }) {
  const containerRef = React.useRef<HTMLDivElement>(null);
  const [status, setStatus] = React.useState<TerminalStatus>("connecting");
  /* Incrementato per riaprire una nuova sessione dopo la chiusura. */
  const [sessionKey, setSessionKey] = React.useState(0);

  React.useEffect(() => {
    const container = containerRef.current;
    if (!container) return;

    let disposed = false;
    let cleanup = () => {};

    // caricato solo quando serve: pesa sul bundle
    void (async () => {
      const [{ Terminal }, { FitAddon }] = await Promise.all([
        import("@xterm/xterm"),
        import("@xterm/addon-fit"),
      ]);
      if (disposed) return;

      const term = new Terminal({
        cursorBlink: true,
        fontSize: 13,
        fontFamily:
          "ui-monospace, SFMono-Regular, Menlo, Consolas, 'Liberation Mono', monospace",
        theme: {
          background: "#080e24",
        },
      });
      const fit = new FitAddon();
      term.loadAddon(fit);
      term.open(container);
      fit.fit();

      const protocol = window.location.protocol === "https:" ? "wss" : "ws";
      const socket = new WebSocket(
        `${protocol}://${window.location.host}/api/terminal/ws${domain ? `?domain=${encodeURIComponent(domain)}` : ""}`,
      );
      socket.binaryType = "arraybuffer";

      const sendResize = () => {
        if (socket.readyState === WebSocket.OPEN) {
          socket.send(JSON.stringify({ type: "resize", cols: term.cols, rows: term.rows }));
        }
      };

      socket.onopen = () => {
        setStatus("connected");
        sendResize();
        term.focus();
      };
      socket.onmessage = (event) => {
        term.write(
          typeof event.data === "string" ? event.data : new Uint8Array(event.data as ArrayBuffer),
        );
      };
      socket.onclose = () => {
        setStatus((current) => (current === "error" ? current : "closed"));
        term.write("\r\n\x1b[90m— sessione terminata —\x1b[0m\r\n");
      };
      socket.onerror = () => {
        setStatus("error");
      };

      const inputSub = term.onData((data) => {
        if (socket.readyState === WebSocket.OPEN) {
          socket.send(JSON.stringify({ type: "input", data }));
        }
      });

      const observer = new ResizeObserver(() => {
        if (container.clientWidth === 0) return; // in una scheda nascosta
        fit.fit();
        sendResize();
      });
      observer.observe(container);

      cleanup = () => {
        observer.disconnect();
        inputSub.dispose();
        socket.close();
        term.dispose();
      };
    })();

    return () => {
      disposed = true;
      cleanup();
    };
  }, [sessionKey, domain]);

  return (
    <div className="flex h-full min-h-0 flex-col overflow-hidden rounded-lg border bg-[#080e24]">
      <div className="flex h-9 shrink-0 items-center gap-2 border-b border-white/10 px-3">
        <span className={`size-2 rounded-full ${statusColors[status]}`} />
        <span className="text-xs text-slate-400">{statusLabels[status]}</span>
        {(status === "closed" || status === "error") && (
          <button
            type="button"
            onClick={() => {
              setStatus("connecting");
              setSessionKey((key) => key + 1);
            }}
            className="ml-auto rounded-md border border-white/15 px-2 py-0.5 text-xs text-slate-300 hover:bg-white/10"
          >
            Nuova sessione
          </button>
        )}
      </div>
      {/* Il padding sta sul wrapper: FitAddon misura il contenitore di xterm,
          e un padding lì dentro farebbe sforare le ultime righe oltre il bordo. */}
      <div key={sessionKey} className="min-h-0 flex-1 p-2 pb-4">
        <div ref={containerRef} className="h-full overflow-hidden" />
      </div>
    </div>
  );
}
