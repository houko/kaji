import { createFileRoute } from "@tanstack/react-router";
import { ArchitectureSection } from "../components/home/ArchitectureSection";
import { HeroSection } from "../components/home/HeroSection";
import { PillarsSection } from "../components/home/PillarsSection";
import { ProviderStrip } from "../components/home/ProviderStrip";
import { buildPageHead, PAGE_SEO } from "../data/seo";

export const Route = createFileRoute("/")({
  head: () => buildPageHead(PAGE_SEO["/"]),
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
