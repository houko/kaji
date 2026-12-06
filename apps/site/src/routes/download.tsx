import { createFileRoute } from "@tanstack/react-router";
import { DownloadPage } from "../components/download/DownloadPage";
import { buildPageHead, PAGE_SEO } from "../data/seo";

export const Route = createFileRoute("/download")({
  head: () => buildPageHead(PAGE_SEO["/download"]),
  component: DownloadPage,
});
