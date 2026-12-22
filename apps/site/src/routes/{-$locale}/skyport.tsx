import { createFileRoute } from "@tanstack/react-router";
import { SkyportPage } from "../../components/skyport/SkyportPage";
import { buildPageHead } from "../../data/seo";

export const Route = createFileRoute("/{-$locale}/skyport")({
  head: ({ params }) => buildPageHead("/skyport", params.locale),
  component: SkyportPage,
});
