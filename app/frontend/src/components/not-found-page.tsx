import { useSignalTopBarNotFound } from "@/contexts/top-bar-slot-context";

export function NotFoundPage() {
  // Signal the persistent `RootTopBar` to force its minimal `host`-like
  // fallback mode while this page renders. Route params alone can't distinguish
  // a not-found from a real route: TanStack Router's fuzzy not-found handling
  // retains partially-matched params, so without this signal the bar would
  // derive a parametric mode over the not-found body.
  useSignalTopBarNotFound();
  return (
    <div className="flex flex-col items-center justify-center h-full gap-4 bg-bg-primary">
      <h1 className="text-xl text-text-primary">Page not found</h1>
      <a href="/" className="text-accent hover:underline">
        Go to workspace list
      </a>
    </div>
  );
}
