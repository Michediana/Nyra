import { reactRouter } from "@react-router/dev/vite";
import tailwindcss from "@tailwindcss/vite";
import { defineConfig } from "vite";

export default defineConfig({
  resolve: {
    tsconfigPaths: true,
  },
  server: {
    // Nel container di test (docker/ubuntu-test) la UI deve essere
    // raggiungibile dall'host: NYRA_DEV_HOST=1 fa ascoltare vite su 0.0.0.0.
    host: process.env.NYRA_DEV_HOST === "1" ? true : undefined,
    proxy: {
      // In produzione API e webapp stanno sullo stesso server Go; in dev la
      // webapp la serve vite, che inoltra le API (WebSocket del terminale incluso).
      "/api": {
        target: process.env.NYRA_SERVER_URL ?? "http://localhost:4000",
        ws: true,
      },
    },
  },
  plugins: [tailwindcss(), reactRouter()],
});
