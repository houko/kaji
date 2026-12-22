import { createFileRoute } from "@tanstack/react-router";
import { AgentsPage } from "../../components/agents/AgentsPage";
import { buildPageHead } from "../../data/seo";

export const Route = createFileRoute("/{-$locale}/agents")({
  head: ({ params }) => buildPageHead("/agents", params.locale),
  component: AgentsPage,
});
