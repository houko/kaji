import type { ReactNode } from "react";
import { Compass } from "../ui/Compass";

export function PageHeader({ title, children }: { title: string; children: ReactNode }) {
  return (
    <header className="relative overflow-hidden bg-linear-to-b from-night-950 to-night-700 text-white">
      <div className="stars absolute inset-0 opacity-70" />
      <Compass className="compass-turn absolute -right-72 -bottom-80 w-[40rem] max-w-none text-star/20 sm:-top-40 sm:-right-24 sm:bottom-auto sm:w-[46rem] sm:text-star/25" />
      <div className="wrap relative pt-16 pb-28 sm:pt-24 sm:pb-32">
        <h1 className="max-w-[15em] text-[2.5rem] leading-[1.05] font-semibold sm:text-6xl">{title}</h1>
        <div className="mt-5 max-w-[38rem]">{children}</div>
      </div>
    </header>
  );
}
