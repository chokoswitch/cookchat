import { useRouterState } from "@tanstack/react-router";
import { useEffect } from "react";

import { FirebaseProvider, useFirebase } from "../hooks/firebase";
import { FrontendServiceProvider } from "../hooks/rpc";
import { localizeHref, localizeUrl } from "../paraglide/runtime";

function Authorizer({ children }: { children: React.ReactNode }) {
  const firebase = useFirebase();
  const location = useRouterState({
    select: (state) => state.location,
  });

  useEffect(() => {
    if (!firebase?.userResolved) {
      return;
    }

    const isLogin =
      location.pathname === "/login" || location.pathname === "/login/";
    // Hosting serves /login without COOP/COEP so Firebase's auth iframe can
    // load. Crossing that boundary requires a new document to change policy.
    if (isLogin) {
      if (firebase.user) {
        const next = new URLSearchParams(location.searchStr).get("next");
        const destination = next?.startsWith("/")
          ? URL.parse(next, window.location.origin)
          : null;
        window.location.replace(
          destination?.origin === window.location.origin
            ? localizeUrl(destination).href
            : localizeHref("/"),
        );
        return;
      }
    } else if (!firebase.user) {
      const search = new URLSearchParams({ next: location.href });
      window.location.replace(`${localizeHref("/login")}?${search}`);
      return;
    }
  }, [firebase, location.href, location.pathname, location.searchStr]);

  return <div>{children}</div>;
}

export default function Wrapper({ children }: { children: React.ReactNode }) {
  return (
    <FirebaseProvider>
      <Authorizer>
        <FrontendServiceProvider>{children}</FrontendServiceProvider>
      </Authorizer>
    </FirebaseProvider>
  );
}
