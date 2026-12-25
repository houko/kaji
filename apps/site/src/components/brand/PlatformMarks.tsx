import apple from "@yldm-ai/ai-logo-static-svg/icons/apple.svg?raw";
import linux from "@yldm-ai/ai-logo-static-svg/icons/linux.svg?raw";
import microsoft from "@yldm-ai/ai-logo-static-svg/icons/microsoft.svg?raw";
import { memo, useId } from "react";

export const PLATFORM_SVGS: Record<string, string> = {
  apple,
  macos: apple,
  ios: apple,
  windows: microsoft,
  linux,
};

interface SvgMarkProps {
  id: string;
  svg: string | undefined;
  className?: string;
}

export const SvgMark = memo(function SvgMark({ id, svg, className = "h-5 w-5" }: SvgMarkProps) {
  const instance = useId();
  if (!svg) {
    return (
      <span
        className={`inline-flex items-center justify-center rounded font-mono ring-1 ring-current text-[10px] font-semibold uppercase ${className}`}
        aria-hidden="true"
      >
        {id.slice(0, 2)}
      </span>
    );
  }
  // The gradients in these files have fixed ids. A second copy would point at the first one and vanish when that is hidden.
  const html = svg.includes("ai-logo-") ? svg.replaceAll("ai-logo-", `${instance}-`) : svg;
  return (
    <span
      className={`brand-svg block shrink-0 ${className}`}
      aria-hidden="true"
      dangerouslySetInnerHTML={{ __html: html }}
    />
  );
});

export function PlatformMark({ id, className = "h-5 w-5" }: { id: string; className?: string }) {
  return <SvgMark id={id} svg={PLATFORM_SVGS[id]} className={className} />;
}
