import { useEffect, useState } from "react";
import { detectPlatform, type Platform } from "../../data/releases";

/** Undefined while prerendering and on devices Kaji has no release for. */
export function usePlatform(): Platform | undefined {
  const [platform, setPlatform] = useState<Platform>();
  useEffect(() => setPlatform(detectPlatform(navigator.userAgent, navigator.maxTouchPoints)), []);
  return platform;
}
