import { createFileRoute } from "@tanstack/react-router";
import { HomePage } from "../../components/home/HomePage";
import { buildPageHead } from "../../data/seo";

export const Route = createFileRoute("/{-$locale}/")({
  head: ({ params }) => buildPageHead("/", params.locale),
  component: HomePage,
});
