import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createRootRoute, HeadContent, Outlet, Scripts } from "@tanstack/react-router";
import { useEffect, useState, type ReactNode } from "react";
import { Footer } from "../components/layout/Footer";
import { Navbar } from "../components/layout/Navbar";
import { NotFoundPage } from "../components/layout/NotFoundPage";
import { savedLocale, useSite } from "../components/layout/SiteContext";
import { SITE_NAME } from "../data/seo";
import { localizedPath, PAGES, preferredPrefix } from "../i18n";
import "../styles.css";

export const Route = createRootRoute({
  head: () => ({
    meta: [
      { charSet: "utf-8" },
      { name: "viewport", content: "width=device-width, initial-scale=1" },
      { name: "application-name", content: SITE_NAME },
      { name: "theme-color", content: "#04112b" },
    ],
    links: [
      { rel: "icon", href: "/favicon.svg", type: "image/svg+xml" },
      { rel: "apple-touch-icon", href: "/apple-touch-icon.png", sizes: "180x180" },
      { rel: "manifest", href: "/site.webmanifest" },
    ],
  }),
  shellComponent: RootDocument,
  component: RootLayout,
  notFoundComponent: NotFoundPage,
});

/** Sends a visitor who opened an address without a language to the one they chose before, or the one their browser asks for. */
function usePreferredLanguage() {
  useEffect(() => {
    const path = window.location.pathname.replace(/(.)\/$/, "$1");
    const page = PAGES.find((item) => item === path);
    if (!page) return; // The address names a language already, or leads nowhere.
    const prefix = preferredPrefix(savedLocale(), window.navigator.languages);
    // A full load, because React is still taking over the English page here and cannot change its language midway.
    if (prefix) window.location.replace(localizedPath(page, prefix) + window.location.search + window.location.hash);
  }, []);
}

function RootLayout() {
  usePreferredLanguage();
  return (
    <div className="flex min-h-dvh flex-col">
      <Navbar />
      <main id="content" className="flex-1">
        <Outlet />
      </main>
      <Footer />
    </div>
  );
}

function RootDocument({ children }: { children: ReactNode }) {
  const { locale } = useSite();
  const [queryClient] = useState(
    () => new QueryClient({ defaultOptions: { queries: { retry: 1, refetchOnWindowFocus: false } } }),
  );
  return (
    <html lang={locale.code}>
      <head>
        <HeadContent />
      </head>
      <body className="antialiased">
        <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
        <Scripts />
      </body>
    </html>
  );
}
