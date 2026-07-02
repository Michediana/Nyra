import { redirect } from "react-router";
import { Button } from "~/components/ui/button";
import { Input } from "~/components/ui/input";
import { Label } from "~/components/ui/label";
import { apiFetch, forwardSetCookie, getCurrentUser } from "~/lib/api";
import type { Route } from "./+types/login";

export async function loader({ request }: Route.LoaderArgs) {
  const statusResponse = await apiFetch(request, "/api/setup/status");
  const { needsSetup } = (await statusResponse.json()) as { needsSetup: boolean };
  if (needsSetup) {
    return redirect("/setup");
  }

  const user = await getCurrentUser(request);
  if (user) {
    return redirect("/");
  }

  return null;
}

export async function action({ request }: Route.ActionArgs) {
  const formData = await request.formData();
  const totpCode = formData.get("totpCode");

  const response = await apiFetch(request, "/api/auth/login", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({
      username: formData.get("username"),
      password: formData.get("password"),
      totpCode: totpCode ? String(totpCode) : undefined,
    }),
  });

  const data = (await response.json()) as { error?: string; totpRequired?: boolean };
  if (!response.ok) {
    return { error: data.error ?? "Errore imprevisto", totpRequired: data.totpRequired ?? false };
  }

  const headers = new Headers();
  forwardSetCookie(response, headers);
  return redirect("/", { headers });
}

export default function Login({ actionData }: Route.ComponentProps) {
  return (
    <main className="flex min-h-svh flex-col items-center justify-center gap-4">
      <form method="post" className="flex w-full max-w-sm flex-col gap-4">
        <h1 className="text-2xl font-semibold">Accedi a Nyra</h1>
        {actionData?.error && <p className="text-sm text-destructive">{actionData.error}</p>}
        <div className="flex flex-col gap-1.5">
          <Label htmlFor="username">Username</Label>
          <Input id="username" name="username" required autoComplete="username" />
        </div>
        <div className="flex flex-col gap-1.5">
          <Label htmlFor="password">Password</Label>
          <Input
            id="password"
            name="password"
            type="password"
            required
            autoComplete="current-password"
          />
        </div>
        {actionData?.totpRequired && (
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="totpCode">Codice 2FA (o recovery code)</Label>
            <Input id="totpCode" name="totpCode" autoComplete="one-time-code" />
          </div>
        )}
        <Button type="submit">Accedi</Button>
      </form>
    </main>
  );
}
