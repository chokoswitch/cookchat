import {
  createRootRoute,
  HeadContent,
  Outlet,
  Scripts,
  useHydrated,
  useLocation,
} from "@tanstack/react-router";

import Layout from "../layouts/Layout";
import appCss from "../layouts/styles.css?url";
import Wrapper from "../layouts/Wrapper";
import { getLocale } from "../paraglide/runtime";
import redirectLocale from "../redirectLocale.js?raw";

export const Route = createRootRoute({
  beforeLoad: ({ location }) => ({ initialPathname: location.pathname }),
  head: () => ({
    scripts: [{ children: redirectLocale }],
    meta: [
      {
        charSet: "utf-8",
      },
      {
        name: "viewport",
        content: "width=device-width, initial-scale=1",
      },
      {
        title: "Let's Cook!",
      },
    ],
    links: [
      {
        rel: "stylesheet",
        href: appCss,
      },
    ],
  }),
  shellComponent: RootDocument,
  component: AppShell,
});

function RootDocument({ children }: { children: React.ReactNode }) {
  return (
    <html lang={getLocale()}>
      <head>
        <HeadContent />
      </head>
      <body>
        {children}
        <Scripts />
      </body>
    </html>
  );
}

function AppShell() {
  // Firebase serves /_shell for dynamic URLs. Hydrate its header and footer
  // before rendering the title and navigation for the actual route.
  const { initialPathname } = Route.useRouteContext();
  const pathname = useLocation({ select: (location) => location.pathname });
  const hydrated = useHydrated();
  return (
    <Wrapper>
      <Layout path={hydrated ? pathname : initialPathname}>
        <Outlet />
      </Layout>
    </Wrapper>
  );
}
