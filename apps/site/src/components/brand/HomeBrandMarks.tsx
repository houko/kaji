import ampColor from "@yldm-ai/ai-logo-static-svg/icons/amp-color.svg?raw";
import antigravity from "@yldm-ai/ai-logo-static-svg/icons/antigravity-color.svg?raw";
import claudeCodeColor from "@yldm-ai/ai-logo-static-svg/icons/claudecode-color.svg?raw";
import cline from "@yldm-ai/ai-logo-static-svg/icons/cline.svg?raw";
import codexColor from "@yldm-ai/ai-logo-static-svg/icons/codex-color.svg?raw";
import cursor from "@yldm-ai/ai-logo-static-svg/icons/cursor.svg?raw";
import geminiCliColor from "@yldm-ai/ai-logo-static-svg/icons/geminicli-color.svg?raw";
import goose from "@yldm-ai/ai-logo-static-svg/icons/goose.svg?raw";
import grok from "@yldm-ai/ai-logo-static-svg/icons/grok.svg?raw";
import kimi from "@yldm-ai/ai-logo-static-svg/icons/kimi.svg?raw";
import opencode from "@yldm-ai/ai-logo-static-svg/icons/opencode.svg?raw";
import pi from "@yldm-ai/ai-logo-static-svg/icons/pi.svg?raw";
import qwenColor from "@yldm-ai/ai-logo-static-svg/icons/qwen-color.svg?raw";
import { SvgMark } from "./PlatformMarks";

export const HOME_BRAND_SVGS: Record<string, string> = {
  claudecode: claudeCodeColor,
  codex: codexColor,
  geminicli: geminiCliColor,
  opencode,
  cursor,
  kimi,
  pi,
  omp: pi,
  antigravity,
  goose,
  amp: ampColor,
  grok,
  qwen: qwenColor,
  cline,
};

export function HomeBrandMark({ id, className = "h-5 w-5" }: { id: string; className?: string }) {
  return <SvgMark id={id} svg={HOME_BRAND_SVGS[id]} className={className} />;
}
