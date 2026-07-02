import { redirect } from "react-router";
import { apiFetch, forwardSetCookie } from "~/lib/api";
import type { Route } from "./+types/logout";

export async function loader() {
  return redirect("/");
}

export async function action({ request }: Route.ActionArgs) {
  const response = await apiFetch(request, "/api/auth/logout", { method: "POST" });
  const headers = new Headers();
  forwardSetCookie(response, headers);
  return redirect("/login", { headers });
}
