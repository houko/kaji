import { createFileRoute } from "@tanstack/react-router";
import { z } from "zod";
import { CliPage } from "../components/cli/CliPage";

const cliSearchSchema = z.object({
  q: z.string().optional(),
  group: z.enum(["Agents", "Daemon & Hosts", "Workspaces", "Automation", "Permissions & Plugins"]).optional(),
});

export const Route = createFileRoute("/cli")({
  validateSearch: (search) => cliSearchSchema.parse(search),
  head: () => ({
    meta: [{ title: "CLI & Daemon — Kaji" }],
  }),
  component: CliPage,
});
