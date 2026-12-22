import { Form } from "react-router";
import { cn } from "~/lib/utils";
import { Button } from "~/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "~/components/ui/card";
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "~/components/ui/field";
import { Input } from "~/components/ui/input";

export function LoginForm({
  className,
  error,
  totpRequired,
  ...props
}: React.ComponentProps<"div"> & {
  error?: string;
  totpRequired?: boolean;
}) {
  return (
    <div className={cn("flex flex-col gap-6", className)} {...props}>
      <Card>
        <CardHeader className="text-center">
          <CardTitle className="text-xl">Bentornato</CardTitle>
          <CardDescription>Accedi al pannello di gestione</CardDescription>
        </CardHeader>
        <CardContent>
          <Form method="post">
            <FieldGroup>
              <Field data-invalid={error ? true : undefined}>
                <FieldLabel htmlFor="username">Username</FieldLabel>
                <Input
                  id="username"
                  name="username"
                  required
                  autoComplete="username"
                  aria-invalid={error ? true : undefined}
                />
              </Field>
              <Field data-invalid={error ? true : undefined}>
                <FieldLabel htmlFor="password">Password</FieldLabel>
                <Input
                  id="password"
                  name="password"
                  type="password"
                  required
                  autoComplete="current-password"
                  aria-invalid={error ? true : undefined}
                />
                {error && !totpRequired && <FieldDescription>{error}</FieldDescription>}
              </Field>
              {totpRequired && (
                <Field data-invalid>
                  <FieldLabel htmlFor="totpCode">Codice 2FA</FieldLabel>
                  <Input
                    id="totpCode"
                    name="totpCode"
                    autoComplete="one-time-code"
                    aria-invalid
                  />
                  <FieldDescription>
                    Inserisci il codice dell&apos;app di autenticazione o un recovery code.
                  </FieldDescription>
                </Field>
              )}
              <Field>
                <Button type="submit">Accedi</Button>
              </Field>
            </FieldGroup>
          </Form>
        </CardContent>
      </Card>
    </div>
  );
}
