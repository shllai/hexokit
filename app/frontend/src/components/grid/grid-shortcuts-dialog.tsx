import { Control } from "@/components/control";
import { Dialog } from "@/components/dialog";

const SHORTCUT_ROWS: Array<{ keys: string; description: string }> = [
  { keys: "Cmd/Ctrl+K", description: "Open Command Palette (all Grid actions)" },
  { keys: "Alt+← / Alt+→", description: "Focus previous / next stack" },
  { keys: "Alt+[ / Alt+]", description: "Cycle previous / next surface in focused stack" },
  { keys: "Alt+↑ / Alt+↓", description: "Switch previous / next tab" },
  { keys: "Alt+M", description: "Maximize / restore focused stack" },
  { keys: "Escape", description: "Restore maximized stack" },
  { keys: "Alt+W", description: "Smart close (detach live terminal / close view)" },
  { keys: "Shift+Alt+W", description: "Terminate focused surface (with confirmation)" },
  { keys: "Alt+N", description: "Create new tab" },
  { keys: "Alt+B", description: "Toggle Grid sidebar" },
  { keys: "Shift+Alt+G", description: "Toggle / release GUI Keyboard Capture" },
  { keys: "?", description: "Show this shortcut reference" },
];

export function GridShortcutsDialog({
  open,
  onClose,
}: {
  open: boolean;
  onClose: () => void;
}) {
  if (!open) return null;

  return (
    <Dialog title="Grid Keyboard Shortcuts" onClose={onClose}>
      <div className="space-y-3 font-mono text-xs" data-testid="grid-shortcuts-dialog">
        <div className="divide-y divide-border/70 border border-border rounded bg-bg-inset">
          {SHORTCUT_ROWS.map((row) => (
            <div
              key={row.keys}
              className="flex items-center justify-between gap-3 px-2.5 py-1.5"
            >
              <span className="text-text-secondary">{row.description}</span>
              <kbd className="shrink-0 px-1.5 py-0.5 rounded border border-border bg-bg-card text-[11px] text-text-primary">
                {row.keys}
              </kbd>
            </div>
          ))}
        </div>

        <div className="flex justify-end">
          <Control variant="wide" type="button" onClick={onClose} className="px-3 py-1">
            Close
          </Control>
        </div>
      </div>
    </Dialog>
  );
}
