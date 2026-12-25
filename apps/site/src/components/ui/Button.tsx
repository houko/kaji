export type ButtonTone = "royal" | "white" | "ghost-day" | "ghost-night";

const TONES: Record<ButtonTone, string> = {
  royal: "bg-royal text-white hover:bg-royal-deep",
  white: "bg-white text-ink hover:bg-pale",
  "ghost-day": "text-royal ring-1 ring-inset ring-royal/35 hover:bg-royal/6",
  "ghost-night": "text-white ring-1 ring-inset ring-white/45 hover:bg-white/12",
};

/** Classes rather than a component, since the same pill is used on links, page links and buttons. */
export function pill(tone: ButtonTone, size: "md" | "lg" = "lg"): string {
  const box = size === "lg" ? "min-h-12 px-6 text-[1.0625rem]" : "min-h-10 px-5 text-[0.9375rem]";
  return `inline-flex cursor-pointer items-center justify-center gap-2.5 rounded-full font-semibold transition-colors ${box} ${TONES[tone]}`;
}
