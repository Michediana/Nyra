import { Form, redirect } from "react-router";
import { BrandLines, NyraLogo } from "~/components/logo";
import { Button } from "~/components/ui/button";
import { Card, CardContent } from "~/components/ui/card";
import { Input } from "~/components/ui/input";
import { Label } from "~/components/ui/label";
import { apiFetch } from "~/lib/api";
import type { Route } from "./+types/setup";

export async function clientLoader() {
  const response = await apiFetch("/api/setup/status");
  if (!response.ok) {
    return redirect("/login");
  }
  const { needsSetup } = (await response.json()) as { needsSetup: boolean };
  if (!needsSetup) {
    return redirect("/login");
  }
  return null;
}

export async function clientAction({ request }: Route.ClientActionArgs) {
  const formData = await request.formData();
  const response = await apiFetch("/api/setup", {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({
      username: formData.get("username"),
      password: formData.get("password"),
      setupCode: formData.get("setupCode"),
    }),
  });

  const data = (await response.json()) as { error?: string };
  if (!response.ok) {
    return { error: data.error ?? "Errore imprevisto" };
  }

  return redirect("/");
}

export default function Setup({ actionData }: Route.ComponentProps) {
  return (
    <main className="relative isolate flex min-h-svh flex-col items-center justify-center gap-8 brand-glow p-6">
      <BrandLines />
      <NyraLogo />
      <Card className="w-full max-w-sm">
        <CardContent>
          <Form method="post" className="flex flex-col gap-4">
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
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="setupCode">Codice di primo accesso</Label>
              <Input
                id="setupCode"
                name="setupCode"
                required
                autoComplete="off"
                spellCheck={false}
                aria-describedby="setupCode-hint"
              />
              <p id="setupCode-hint" className="text-xs text-muted-foreground">
                Lo mostra l&apos;installazione. Per rileggerlo sul server:{" "}
                <code className="break-all">sudo nyra info</code>
              </p>
            </div>
            <Button type="submit">Crea admin</Button>
          </Form>
        </CardContent>
      </Card>
    </main>
  );
}
