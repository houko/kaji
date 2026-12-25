import { createFileRoute } from "@tanstack/react-router";
import { CliPage } from "../../components/cli/CliPage";
import { buildPageHeadFor } from "../../data/seo-head";

export const Route = createFileRoute("/{-$locale}/cli")({
  head: ({ params, match }) => buildPageHeadFor("/cli", params.locale, match.context.t),
  component: CliPage,
});
