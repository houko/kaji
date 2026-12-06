import { createFileRoute } from "@tanstack/react-router";
import { z } from "zod";
import { ProvidersPage } from "../components/providers/ProvidersPage";
import { buildPageHead, PAGE_SEO } from "../data/seo";

const providersSearchSchema = z.object({
  q: z.string().optional(),
  transport: z.enum(["native", "acp", "builtin"]).optional(),
});

export const Route = createFileRoute("/providers")({
  validateSearch: (search) => providersSearchSchema.parse(search),
  head: () => buildPageHead(PAGE_SEO["/providers"]),
  component: ProvidersPage,
});
