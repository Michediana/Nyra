import Fastify from "fastify";
import {
  serializerCompiler,
  validatorCompiler,
  type ZodTypeProvider,
} from "fastify-type-provider-zod";
import { z } from "zod";
import { sendOperation } from "./agent-client.js";

const app = Fastify({ logger: true }).withTypeProvider<ZodTypeProvider>();

app.setValidatorCompiler(validatorCompiler);
app.setSerializerCompiler(serializerCompiler);

app.get("/health", async () => ({ status: "ok" }));

app.post(
  "/api/system/service-restart",
  {
    schema: {
      body: z.object({
        service: z.string(),
      }),
    },
  },
  async (request) => {
    // TODO: sostituire l'identity hardcoded con quella della sessione autenticata
    // una volta che il login (tabelle users/sessions) sarà implementato.
    return sendOperation(
      { type: "service.restart", payload: { service: request.body.service } },
      { userId: "dev", username: "dev" },
    );
  },
);

const port = Number(process.env.PORT ?? 4000);
app.listen({ port, host: "0.0.0.0" }).catch((error) => {
  app.log.error(error);
  process.exit(1);
});
