import { createFileRoute } from "@tanstack/react-router";
import { AgentsPage } from "../../components/agents/AgentsPage";
import { buildPageHeadFor } from "../../data/seo-head";

export const Route = createFileRoute("/{-$locale}/agents")({
  head: ({ params, match }) => buildPageHeadFor("/agents", params.locale, match.context.t),
  component: AgentsPage,
});
