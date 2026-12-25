import { createFileRoute, notFound, Outlet } from "@tanstack/react-router";
import { isLocalePrefix } from "../../i18n/locale";

export const Route = createFileRoute("/{-$locale}")({
  // "/zh" and "/ja" are languages. Any other single segment that is not a page is a wrong address.
  beforeLoad: ({ params }) => {
    if (!isLocalePrefix(params.locale)) throw notFound();
  },
  component: Outlet,
});
