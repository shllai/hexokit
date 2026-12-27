import type { PendingClipboardRequest } from "@/lib/hexomux/clipboard-consent";

export interface ClipboardConsentBarProps {
  request: PendingClipboardRequest;
  onAllowOnce: () => void;
  onAlwaysAllow: () => void;
  onDeny: () => void;
}

export function ClipboardConsentBar({
  request,
  onAllowOnce,
  onAlwaysAllow,
  onDeny,
}: ClipboardConsentBarProps) {
  return (
    <div
      role="alertdialog"
      aria-label="Clipboard write permission"
      data-testid="grid-clipboard-consent-bar"
      className="flex flex-wrap items-center gap-2 px-2.5 py-1.5 border-b border-border bg-bg-card text-xs font-mono text-text-primary shrink-0"
    >
      <span className="text-accent-amber font-medium shrink-0">OSC 52</span>
      <span className="text-text-secondary">
        Terminal wants to copy <strong className="text-text-primary">{request.byteLength}</strong> bytes to clipboard
      </span>
      {request.preview && (
        <code
          data-testid="grid-clipboard-preview"
          className="px-1.5 py-0.5 rounded bg-bg-inset border border-border text-text-secondary max-w-[240px] truncate"
        >
          {request.preview}
        </code>
      )}
      <div className="ml-auto flex items-center gap-1.5">
        <button
          type="button"
          data-testid="grid-clipboard-allow-once"
          onClick={onAllowOnce}
          className="px-2 py-1 rounded border border-accent-green/60 text-accent-green hover:bg-bg-inset transition-colors"
        >
          Allow once
        </button>
        <button
          type="button"
          data-testid="grid-clipboard-always-allow"
          onClick={onAlwaysAllow}
          className="px-2 py-1 rounded border border-border text-text-primary hover:bg-bg-inset transition-colors"
        >
          Always allow
        </button>
        <button
          type="button"
          data-testid="grid-clipboard-deny"
          onClick={onDeny}
          className="px-2 py-1 rounded border border-border text-text-secondary hover:text-signal-red hover:bg-bg-inset transition-colors"
        >
          Deny
        </button>
      </div>
    </div>
  );
}
