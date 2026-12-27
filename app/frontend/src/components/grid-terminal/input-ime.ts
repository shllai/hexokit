export interface ImeAnchorPosition {
  left: number;
  top: number;
}

export function isImeComposingKeyEvent(
  e: Pick<KeyboardEvent, "isComposing" | "keyCode">,
): boolean {
  return Boolean(e.isComposing || e.keyCode === 229);
}

export function computeImeAnchorPosition(
  cursorCol: number,
  cursorRow: number,
  cellWidthCss: number,
  cellHeightCss: number,
  containerWidth: number,
  containerHeight: number,
): ImeAnchorPosition {
  const rawLeft = cursorCol * cellWidthCss;
  const rawTop = cursorRow * cellHeightCss;
  const maxLeft = Math.max(0, containerWidth - cellWidthCss);
  const maxTop = Math.max(0, containerHeight - cellHeightCss);
  return {
    left: Math.max(0, Math.min(rawLeft, maxLeft)),
    top: Math.max(0, Math.min(rawTop, maxTop)),
  };
}

export interface ImeCompositionCallbacks {
  onPreeditChange: (preedit: string) => void;
  onCommit: (text: string) => void;
}

export class ImeCompositionController {
  private composing = false;
  private preedit = "";
  private readonly callbacks: ImeCompositionCallbacks;

  constructor(callbacks: ImeCompositionCallbacks) {
    this.callbacks = callbacks;
  }

  get isComposing(): boolean {
    return this.composing;
  }

  get currentPreedit(): string {
    return this.preedit;
  }

  onCompositionStart(): void {
    this.composing = true;
    this.preedit = "";
    this.callbacks.onPreeditChange("");
  }

  onCompositionUpdate(data: string): void {
    this.composing = true;
    this.preedit = data;
    this.callbacks.onPreeditChange(data);
  }

  onCompositionEnd(data: string, textarea?: HTMLTextAreaElement | null): void {
    const committed = data || this.preedit;
    this.composing = false;
    this.preedit = "";
    this.callbacks.onPreeditChange("");
    if (textarea) {
      textarea.value = "";
    }
    if (committed) {
      this.callbacks.onCommit(committed);
    }
  }

  /**
   * Handles stray direct input into the hidden textarea (e.g., mobile/virtual
   * keyboard insertion that bypassed keydown without firing composition events).
   */
  onDirectInput(textarea: HTMLTextAreaElement): void {
    if (this.composing) return;
    const val = textarea.value;
    if (!val) return;
    textarea.value = "";
    this.callbacks.onCommit(val);
  }

  reset(): void {
    this.composing = false;
    this.preedit = "";
    this.callbacks.onPreeditChange("");
  }
}
