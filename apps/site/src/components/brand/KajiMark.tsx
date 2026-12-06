import { useId } from "react";

interface KajiMarkProps {
  className?: string;
  variant?: "mark" | "icon";
}

export function KajiMark({ className = "h-7 w-7", variant = "mark" }: KajiMarkProps) {
  const id = useId();
  const arcId = `${id}-arc`;
  const bgId = `${id}-bg`;

  if (variant === "icon") {
    return (
      <svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1024 1024" className={className} aria-hidden="true">
        <defs>
          <linearGradient id={bgId} x1="0" y1="0" x2="1" y2="1">
            <stop offset="0" stopColor="#20242D" />
            <stop offset="1" stopColor="#12151B" />
          </linearGradient>
          <linearGradient id={arcId} x1="0" y1="0" x2="0" y2="1">
            <stop offset="0" stopColor="#8AB4FF" />
            <stop offset="1" stopColor="#5B8DF8" />
          </linearGradient>
        </defs>
        <rect x="100" y="100" width="824" height="824" rx="185" fill={`url(#${bgId})`} />
        <g fill="none" strokeLinecap="round" strokeLinejoin="round" transform="translate(-63 0)">
          <path d="M633 300 A240 240 0 0 1 633 724" stroke={`url(#${arcId})`} strokeWidth="44" />
          <line x1="760" y1="512" x2="826" y2="512" stroke="#73A0FC" strokeWidth="44" />
          <line x1="360" y1="296" x2="360" y2="728" stroke="#EEF2FA" strokeWidth="80" />
          <path d="M360 512 L633 300 M360 512 L633 724" stroke="#EEF2FA" strokeWidth="68" />
          <circle cx="633" cy="300" r="46" fill="#5B8DF8" stroke="none" />
          <circle cx="633" cy="724" r="46" fill="#5B8DF8" stroke="none" />
          <circle cx="360" cy="512" r="58" fill="#5B8DF8" stroke="none" />
        </g>
      </svg>
    );
  }

  return (
    <svg xmlns="http://www.w3.org/2000/svg" viewBox="292 236 586 552" className={className} aria-hidden="true">
      <defs>
        <linearGradient id={arcId} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="#8AB4FF" />
          <stop offset="1" stopColor="#5B8DF8" />
        </linearGradient>
      </defs>
      <g fill="none" strokeLinecap="round" strokeLinejoin="round">
        <path d="M633 300 A240 240 0 0 1 633 724" stroke={`url(#${arcId})`} strokeWidth="44" />
        <line x1="760" y1="512" x2="826" y2="512" stroke="#73A0FC" strokeWidth="44" />
        <line x1="360" y1="296" x2="360" y2="728" stroke="currentColor" strokeWidth="80" />
        <path d="M360 512 L633 300 M360 512 L633 724" stroke="currentColor" strokeWidth="68" />
        <circle cx="633" cy="300" r="46" fill="#5B8DF8" stroke="none" />
        <circle cx="633" cy="724" r="46" fill="#5B8DF8" stroke="none" />
        <circle cx="360" cy="512" r="58" fill="#5B8DF8" stroke="none" />
      </g>
    </svg>
  );
}
