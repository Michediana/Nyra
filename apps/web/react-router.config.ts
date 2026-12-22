import type { Config } from "@react-router/dev/config";

export default {
  // SPA: la build produce solo file statici, serviti dal server Go
  ssr: false,
} satisfies Config;
