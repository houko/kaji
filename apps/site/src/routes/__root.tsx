import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createRootRoute, HeadContent, Outlet, Scripts } from "@tanstack/react-router";
import { MotionConfig } from "motion/react";
import { useState, type ReactNode } from "react";
import { Footer } from "../components/layout/Footer";
import { Navbar } from "../components/layout/Navbar";
import { SiteProvider } from "../components/layout/SiteContext";
import { buildStructuredData, SITE_NAME } from "../data/seo";
import "../styles.css";

export const Route = createRootRoute({
  head: () => ({
    meta: [
      { charSet: "utf-8" },
      { name: "viewport", content: "width=device-width, initial-scale=1" },
      { name: "application-name", content: SITE_NAME },
      { name: "author", content: "Kaji Contributors" },
      { name: "robots", content: "index, follow, max-image-preview:large, max-snippet:-1" },
      { name: "color-scheme", content: "dark light" },
      { name: "theme-color", media: "(prefers-color-scheme: dark)", content: "#12151b" },
      { name: "theme-color", media: "(prefers-color-scheme: light)", content: "#f7f7f8" },
    ],
    links: [
      { rel: "icon", href: "/favicon.svg", type: "image/svg+xml" },
      { rel: "apple-touch-icon", href: "/apple-touch-icon.png", sizes: "180x180" },
      { rel: "manifest", href: "/site.webmanifest" },
    ],
    scripts: [
      {
        type: "application/ld+json",
        children: buildStructuredData(),
      },
    ],
  }),
  shellComponent: RootDocument,
  component: RootLayout,
});

function RootLayout() {
  return (
    <div className="flex min-h-screen flex-col">
      <Navbar />
      <main className="flex-1">
        <Outlet />
      </main>
      <Footer />
    </div>
  );
}

function RootDocument({ children }: { children: ReactNode }) {
  const [queryClient] = useState(
    () =>
      new QueryClient({
        defaultOptions: {
          queries: {
            retry: 1,
            refetchOnWindowFocus: false,
          },
        },
      }),
  );

  return (
    <html lang="en" className="dark" suppressHydrationWarning>
      <head>
        <HeadContent />
      </head>
      <body className="min-h-screen antialiased">
        <QueryClientProvider client={queryClient}>
          <MotionConfig reducedMotion="user">
            <SiteProvider>{children}</SiteProvider>
          </MotionConfig>
        </QueryClientProvider>
        <Scripts />
      </body>
    </html>
  );
}
