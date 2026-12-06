import tailwindcss from "@tailwindcss/vite";
import { tanstackStart } from "@tanstack/react-start/plugin/vite";
import viteReact from "@vitejs/plugin-react";
import { defineConfig } from "vite-plus";

const ignore = ["dist/**", ".output/**", "src/routeTree.gen.ts"];

export default defineConfig({
  preview: { host: "127.0.0.1" },
  fmt: { ignorePatterns: ignore, printWidth: 120 },
  lint: { ignorePatterns: ignore, options: { typeAware: true, typeCheck: true } },
  test: {
    include: ["test/**/*.test.ts"],
    environment: "node",
  },
  plugins: [
    tailwindcss(),
    tanstackStart({
      pages: [{ path: "/" }, { path: "/providers" }, { path: "/cli" }, { path: "/download" }],
      prerender: {
        enabled: true,
        crawlLinks: false,
        autoStaticPathsDiscovery: false,
        failOnError: true,
      },
      sitemap: { enabled: false },
    }),
    viteReact(),
  ],
});
