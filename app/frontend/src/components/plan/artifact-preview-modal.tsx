import { useEffect, useId, useRef } from "react";
import { createPortal } from "react-dom";
import { safeHttpUrl } from "@/api/client";
import { controlClass } from "@/components/control";
import { useFocusTrap } from "@/hooks/use-focus-trap";
import { useOccludes } from "@/hooks/use-occludes";
import type { PlanArtifact } from "@/lib/plan-artifacts";

const BTN = `${controlClass({ variant: "wide" })} min-h-[28px] coarse:min-h-[36px] px-2.5 text-[11px]`;

function safeArtifactSrc(artifact: PlanArtifact): string | null {
  const url = artifact.previewUrl.trim();
  if (artifact.sameOrigin) {
    return url.startsWith("/") && !url.startsWith("//") ? url : null;
  }
  return safeHttpUrl(url);
}

export function ArtifactPreviewModal({
  artifact,
  onClose,
}: {
  artifact: PlanArtifact;
  onClose: () => void;
}) {
  const titleId = useId();
  const modalRef = useRef<HTMLDivElement>(null);
  const closeRef = useRef<HTMLButtonElement>(null);
  const openerRef = useRef<HTMLElement | null>(
    typeof document !== "undefined" && document.activeElement instanceof HTMLElement
      ? document.activeElement
      : null,
  );

  useOccludes("modal", true);
  useFocusTrap(modalRef, true, onClose, closeRef);

  useEffect(() => {
    const opener = openerRef.current;
    return () => {
      if (opener && opener.isConnected) {
        opener.focus();
      }
    };
  }, []);

  const src = safeArtifactSrc(artifact);
  const sandbox = artifact.sameOrigin
    ? "allow-scripts allow-same-origin allow-forms allow-popups"
    : "allow-scripts allow-popups";

  const content = (
    <div
      data-testid="artifact-preview-backdrop"
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/65 sm:p-4"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        ref={modalRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        tabIndex={-1}
        data-testid="artifact-preview-modal"
        className="flex h-full w-full flex-col overflow-hidden bg-bg-primary text-xs shadow-2xl outline-none pt-[env(safe-area-inset-top)] pb-[env(safe-area-inset-bottom)] sm:h-[min(86vh,860px)] sm:w-[min(1120px,94vw)] sm:rounded-lg sm:border sm:border-border sm:pt-0 sm:pb-0"
      >
        <header className="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-bg-chrome px-3 py-2 font-mono">
          <div className="flex min-w-0 flex-1 items-center gap-2">
            <h2 id={titleId} className="min-w-0 truncate text-xs font-bold text-text-primary">
              {artifact.displayPath}
            </h2>
            {artifact.sourceKey && (
              <span className="shrink-0 rounded border border-signal-blue/50 bg-bg-inset px-1.5 py-0.5 text-[10px] text-signal-blue">
                from {artifact.sourceKey}
              </span>
            )}
          </div>
          <div className="flex shrink-0 items-center gap-1.5">
            {src && (
              <a
                href={src}
                target="_blank"
                rel="noopener noreferrer"
                className={BTN}
              >
                Open in new tab ↗
              </a>
            )}
            <button
              ref={closeRef}
              type="button"
              aria-label="Close preview"
              onClick={onClose}
              className={BTN}
            >
              ✕ Close
            </button>
          </div>
        </header>
        {src ? (
          <iframe
            title={`Preview ${artifact.label}`}
            src={src}
            sandbox={sandbox}
            className="min-h-0 w-full flex-1 border-0 bg-bg-primary"
          />
        ) : (
          <div className="flex flex-1 items-center justify-center p-6 text-signal-red">
            Blocked unsafe artifact URL.
          </div>
        )}
      </div>
    </div>
  );

  if (typeof document === "undefined") return content;
  return createPortal(content, document.body);
}
