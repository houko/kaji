import ampColor from "@yldm-tech/ai-logo-static-svg/icons/amp-color.svg?raw";
import android from "@yldm-tech/ai-logo-static-svg/icons/android.svg?raw";
import apple from "@yldm-tech/ai-logo-static-svg/icons/apple.svg?raw";
import claudeCodeColor from "@yldm-tech/ai-logo-static-svg/icons/claudecode-color.svg?raw";
import cline from "@yldm-tech/ai-logo-static-svg/icons/cline.svg?raw";
import codexColor from "@yldm-tech/ai-logo-static-svg/icons/codex-color.svg?raw";
import cursor from "@yldm-tech/ai-logo-static-svg/icons/cursor.svg?raw";
import devinColor from "@yldm-tech/ai-logo-static-svg/icons/devin-color.svg?raw";
import docker from "@yldm-tech/ai-logo-static-svg/icons/docker.svg?raw";
import geminiCliColor from "@yldm-tech/ai-logo-static-svg/icons/geminicli-color.svg?raw";
import github from "@yldm-tech/ai-logo-static-svg/icons/github.svg?raw";
import goose from "@yldm-tech/ai-logo-static-svg/icons/goose.svg?raw";
import grok from "@yldm-tech/ai-logo-static-svg/icons/grok.svg?raw";
import junieColor from "@yldm-tech/ai-logo-static-svg/icons/junie-color.svg?raw";
import kimi from "@yldm-tech/ai-logo-static-svg/icons/kimi.svg?raw";
import kiroColor from "@yldm-tech/ai-logo-static-svg/icons/kiro-color.svg?raw";
import linux from "@yldm-tech/ai-logo-static-svg/icons/linux.svg?raw";
import microsoft from "@yldm-tech/ai-logo-static-svg/icons/microsoft.svg?raw";
import mistralColor from "@yldm-tech/ai-logo-static-svg/icons/mistral-color.svg?raw";
import opencode from "@yldm-tech/ai-logo-static-svg/icons/opencode.svg?raw";
import pi from "@yldm-tech/ai-logo-static-svg/icons/pi.svg?raw";
import qwenColor from "@yldm-tech/ai-logo-static-svg/icons/qwen-color.svg?raw";
import { KajiMark } from "./KajiMark";

const SVG_MAP: Record<string, string> = {
  claudecode: claudeCodeColor,
  codex: codexColor,
  geminicli: geminiCliColor,
  opencode,
  cursor,
  kimi,
  pi,
  amp: ampColor,
  cline,
  devin: devinColor,
  goose,
  grok,
  junie: junieColor,
  kiro: kiroColor,
  mistral: mistralColor,
  qwen: qwenColor,
  github,
  apple,
  macos: apple,
  ios: apple,
  windows: microsoft,
  linux,
  android,
  docker,
};

interface BrandMarkProps {
  id: string;
  className?: string;
}

export function BrandMark({ id, className = "h-5 w-5" }: BrandMarkProps) {
  if (id === "kaji") {
    return <KajiMark className={className} />;
  }
  const svg = SVG_MAP[id];
  if (!svg) {
    return (
      <span
        className={`inline-flex items-center justify-center rounded border border-[var(--border-strong)] font-mono text-[10px] font-semibold uppercase ${className}`}
        aria-hidden="true"
      >
        {id.slice(0, 2)}
      </span>
    );
  }
  return (
    <span
      className={`brand-svg inline-block shrink-0 ${className}`}
      aria-hidden="true"
      dangerouslySetInnerHTML={{ __html: svg }}
    />
  );
}
