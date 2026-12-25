import { createFileRoute } from "@tanstack/react-router";
import { DownloadPage } from "../../components/download/DownloadPage";
import { buildPageHeadFor } from "../../data/seo-head";

export const Route = createFileRoute("/{-$locale}/download")({
  head: ({ params, match }) => buildPageHeadFor("/download", params.locale, match.context.t),
  component: DownloadPage,
});
