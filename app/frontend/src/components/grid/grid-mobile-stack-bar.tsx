import {
  useCallback,
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type MouseEvent as ReactMouseEvent,
} from "react";
import { Control, controlClass } from "@/components/control";
import { POPOVER_SHELL } from "@/components/controls";
import { Tip, TipGroup } from "@/components/tip";
import {
  useChromeDispatch,
  useOptionalChromeState,
} from "@/contexts/chrome-context";
import { useCoarsePointer } from "@/hooks/use-coarse-pointer";
import { useKeybindings } from "@/hooks/use-keybindings";
import { useModifierState, type ModifierSnapshot } from "@/hooks/use-modifier-state";
import { useOccludes } from "@/hooks/use-occludes";
import {
  isComposeStripFocused,
  subscribeComposeStripFocus,
} from "@/lib/compose-strip-events";
import { surfaceKindMeta } from "@/lib/grid-layout";
import { KeyModifier } from "@/lib/hexomux/types";
import { chordHintFor } from "@/lib/keybindings";
import type { LayoutStackNode, Surface } from "@/types/grid";
import {
  getActiveGridTerminal,
  subscribeActiveGridTerminal,
} from "./surfaces/grid-active-terminal";

export interface GridMobileStackBarProps {
  stacks: LayoutStackNode[];
  focusedStackId: string | null;
  surfaces: Record<string, Surface>;
  onSelectStack: (stackId: string) => void;
  onAddSurface: () => void;
  onCloseActiveSurface: () => void;
}

const FN_KEYS = [
  "F1",
  "F2",
  "F3",
  "F4",
  "F5",
  "F6",
  "F7",
  "F8",
  "F9",
  "F10",
  "F11",
  "F12",
] as const;

const EXT_KEYS: ReadonlyArray<{ label: string; wire: string }> = [
  { label: "PgUp", wire: "PageUp" },
  { label: "PgDn", wire: "PageDown" },
  { label: "Home", wire: "Home" },
  { label: "End", wire: "End" },
  { label: "Ins", wire: "Insert" },
  { label: "Del", wire: "Delete" },
];

const ARROWS: ReadonlyArray<{ label: string; wire: string; glyph: string }> = [
  { label: "Up arrow", wire: "Up", glyph: "↑" },
  { label: "Left arrow", wire: "Left", glyph: "←" },
  { label: "Down arrow", wire: "Down", glyph: "↓" },
  { label: "Right arrow", wire: "Right", glyph: "→" },
];

const preventFocusSteal = (e: ReactMouseEvent) => e.preventDefault();

function toKeyModifiers(snapshot: ModifierSnapshot): number {
  let mod = KeyModifier.None;
  if (snapshot.ctrl) mod |= KeyModifier.Ctrl;
  if (snapshot.alt) mod |= KeyModifier.Alt;
  return mod;
}

function GridMobileComposeChip({
  composeStripEnabled,
  composeChord,
}: {
  composeStripEnabled: boolean;
  composeChord: string | undefined;
}) {
  const { toggleComposeStrip } = useChromeDispatch();
  return (
    <Tip label="Compose" kbd={composeChord} placement="top">
      <button
        type="button"
        onMouseDown={preventFocusSteal}
        onClick={toggleComposeStrip}
        aria-label="Compose"
        aria-pressed={composeStripEnabled}
        data-testid="grid-mobile-compose-toggle"
        className={controlClass({
          variant: "chip",
          pressed: composeStripEnabled,
          className: composeStripEnabled ? undefined : "text-text-secondary",
        })}
      >
        a
        <span className={composeStripEnabled ? "rk-compose-caret" : undefined}>
          {"▏"}
        </span>
      </button>
    </Tip>
  );
}

export function GridMobileStackBar({
  stacks,
  focusedStackId,
  surfaces,
  onSelectStack,
  onAddSurface,
  onCloseActiveSurface,
}: GridMobileStackBarProps) {
  const chrome = useOptionalChromeState();
  const hasComposeSupport =
    chrome !== null && chrome.composeStripEnabled !== undefined;
  const coarse = useCoarsePointer();
  const mods = useModifierState();
  const [fnOpen, setFnOpen] = useState(false);
  const fnRef = useRef<HTMLDivElement>(null);
  useOccludes("transient", fnOpen);

  const { bindings, host } = useKeybindings();
  const composeChord = chordHintFor("compose-toggle", bindings, host.platform);

  const activeTerminal = useSyncExternalStore(
    subscribeActiveGridTerminal,
    getActiveGridTerminal,
    () => null,
  );
  const composeFocused = useSyncExternalStore(
    subscribeComposeStripFocus,
    isComposeStripFocused,
    () => false,
  );

  // Close Fn popup on outside mousedown or Escape.
  useEffect(() => {
    if (!fnOpen) return;
    const handleClick = (e: MouseEvent) => {
      if (fnRef.current && !fnRef.current.contains(e.target as Node)) {
        setFnOpen(false);
      }
    };
    const handleKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setFnOpen(false);
    };
    document.addEventListener("mousedown", handleClick);
    document.addEventListener("keydown", handleKey);
    return () => {
      document.removeEventListener("mousedown", handleClick);
      document.removeEventListener("keydown", handleKey);
    };
  }, [fnOpen]);

  // Armed-modifier capture-phase keydown bridging for coarse pointers; detaches
  // cleanly whenever compose owns focus so typing in compose is never intercepted.
  useEffect(() => {
    if (!coarse || composeFocused || !activeTerminal) return;
    const handleKeyDown = (e: KeyboardEvent) => {
      if (!mods.isArmed()) return;
      if (["Control", "Alt", "Meta", "Shift", "CapsLock"].includes(e.key)) return;
      if (e.metaKey || e.ctrlKey || e.altKey) return;

      const snapshot = mods.consume();
      if (e.key.length === 1) {
        e.preventDefault();
        e.stopPropagation();
        activeTerminal.sendKey(e.key, toKeyModifiers(snapshot), "press");
      }
    };
    document.addEventListener("keydown", handleKeyDown, { capture: true });
    return () =>
      document.removeEventListener("keydown", handleKeyDown, { capture: true });
  }, [activeTerminal, coarse, composeFocused, mods]);

  const sendTerminalKey = useCallback(
    (wireKey: string) => {
      if (!activeTerminal) return;
      const snapshot = mods.consume();
      activeTerminal.sendKey(wireKey, toKeyModifiers(snapshot), "press");
    },
    [activeTerminal, mods],
  );

  if (stacks.length === 0) return null;

  const focusedStack =
    stacks.find((s) => s.id === focusedStackId) ?? stacks[0] ?? null;
  const focusedSurface = focusedStack
    ? (surfaces[focusedStack.active_surface_id] ??
      surfaces[focusedStack.surface_ids[0]])
    : undefined;
  const isTerminalStack = focusedSurface?.kind === "terminal";
  const showTerminalToolbar =
    Boolean(activeTerminal && isTerminalStack) && !(coarse && composeFocused);

  return (
    <div
      data-testid="grid-mobile-stack-bar"
      className="shrink-0 w-full max-w-full border-t-[3px] border-border bg-bg-chrome px-1.5 min-h-[48px] font-mono text-xs"
    >
      <TipGroup>
        <div className="flex items-center gap-1.5 coarse:gap-1 pt-1.5 pb-[var(--bottom-bar-pad,0.375rem)] flex-nowrap">
          {showTerminalToolbar && (
            <div
              role="toolbar"
              aria-label="Terminal keys"
              className="flex items-center gap-1.5 coarse:gap-1 shrink-0"
            >
              <Tip label="Tab" placement="top">
                <button
                  type="button"
                  aria-label="Tab"
                  className={controlClass({
                    variant: "chip",
                    className: "text-text-secondary",
                  })}
                  onMouseDown={preventFocusSteal}
                  onClick={() => sendTerminalKey("Tab")}
                >
                  <kbd aria-hidden="true">{"\u21E5"}</kbd>
                </button>
              </Tip>

              <Tip label="Ctrl" placement="top">
                <button
                  type="button"
                  aria-label="Control"
                  aria-pressed={mods.ctrl}
                  className={controlClass({
                    variant: "chip",
                    pressed: mods.ctrl,
                    className: mods.ctrl ? undefined : "text-text-secondary",
                  })}
                  onMouseDown={preventFocusSteal}
                  onClick={() => mods.toggle("ctrl")}
                >
                  <kbd aria-hidden="true">^</kbd>
                </button>
              </Tip>

              <div ref={fnRef} className="relative">
                <Tip label="Function keys" placement="top">
                  <button
                    type="button"
                    aria-label="Function keys"
                    aria-haspopup="true"
                    aria-expanded={fnOpen}
                    className={controlClass({
                      variant: "chip",
                      pressed: fnOpen,
                      className: fnOpen ? undefined : "text-text-secondary",
                    })}
                    onMouseDown={preventFocusSteal}
                    onClick={() => setFnOpen((v) => !v)}
                  >
                    <kbd aria-hidden="true">F&#x25B4;</kbd>
                  </button>
                </Tip>
                {fnOpen && (
                  <div
                    role="menu"
                    aria-label="Function and navigation keys"
                    data-testid="grid-mobile-fn-menu"
                    className={`absolute bottom-full left-0 mb-1 ${POPOVER_SHELL} min-w-[176px] max-h-[calc(var(--app-height,100vh)-130px)] overflow-y-auto`}
                  >
                    <div className="flex items-center justify-center gap-0.5 px-1">
                      <button
                        type="button"
                        role="menuitemcheckbox"
                        aria-checked={mods.alt}
                        aria-label="Option"
                        className={controlClass({
                          variant: "chip",
                          ringed: true,
                          pressed: mods.alt,
                        })}
                        onMouseDown={preventFocusSteal}
                        onClick={() => mods.toggle("alt")}
                      >
                        <kbd aria-hidden="true">{"\u2325"}</kbd>
                      </button>
                      <div className="w-px h-6 bg-border mx-1" aria-hidden="true" />
                      <div className="flex gap-0.5" role="group" aria-label="Arrow keys">
                        {ARROWS.map((arrow) => (
                          <button
                            key={arrow.wire}
                            type="button"
                            aria-label={arrow.label}
                            className={controlClass({
                              variant: "chip",
                              ringed: true,
                            })}
                            onMouseDown={preventFocusSteal}
                            onClick={() => sendTerminalKey(arrow.wire)}
                          >
                            {arrow.glyph}
                          </button>
                        ))}
                      </div>
                    </div>
                    <div className="border-t border-border my-1" />
                    <div className="grid grid-cols-4 gap-0.5">
                      {FN_KEYS.map((label) => (
                        <button
                          key={label}
                          type="button"
                          role="menuitem"
                          aria-label={label}
                          className={controlClass({
                            variant: "chip",
                            ringed: true,
                          })}
                          onMouseDown={preventFocusSteal}
                          onClick={() => {
                            sendTerminalKey(label);
                            setFnOpen(false);
                          }}
                        >
                          {label}
                        </button>
                      ))}
                    </div>
                    <div className="border-t border-border my-1" />
                    <div className="grid grid-cols-4 gap-0.5">
                      <button
                        type="button"
                        role="menuitem"
                        aria-label="Escape"
                        className={controlClass({
                          variant: "chip",
                          ringed: true,
                        })}
                        onMouseDown={preventFocusSteal}
                        onClick={() => {
                          sendTerminalKey("Escape");
                          setFnOpen(false);
                        }}
                      >
                        Esc
                      </button>
                      {EXT_KEYS.map((ek) => (
                        <button
                          key={ek.label}
                          type="button"
                          role="menuitem"
                          aria-label={ek.label}
                          className={controlClass({
                            variant: "chip",
                            ringed: true,
                          })}
                          onMouseDown={preventFocusSteal}
                          onClick={() => {
                            sendTerminalKey(ek.wire);
                            setFnOpen(false);
                          }}
                        >
                          {ek.label}
                        </button>
                      ))}
                    </div>
                  </div>
                )}
              </div>

              {hasComposeSupport && (
                <GridMobileComposeChip
                  composeStripEnabled={Boolean(chrome?.composeStripEnabled)}
                  composeChord={composeChord}
                />
              )}

              <div className="w-px h-5 bg-border mx-0.5" aria-hidden="true" />
            </div>
          )}

          <div className="flex items-center gap-1 min-w-0 flex-1 overflow-x-auto no-scrollbar">
            {stacks.map((stk, idx) => {
              const activeSfc =
                surfaces[stk.active_surface_id] ?? surfaces[stk.surface_ids[0]];
              const meta = activeSfc ? surfaceKindMeta(activeSfc.kind) : null;
              const title = activeSfc?.title || meta?.label || "Stack";
              const isSelected = stk.id === focusedStackId;

              return (
                <Control
                  key={stk.id}
                  variant="toggle"
                  type="button"
                  pressed={isSelected}
                  base="px-2 py-1 rounded border text-[11px] font-mono shrink-0 min-h-[36px] coarse:min-h-[36px] flex items-center gap-1 whitespace-nowrap"
                  data-testid={`grid-mobile-stack-pill-${idx}`}
                  onClick={() => onSelectStack(stk.id)}
                >
                  <span className="text-[10px] text-text-muted">{idx + 1}:</span>
                  <span
                    className={`truncate ${showTerminalToolbar ? "max-w-[68px]" : "max-w-[120px]"}`}
                  >
                    {title}
                  </span>
                  {stk.surface_ids.length > 1 && (
                    <span className="text-[10px] text-text-muted">
                      ({stk.surface_ids.length})
                    </span>
                  )}
                </Control>
              );
            })}
          </div>

          <div className="flex items-center gap-1 shrink-0">
            <Control
              variant="icon"
              type="button"
              title="Add surface to focused stack"
              aria-label="Add surface"
              data-testid="grid-mobile-add-surface"
              onClick={onAddSurface}
              className="h-[36px] w-[36px] coarse:h-[36px] coarse:w-[36px] text-sm"
            >
              +
            </Control>
            <Control
              variant="icon"
              type="button"
              title="Close active surface"
              aria-label="Close active surface"
              data-testid="grid-mobile-close-surface"
              onClick={onCloseActiveSurface}
              className="h-[36px] w-[36px] coarse:h-[36px] coarse:w-[36px] text-sm"
            >
              ×
            </Control>
          </div>
        </div>
      </TipGroup>
    </div>
  );
}
