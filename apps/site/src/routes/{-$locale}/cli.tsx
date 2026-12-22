import { createFileRoute } from "@tanstack/react-router";
import { CliPage } from "../../components/cli/CliPage";
import { buildPageHead } from "../../data/seo";

export const Route = createFileRoute("/{-$locale}/cli")({
  head: ({ params }) => buildPageHead("/cli", params.locale),
  component: CliPage,
});
