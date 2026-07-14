import { reactRouter } from "@react-router/dev/vite";
import tailwindcss from "@tailwindcss/vite";
import { defineConfig } from "vite";

export default defineConfig({
  resolve: {
    tsconfigPaths: true,
  },
  server: {
    proxy: {
      // In dev il WebSocket del terminale va inoltrato al server Fastify;
      // in produzione ci pensa il reverse proxy (nginx) davanti all'app.
      "/api/terminal": {
        target: process.env.NYRA_SERVER_URL ?? "http://localhost:4000",
        ws: true,
      },
    },
  },
  plugins: [tailwindcss(), reactRouter()],
});
