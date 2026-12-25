import { memo } from "react";

const point = (length: number, half: number) => `M0 0 L${half} ${-half * 1.6} L0 ${-length} Z`;
const shade = (length: number, half: number) => `M0 0 L${-half} ${-half * 1.6} L0 ${-length} Z`;

const MINOR_ANGLES = [22.5, 67.5, 112.5, 157.5, 202.5, 247.5, 292.5, 337.5] as const;
const INTERCARDINAL_ANGLES = [45, 135, 225, 315] as const;
const CARDINAL_ANGLES = [0, 90, 180, 270] as const;

const MINOR_RAY_D = point(290, 16) + shade(290, 16);
const INTERCARDINAL_LIGHT_D = point(330, 34);
const INTERCARDINAL_SHADE_D = shade(330, 34);
const CARDINAL_LIGHT_D = point(450, 46);
const CARDINAL_SHADE_D = shade(450, 46);

// 120 ticks around r=464 (y=-470..-458, length 12) and 12 major tick extensions around r=450 (y=-458..-442, length 16).
// Circle path starts at 3 o'clock (90 deg), which aligns with both 3-degree and 30-degree intervals.
const MINOR_TICK_DASH = `1 ${(2 * Math.PI * 464) / 120 - 1}`;
const MAJOR_TICK_DASH = `1 ${(2 * Math.PI * 450) / 12 - 1}`;

/** Kaji's compass rose, drawn after the one on Skyport's Star Gate plaza. */
export const Compass = memo(function Compass({ className = "" }: { className?: string }) {
  return (
    <svg viewBox="-500 -500 1000 1000" className={className} aria-hidden="true" fill="none">
      <g stroke="currentColor">
        <circle r="492" strokeOpacity=".35" />
        <circle r="470" strokeOpacity=".6" strokeWidth="1.5" />
        <circle r="420" strokeOpacity=".35" />
        <circle r="300" strokeOpacity=".3" />
        <circle r="96" strokeOpacity=".7" strokeWidth="2" />
        <circle r="464" strokeWidth="12" strokeDasharray={MINOR_TICK_DASH} strokeDashoffset="0.5" strokeOpacity=".5" />
        <circle r="450" strokeWidth="16" strokeDasharray={MAJOR_TICK_DASH} strokeDashoffset="0.5" strokeOpacity=".5" />
      </g>
      <g fill="currentColor">
        {MINOR_ANGLES.map((angle) => (
          <path key={angle} d={MINOR_RAY_D} fillOpacity=".22" transform={`rotate(${angle})`} />
        ))}
        {INTERCARDINAL_ANGLES.map((angle) => (
          <g key={angle} transform={`rotate(${angle})`}>
            <path d={INTERCARDINAL_LIGHT_D} fillOpacity=".55" />
            <path d={INTERCARDINAL_SHADE_D} fillOpacity=".25" />
          </g>
        ))}
        {CARDINAL_ANGLES.map((angle) => (
          <g key={angle} transform={`rotate(${angle})`}>
            <path d={CARDINAL_LIGHT_D} fillOpacity=".95" />
            <path d={CARDINAL_SHADE_D} fillOpacity=".4" />
            <path d="M0 -434 l7 -11 l-7 -11 l-7 11 Z" />
          </g>
        ))}
      </g>
    </svg>
  );
});
