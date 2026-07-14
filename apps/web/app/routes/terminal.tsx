import { redirect } from "react-router";
import { WebTerminal } from "~/components/web-terminal";
import { getCurrentUser } from "~/lib/api";
import type { Route } from "./+types/terminal";

export function meta() {
  return [{ title: "Terminale — Nyra" }];
}

export async function loader({ request }: Route.LoaderArgs) {
  const user = await getCurrentUser(request);
  if (!user) {
    return redirect("/login");
  }
  // La shell equivale a pieno accesso al sistema: solo per gli admin.
  if (user.role !== "admin") {
    return redirect("/");
  }
  return null;
}

export default function TerminalPage() {
  return (
    <div className="flex h-[calc(100svh-6rem)] min-h-96 flex-col">
      <WebTerminal />
    </div>
  );
}
