import { findFile, useLatestRelease } from "../../data/releases";
import { BrandMark } from "../brand/BrandMarks";
import { PageLink } from "../layout/PageLink";
import { useSite } from "../layout/SiteContext";
import { pill } from "../ui/Button";
import { usePlatform } from "./usePlatform";

/** Downloads the right file when it is known, and otherwise leads to the download page. */
export function DownloadButton() {
  const { t } = useSite();
  const platform = usePlatform();
  const { data } = useLatestRelease();
  // Linux has no desktop app, and the page explains what to do there.
  const file = platform && platform !== "linux" ? findFile(data, platform) : undefined;
  if (!platform || !file) {
    return (
      <PageLink page="/download" className={pill("white")}>
        {t.home.hero.downloadAny}
      </PageLink>
    );
  }
  return (
    <a href={file.browser_download_url} className={pill("white")}>
      <BrandMark id={platform} className="size-5" />
      {t.home.hero.download.replace("{platform}", t.download[platform].name)}
    </a>
  );
}
