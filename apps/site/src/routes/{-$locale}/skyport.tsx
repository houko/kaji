import { createFileRoute } from "@tanstack/react-router";
import { SkyportPage } from "../../components/skyport/SkyportPage";
import { buildPageHeadFor } from "../../data/seo-head";

export const Route = createFileRoute("/{-$locale}/skyport")({
  head: ({ params, match }) => buildPageHeadFor("/skyport", params.locale, match.context.t),
  component: SkyportPage,
});
