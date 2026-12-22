import { Link } from "@tanstack/react-router";
import type { ComponentPropsWithoutRef, ReactNode } from "react";
import type { PagePath } from "../../i18n";
import { useSite } from "./SiteContext";

interface PageLinkProps extends Omit<ComponentPropsWithoutRef<"a">, "href" | "children"> {
  page: PagePath;
  children: ReactNode;
}

const ROUTES = {
  "/": "/{-$locale}",
  "/agents": "/{-$locale}/agents",
  "/skyport": "/{-$locale}/skyport",
  "/cli": "/{-$locale}/cli",
  "/download": "/{-$locale}/download",
} as const satisfies Record<PagePath, string>;

/** Links to a page in the language the visitor is reading. */
export function PageLink({ page, children, ...rest }: PageLinkProps) {
  const { locale } = useSite();
  return (
    <Link to={ROUTES[page]} params={{ locale: locale.prefix }} activeOptions={{ exact: true }} {...rest}>
      {children}
    </Link>
  );
}
