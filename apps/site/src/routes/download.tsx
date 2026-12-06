import { createFileRoute } from "@tanstack/react-router";
import { DownloadPage } from "../components/download/DownloadPage";

export const Route = createFileRoute("/download")({
  head: () => ({
    meta: [{ title: "Download — Kaji" }],
  }),
  component: DownloadPage,
});
