import { redirect } from "react-router";
import { apiFetch } from "~/lib/api";

export async function clientLoader() {
  return redirect("/");
}

export async function clientAction() {
  await apiFetch("/api/auth/logout", { method: "POST" });
  return redirect("/login");
}
