import { createFileRoute } from "@tanstack/react-router";
import { DownloadPage } from "../../components/download/DownloadPage";
import { buildPageHead } from "../../data/seo";

export const Route = createFileRoute("/{-$locale}/download")({
  head: ({ params }) => buildPageHead("/download", params.locale),
  component: DownloadPage,
});
