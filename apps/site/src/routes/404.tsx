import { createFileRoute } from "@tanstack/react-router";
import { NotFoundPage } from "../components/layout/NotFoundPage";

/** Prerendered to 404.html, which Cloudflare serves for addresses that lead nowhere. */
export const Route = createFileRoute("/404")({
  component: NotFoundPage,
});
