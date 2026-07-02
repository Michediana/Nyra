import { redirect } from "react-router";
import { Button } from "~/components/ui/button";
import { Input } from "~/components/ui/input";
import { Label } from "~/components/ui/label";
import { apiFetch, forwardSetCookie } from "~/lib/api";
import type { Route } from "./+types/setup";

export async function loader({ request }: Route.LoaderArgs) {
  const response = await apiFetch(request, "/api/setup/status");
  const { needsSetup } = (await response.json()) as { needsSetup: boolean };
  if (!needsSetup) {
    return redirect("/login");
  }
  return null;
}

export async function action({ request }: Route.ActionArgs) {
  const formData = await request.formData();
  const response = await apiFetch(request, "/api/setup", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({
      username: formData.get("username"),
      password: formData.get("password"),
    }),
  });

  const data = (await response.json()) as { error?: string };
  if (!response.ok) {
    return { error: data.error ?? "Errore imprevisto" };
  }

  const headers = new Headers();
  forwardSetCookie(response, headers);
  return redirect("/", { headers });
}

export default function Setup({ actionData }: Route.ComponentProps) {
  return (
    <main className="flex min-h-svh flex-col items-center justify-center gap-4">
      <form method="post" className="flex w-full max-w-sm flex-col gap-4">
        <h1 className="text-2xl font-semibold">Crea il primo account admin</h1>
        {actionData?.error && <p className="text-sm text-destructive">{actionData.error}</p>}
        <div className="flex flex-col gap-1.5">
          <Label htmlFor="username">Username</Label>
          <Input id="username" name="username" required minLength={3} autoComplete="username" />
        </div>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor="password">Password</Label>
          <Input
            id="password"
            name="password"
            type="password"
            required
            minLength={8}
            autoComplete="new-password"
          />
        </div>
        <Button type="submit">Crea admin</Button>
      </form>
    </main>
  );
}
