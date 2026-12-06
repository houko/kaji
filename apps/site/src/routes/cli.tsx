import { createFileRoute } from "@tanstack/react-router";
import { z } from "zod";
import { CliPage } from "../components/cli/CliPage";
import { buildPageHead, PAGE_SEO } from "../data/seo";

const cliSearchSchema = z.object({
  q: z.string().optional(),
  group: z.enum(["Agents", "Daemon & Hosts", "Workspaces", "Automation", "Permissions & Plugins"]).optional(),
});

export const Route = createFileRoute("/cli")({
  validateSearch: (search) => cliSearchSchema.parse(search),
  head: () => buildPageHead(PAGE_SEO["/cli"]),
  component: CliPage,
});
