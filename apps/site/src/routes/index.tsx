import { createFileRoute } from "@tanstack/react-router";
import { ArchitectureSection } from "../components/home/ArchitectureSection";
import { HeroSection } from "../components/home/HeroSection";
import { PillarsSection } from "../components/home/PillarsSection";
import { ProviderStrip } from "../components/home/ProviderStrip";

export const Route = createFileRoute("/")({
  component: HomePage,
});

function HomePage() {
  return (
    <>
      <HeroSection />
      <PillarsSection />
      <ProviderStrip />
      <ArchitectureSection />
    </>
  );
}
