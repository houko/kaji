import { createFileRoute } from "@tanstack/react-router";
import { HomePage } from "../../components/home/HomePage";
import { buildPageHeadFor } from "../../data/seo-head";

export const Route = createFileRoute("/{-$locale}/")({
  head: ({ params, match }) => buildPageHeadFor("/", params.locale, match.context.t),
  component: HomePage,
});
