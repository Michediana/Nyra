import { useEffect, useState } from "react";
import Editor from "@monaco-editor/react";
import { useIsDark } from "~/lib/theme";

/** Monaco per un testo in memoria: chi lo usa gli dà l'altezza. */
export function CodeEditor({
  path,
  value,
  onChange,
  readOnly = false,
  label,
}: {
  /** Unico nella pagina; l'estensione decide i colori. */
  path: string;
  value: string;
  onChange?: (value: string) => void;
  readOnly?: boolean;
  label: string;
}) {
  const [ready, setReady] = useState(false);
  const isDark = useIsDark();
  useEffect(() => {
    void import("~/lib/monaco-setup").then(() => setReady(true));
  }, []);

  if (!ready) return <p className="p-4 text-sm text-muted-foreground">Caricamento dell&apos;editor…</p>;
  return (
    <Editor
      path={path}
      value={value}
      theme={isDark ? "vs-dark" : "light"}
      onChange={(next) => onChange?.(next ?? "")}
      options={{
        readOnly,
        ariaLabel: label,
        minimap: { enabled: false },
        automaticLayout: true,
        scrollBeyondLastLine: false,
      }}
    />
  );
}
