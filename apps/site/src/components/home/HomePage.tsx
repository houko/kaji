import { AgentsBand } from "./AgentsBand";
import { ClosingBand } from "./ClosingBand";
import { FeatureBands } from "./FeatureBands";
import { Hero } from "./Hero";
import { HostsBand } from "./HostsBand";
import { SkyportBand } from "./SkyportBand";

export function HomePage() {
  return (
    <>
      <Hero />
      <AgentsBand />
      <FeatureBands />
      <SkyportBand />
      <HostsBand />
      <ClosingBand />
    </>
  );
}
