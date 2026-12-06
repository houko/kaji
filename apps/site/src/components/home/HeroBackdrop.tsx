import { motion, useMotionTemplate, useMotionValue, useSpring } from "motion/react";
import { useEffect, type RefObject } from "react";

interface HeroBackdropProps {
  containerRef: RefObject<HTMLElement | null>;
}

export function HeroBackdrop({ containerRef }: HeroBackdropProps) {
  const rawX = useMotionValue(-1000);
  const rawY = useMotionValue(-1000);
  const spotX = useSpring(rawX, { stiffness: 180, damping: 28, mass: 0.4 });
  const spotY = useSpring(rawY, { stiffness: 180, damping: 28, mass: 0.4 });

  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;

    function onPointerMove(event: PointerEvent) {
      if (!el) return;
      const rect = el.getBoundingClientRect();
      rawX.set(event.clientX - rect.left);
      rawY.set(event.clientY - rect.top);
    }

    function onPointerLeave() {
      rawX.set(-1000);
      rawY.set(-1000);
    }

    el.addEventListener("pointermove", onPointerMove, { passive: true });
    el.addEventListener("pointerleave", onPointerLeave);
    return () => {
      el.removeEventListener("pointermove", onPointerMove);
      el.removeEventListener("pointerleave", onPointerLeave);
    };
  }, [containerRef, rawX, rawY]);

  const spotlightBg = useMotionTemplate`radial-gradient(520px circle at ${spotX}px ${spotY}px, rgba(91, 141, 248, 0.14), rgba(138, 180, 255, 0.04) 42%, transparent 72%)`;

  return (
    <div className="pointer-events-none absolute inset-0 overflow-hidden" aria-hidden="true">
      {/* Ambient drifting aurora orbs */}
      <div className="helm-aurora-primary absolute -top-44 left-1/2 h-[540px] w-[900px] -translate-x-1/2 rounded-full blur-[110px]" />
      <div className="helm-aurora-secondary absolute top-28 right-[-120px] h-[360px] w-[480px] rounded-full blur-[120px]" />
      <div className="helm-aurora-tertiary absolute top-40 left-[-140px] h-[340px] w-[420px] rounded-full blur-[120px]" />

      {/* Interactive pointer spotlight */}
      <motion.div className="absolute inset-0" style={{ background: spotlightBg }} />

      {/* Precision Helm Radar & Orbital Arcs */}
      <svg
        className="absolute top-[-110px] left-1/2 h-[820px] w-[1120px] -translate-x-1/2 opacity-80 dark:opacity-100"
        viewBox="0 0 1120 820"
        fill="none"
      >
        <defs>
          <radialGradient id="helmSweep" cx="50%" cy="50%" r="50%">
            <stop offset="0%" stopColor="#5B8DF8" stopOpacity="0.16" />
            <stop offset="70%" stopColor="#5B8DF8" stopOpacity="0.03" />
            <stop offset="100%" stopColor="#5B8DF8" stopOpacity="0" />
          </radialGradient>
          <linearGradient id="beamH" x1="0%" y1="0%" x2="100%" y2="0%">
            <stop offset="0%" stopColor="#5B8DF8" stopOpacity="0" />
            <stop offset="50%" stopColor="#8AB4FF" stopOpacity="0.65" />
            <stop offset="100%" stopColor="#5B8DF8" stopOpacity="0" />
          </linearGradient>
          <linearGradient id="beamV" x1="0%" y1="0%" x2="0%" y2="100%">
            <stop offset="0%" stopColor="#5B8DF8" stopOpacity="0" />
            <stop offset="50%" stopColor="#8AB4FF" stopOpacity="0.55" />
            <stop offset="100%" stopColor="#5B8DF8" stopOpacity="0" />
          </linearGradient>
        </defs>

        {/* Concentric helm arcs centered behind headline */}
        <g transform="translate(560 360)">
          <circle r="190" stroke="currentColor" strokeOpacity="0.08" strokeDasharray="3 7" />
          <circle r="310" stroke="currentColor" strokeOpacity="0.07" />
          <circle r="440" stroke="currentColor" strokeOpacity="0.05" strokeDasharray="4 10" />

          {/* Slowly rotating radar sweep wedge */}
          <g className="helm-spin-slow">
            <path d="M 0 0 L 0 -440 A 440 440 0 0 1 381 -220 Z" fill="url(#helmSweep)" />
            <line x1="0" y1="0" x2="0" y2="-440" stroke="#73A0FC" strokeOpacity="0.22" strokeWidth="1" />
            <circle cx="0" cy="-310" r="3.5" fill="#8AB4FF" fillOpacity="0.85" />
            <circle cx="0" cy="-310" r="9" fill="#5B8DF8" fillOpacity="0.18" />
          </g>

          {/* Counter-rotating orbital nodes (representing multi-host agents) */}
          <g className="helm-spin-reverse">
            <path d="M 190 0 A 190 190 0 0 1 -95 164.5" stroke="#5B8DF8" strokeOpacity="0.24" strokeWidth="1.2" />
            <circle cx="190" cy="0" r="3" fill="#35C264" fillOpacity="0.8" />
            <circle cx="-95" cy="164.5" r="3" fill="#5CAAF6" fillOpacity="0.8" />
            <circle cx="-381" cy="-220" r="2.5" fill="#A890D5" fillOpacity="0.65" />
          </g>
        </g>

        {/* Subtle grid signal pulses (simulating WebSocket / Noise frames) */}
        <rect className="helm-beam-x-1" x="0" y="160" width="220" height="1.2" fill="url(#beamH)" />
        <rect className="helm-beam-x-2" x="0" y="400" width="260" height="1.2" fill="url(#beamH)" />
        <rect className="helm-beam-y-1" x="280" y="0" width="1.2" height="190" fill="url(#beamV)" />
        <rect className="helm-beam-y-2" x="840" y="0" width="1.2" height="210" fill="url(#beamV)" />
      </svg>

      {/* Bottom fade into canvas */}
      <div
        className="absolute inset-x-0 bottom-0 h-28"
        style={{
          background: "linear-gradient(to bottom, transparent, var(--surface-canvas))",
        }}
      />
    </div>
  );
}
