import { findFile, useLatestRelease } from "../../data/releases";
import { PlatformMark } from "../brand/PlatformMarks";
import { PageLink } from "../layout/PageLink";
import { useSite } from "../layout/SiteContext";
import { pill } from "../ui/Button";
import { usePlatform } from "./usePlatform";

/** Downloads the right file when it is known, and otherwise leads to the download page. */
export function DownloadButton() {
  const { t } = useSite();
  const platform = usePlatform();
  // Linux has no desktop app, and the page explains what to do there.
  const canDownloadDirectly = Boolean(platform && platform !== "linux");
  const { data } = useLatestRelease(canDownloadDirectly);
  const file = canDownloadDirectly && platform ? findFile(data, platform) : undefined;
  if (!platform || !file) {
    return (
      <PageLink page="/download" className={pill("white")}>
        {t.home.hero.downloadAny}
      </PageLink>
    );
  }
  return (
    <a href={file.browser_download_url} className={pill("white")}>
      <PlatformMark id={platform} className="size-5" />
      {t.home.hero.download.replace("{platform}", t.download[platform].name)}
    </a>
  );
}
