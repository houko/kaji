import android from "@yldm-ai/ai-logo-static-svg/icons/android.svg?raw";
import codebuddy from "@yldm-ai/ai-logo-static-svg/icons/codebuddy-color.svg?raw";
import devinColor from "@yldm-ai/ai-logo-static-svg/icons/devin-color.svg?raw";
import docker from "@yldm-ai/ai-logo-static-svg/icons/docker.svg?raw";
import github from "@yldm-ai/ai-logo-static-svg/icons/github.svg?raw";
import hermes from "@yldm-ai/ai-logo-static-svg/icons/hermesagent.svg?raw";
import junieColor from "@yldm-ai/ai-logo-static-svg/icons/junie-color.svg?raw";
import kilo from "@yldm-ai/ai-logo-static-svg/icons/kilocode.svg?raw";
import kiroColor from "@yldm-ai/ai-logo-static-svg/icons/kiro-color.svg?raw";
import langchain from "@yldm-ai/ai-logo-static-svg/icons/langchain-color.svg?raw";
import minimax from "@yldm-ai/ai-logo-static-svg/icons/minimax-color.svg?raw";
import mistralColor from "@yldm-ai/ai-logo-static-svg/icons/mistral-color.svg?raw";
import poolside from "@yldm-ai/ai-logo-static-svg/icons/poolside-color.svg?raw";
import qoder from "@yldm-ai/ai-logo-static-svg/icons/qoder-color.svg?raw";
import snowflake from "@yldm-ai/ai-logo-static-svg/icons/snowflake-color.svg?raw";
import trae from "@yldm-ai/ai-logo-static-svg/icons/trae-color.svg?raw";
import zai from "@yldm-ai/ai-logo-static-svg/icons/zai.svg?raw";
import { HOME_BRAND_SVGS } from "./HomeBrandMarks";
import { KajiMark } from "./KajiMark";
import { PLATFORM_SVGS, SvgMark } from "./PlatformMarks";

const SVG_MAP: Record<string, string> = {
  ...HOME_BRAND_SVGS,
  ...PLATFORM_SVGS,
  devin: devinColor,
  junie: junieColor,
  kiro: kiroColor,
  mistral: mistralColor,
  github,
  android,
  docker,
  hermes,
  codebuddy,
  snowflake,
  langchain,
  zai,
  kilo,
  minimax,
  poolside,
  qoder,
  trae,
};

interface BrandMarkProps {
  id: string;
  className?: string;
}

export function BrandMark({ id, className = "h-5 w-5" }: BrandMarkProps) {
  if (id === "kaji") {
    return <KajiMark className={className} />;
  }
  return <SvgMark id={id} svg={SVG_MAP[id]} className={className} />;
}
