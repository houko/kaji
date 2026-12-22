import tailwindcss from "@tailwindcss/vite";
import { tanstackStart } from "@tanstack/react-start/plugin/vite";
import viteReact from "@vitejs/plugin-react";
import { defineConfig } from "vite-plus";
import { LOCALES, localizedPath, PAGES } from "./src/i18n/locale";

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
      // Every page in every language, and the page Cloudflare serves for a wrong address.
      pages: [
        ...LOCALES.flatMap(({ prefix }) => PAGES.map((page) => ({ path: localizedPath(page, prefix) }))),
        { path: "/404", prerender: { outputPath: "/404.html" } },
      ],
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
