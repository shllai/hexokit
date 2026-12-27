// Frozen HMXP Wire Protocol v1 types, constants, bitflags, and /ws/grid/terminals
// JSON + binary envelope contracts.
// Source of truth: app/backend/internal/hexomux/{types,frame,grid,messages}.go
// and app/backend/api/hexomux_ws.go.

export const PROTOCOL_MAGIC = [0x48, 0x4d, 0x58, 0x50] as const; // "HMXP"
export const PROTOCOL_VERSION_V1 = 1;
export const FRAME_HEADER_LEN = 20;
export const FRAGMENT_HEADER_LEN = 8;

export const MIN_FRAME_PAYLOAD_LEN = 16 * 1024;
export const DEFAULT_MAX_FRAME_PAYLOAD_LEN = 256 * 1024;
export const MAX_FRAME_PAYLOAD_LEN = 1024 * 1024;
export const MAX_REASSEMBLED_MESSAGE_LEN = 8 * 1024 * 1024;
export const MAX_FRAGMENT_COUNT = 64;
export const MAX_INFLIGHT_FRAGMENT_STREAMS = 64;

export const MAX_GRID_COLS = 1024;
export const MAX_GRID_ROWS = 512;
export const MAX_GRAPHEME_BYTES = 64;
export const MAX_PASTE_LEN = 256 * 1024;
export const MAX_TEXT_INPUT_LEN = 64 * 1024;
export const MAX_TITLE_LEN = 512;
export const MAX_PEER_NAME_LEN = 128;
export const MAX_ERROR_MSG_LEN = 1024;
export const MAX_HYPERLINK_URI_LEN = 2048;
export const MAX_HYPERLINK_PARAM_LEN = 256;
export const MAX_SCROLLBACK_PAGE_ROWS = 512;
export const MAX_ARGV_COUNT = 256;
export const MAX_ARG_STR_LEN = 4096;
export const MAX_ENV_COUNT = 256;
export const MAX_TERMINAL_LIST_LEN = 4096;
export const MAX_LABELS_COUNT = 128;
export const MAX_LABEL_KEY_LEN = 128;
export const MAX_LABEL_VAL_LEN = 1024;
export const MAX_COMM_LEN = 256;

// WebSocket binary frame envelope kinds (/ws/grid/terminals)
export const GRID_BIN_KIND_SNAPSHOT = 1 as const;
export const GRID_BIN_KIND_UPDATE = 2 as const;
export const GRID_BIN_KIND_SCROLLBACK = 3 as const;

export const FrameFlag = {
  None: 0,
  Fragmented: 0x0001,
  FragmentFirst: 0x0002,
  FragmentLast: 0x0004,
  KnownMask: 0x0001 | 0x0002 | 0x0004,
} as const;

export const Capability = {
  None: 0n,
  Fragmentation: 1n << 0n,
  Scrollback: 1n << 1n,
  EventsMouse: 1n << 2n,
  EventsFocus: 1n << 3n,
  EventsHyperlinks: 1n << 4n,
  EventsClipboard: 1n << 5n,
  EventsBell: 1n << 6n,
  EventsProgress: 1n << 7n,
  KittyKeyboard: 1n << 8n,
  SynchronizedOutput: 1n << 9n,
  PriorityScheduling: 1n << 10n,
  RestorableState: 1n << 11n,
  TerminalMetadata: 1n << 12n,
  OwnershipTakeover: 1n << 13n,
  LifecycleEvents: 1n << 14n,
} as const;

export const Opcode = {
  Hello: 0x0001,
  Welcome: 0x0002,
  Ping: 0x0003,
  Pong: 0x0004,
  Ok: 0x0005,
  Error: 0x0006,
  TerminalCreate: 0x0101,
  TerminalCreateResponse: 0x0102,
  TerminalList: 0x0103,
  TerminalListResponse: 0x0104,
  TerminalClose: 0x0105,
  TerminalRespawn: 0x0106,
  TerminalRespawnResponse: 0x0107,
  TerminalSignal: 0x0108,
  TerminalWait: 0x0109,
  TerminalWaitResponse: 0x010a,
  TerminalStateChanged: 0x010b,
  Subscribe: 0x0201,
  SubscribeResponse: 0x0202,
  Unsubscribe: 0x0203,
  Resync: 0x0204,
  SetPriority: 0x0205,
  GridSnapshot: 0x0301,
  GridUpdate: 0x0302,
  InputText: 0x0401,
  InputKey: 0x0402,
  InputPaste: 0x0403,
  InputRaw: 0x0404,
  Resize: 0x0405,
  ScrollbackGet: 0x0501,
  ScrollbackPage: 0x0502,
  TerminalEvent: 0x0601,
  InputMouse: 0x0602,
  InputFocus: 0x0603,
  TerminalDescribe: 0x0701,
  TerminalDescribeResponse: 0x0702,
  TerminalSetLabels: 0x0703,
  SubscribeLifecycle: 0x0801,
  UnsubscribeLifecycle: 0x0802,
  LifecycleEvent: 0x0803,
} as const;

export type Opcode = (typeof Opcode)[keyof typeof Opcode];

export const ErrorCode = {
  Internal: 1,
  UnsupportedVersion: 2,
  InvalidFrame: 3,
  InvalidOpcode: 4,
  CapabilityNotNegotiated: 5,
  TerminalNotFound: 6,
  IncarnationMismatch: 7,
  InvalidArgument: 8,
  LimitExceeded: 9,
  TerminalExited: 10,
  ReadOnly: 11,
} as const;

export type ErrorCode = (typeof ErrorCode)[keyof typeof ErrorCode];

export type WireErrorCodeName =
  | "Internal"
  | "UnsupportedVersion"
  | "InvalidFrame"
  | "InvalidOpcode"
  | "CapabilityNotNegotiated"
  | "TerminalNotFound"
  | "IncarnationMismatch"
  | "InvalidArgument"
  | "LimitExceeded"
  | "TerminalExited"
  | "ReadOnly";

export interface TerminalRef {
  terminalId: bigint;
  incarnation: bigint;
}

export type TerminalStateKind = "running" | "exited" | "restorable";

export interface TerminalState {
  kind: TerminalStateKind;
  exitCode: number | null;
  signal: number | null;
}

export interface TerminalInfo {
  ref: TerminalRef;
  cols: number;
  rows: number;
  state: TerminalState;
  title: string;
  createdAtMs: bigint;
}

export type StreamPriority = "high" | "normal" | "low" | "paused";

export type ScreenBuffer = "normal" | "alternate";

export type CursorShape = "block" | "underline" | "bar" | "hollowBlock";

export interface CursorState {
  col: number;
  row: number;
  visible: boolean;
  shape: CursorShape;
  blinking: boolean;
}

export const TerminalMode = {
  None: 0,
  AutoWrap: 1 << 0,
  OriginMode: 1 << 1,
  ApplicationCursorKeys: 1 << 2,
  ApplicationKeypad: 1 << 3,
  BracketedPaste: 1 << 4,
  FocusReporting: 1 << 5,
  MouseX10: 1 << 6,
  MouseButtonEvent: 1 << 7,
  MouseAnyEvent: 1 << 8,
  MouseSGRExt: 1 << 9,
  AltScreen: 1 << 10,
  SynchronizedOutput: 1 << 11,
  ReverseVideo: 1 << 12,
  InsertMode: 1 << 13,
  LinefeedNewline: 1 << 14,
  KittyKeyboardActive: 1 << 15,
} as const;

export const KeyModifier = {
  None: 0,
  Shift: 1 << 0,
  Alt: 1 << 1,
  Ctrl: 1 << 2,
  Super: 1 << 3,
  Meta: 1 << 4,
  CapsLock: 1 << 5,
  NumLock: 1 << 6,
} as const;

export type KeyEventKind = "press" | "repeat" | "release";

export type ClipboardTarget = "clipboard" | "primary" | "secondary";

export type ProgressStateName = "hidden" | "normal" | "error" | "indeterminate" | "paused";

export type MouseTrackingMode = "off" | "x10" | "buttonEvent" | "anyEvent";

export type MouseEventKind =
  | "press"
  | "release"
  | "move"
  | "scrollUp"
  | "scrollDown"
  | "scrollLeft"
  | "scrollRight";

export type MouseButton = "none" | "left" | "middle" | "right" | `extra:${number}`;

export type Color =
  | { kind: "default" }
  | { kind: "indexed"; index: number }
  | { kind: "rgb"; r: number; g: number; b: number };

export const DEFAULT_COLOR: Color = Object.freeze({ kind: "default" });

export const CellAttr = {
  None: 0,
  Bold: 1 << 0,
  Faint: 1 << 1,
  Italic: 1 << 2,
  UnderlineSingle: 1 << 3,
  UnderlineDouble: 1 << 4,
  UnderlineCurly: 1 << 5,
  UnderlineDotted: 1 << 6,
  UnderlineDashed: 1 << 7,
  Blink: 1 << 8,
  Inverse: 1 << 9,
  Invisible: 1 << 10,
  Strikethrough: 1 << 11,
  Overline: 1 << 12,
  WireHasHyperlink: 1 << 13,
  WireHasUnderlineColor: 1 << 14,
  WireAttrReservedBit: 1 << 15,
  PublicMask: (1 << 13) - 1,
} as const;

export interface CellStyle {
  fg: Color;
  bg: Color;
  underlineColor: Color;
  attrs: number;
  hyperlinkId: number;
}

export const DEFAULT_CELL_STYLE: CellStyle = Object.freeze({
  fg: DEFAULT_COLOR,
  bg: DEFAULT_COLOR,
  underlineColor: DEFAULT_COLOR,
  attrs: 0,
  hyperlinkId: 0,
});

export const CellWidth = {
  Normal: 0,
  Wide: 1,
  SpacerTail: 2,
  SpacerHead: 3,
} as const;

export type CellWidth = (typeof CellWidth)[keyof typeof CellWidth];

export const CellContentKind = {
  Empty: 0,
  ASCII: 1,
  Rune: 2,
  Grapheme: 3,
} as const;

export type CellContentKind = (typeof CellContentKind)[keyof typeof CellContentKind];

export interface GridCell {
  contentKind: CellContentKind;
  charCode: number;
  grapheme: string;
  width: CellWidth;
  style: CellStyle;
}

export const RowFlag = {
  None: 0,
  Wrapped: 1 << 0,
  DoubleWidth: 1 << 1,
  DoubleHeightTop: 1 << 2,
  DoubleHeightBot: 1 << 3,
  KnownMask: (1 << 0) | (1 << 1) | (1 << 2) | (1 << 3),
} as const;

export interface GridRow {
  flags: number;
  cells: GridCell[];
}

export interface DirtyRow {
  rowIndex: number;
  row: GridRow;
}

export interface GridSnapshotMsg {
  opcode: typeof Opcode.GridSnapshot;
  ref: TerminalRef;
  frameSeq: bigint;
  cols: number;
  rows: number;
  screen: ScreenBuffer;
  cursor: CursorState;
  modes: number;
  title: string;
  scrollbackLines: number;
  rowsData: GridRow[];
}

export interface GridUpdateMsg {
  opcode: typeof Opcode.GridUpdate;
  ref: TerminalRef;
  baseSeq: bigint;
  frameSeq: bigint;
  cols: number;
  rows: number;
  screen: ScreenBuffer;
  cursor: CursorState;
  modes: number;
  title: string | null;
  scrollbackLines: number;
  dirtyRows: DirtyRow[];
}

export const ScrollbackPageFlag = {
  None: 0,
  HasMoreOlder: 0x0001,
  HistoryTruncated: 0x0002,
  AnchorEvicted: 0x0004,
  AltScreenActive: 0x0008,
  KnownMask: 0x0001 | 0x0002 | 0x0004 | 0x0008,
} as const;

export type ScrollbackAnchor =
  | { kind: "offsetFromBottom"; offset: number }
  | { kind: "beforeLineId"; lineId: bigint }
  | { kind: "fromLineId"; lineId: bigint };

export interface ScrollbackPageMsg {
  opcode: typeof Opcode.ScrollbackPage;
  ref: TerminalRef;
  totalLines: number;
  offsetFromBottom: number;
  historyEpoch: bigint;
  earliestLineId: bigint;
  firstLineId: bigint;
  truncatedLines: bigint;
  flags: number;
  cols: number;
  rows: GridRow[];
}

export type TerminalEventBody =
  | { type: "bell" }
  | { type: "clipboardSet"; target: ClipboardTarget; dataBase64: string }
  | { type: "progress"; state: ProgressStateName; percent: number }
  | { type: "hyperlinkDefine"; hyperlinkId: number; uri: string; idParam?: string }
  | { type: "focusChanged"; focused: boolean }
  | { type: "mouseModeChanged"; tracking: MouseTrackingMode; sgrEncoding: boolean }
  | { type: "ownershipChanged"; ownerConnected: boolean; isOwner: boolean };

// --- /ws/grid/terminals JSON control messages ---

export type GridWsClientControl =
  | {
      op: "subscribe";
      id: number;
      muxId: string;
      terminalId: number;
      incarnation?: number;
      priority?: StreamPriority;
      maxFps?: number;
      readOnly?: boolean;
      takeOwnership?: boolean;
      includeEvents?: boolean;
    }
  | { op: "unsubscribe"; id: number }
  | { op: "resync"; id: number; lastSeenSeq: number }
  | { op: "setPriority"; id: number; priority: StreamPriority; maxFps?: number }
  | { op: "focus"; id: number }
  | { op: "inputText"; id: number; incarnation: number; text: string }
  | {
      op: "inputKey";
      id: number;
      incarnation: number;
      key: string;
      modifiers?: number;
      kind?: KeyEventKind;
    }
  | {
      op: "inputPaste";
      id: number;
      incarnation: number;
      data: string;
      encoding?: "utf8" | "base64";
    }
  | { op: "inputRaw"; id: number; incarnation: number; dataBase64: string }
  | {
      op: "inputMouse";
      id: number;
      incarnation: number;
      kind: MouseEventKind;
      button: MouseButton;
      col: number;
      row: number;
      modifiers?: number;
    }
  | { op: "inputFocus"; id: number; incarnation: number; focused: boolean }
  | {
      op: "resize";
      id: number;
      incarnation: number;
      cols: number;
      rows: number;
      cellWidthPx?: number;
      cellHeightPx?: number;
    }
  | {
      op: "scrollbackGet";
      id: number;
      reqId: number;
      incarnation: number;
      anchor:
        | { kind: "offsetFromBottom"; offset: number }
        | { kind: "beforeLineId"; lineId: number }
        | { kind: "fromLineId"; lineId: number };
      limit: number;
    }
  | { op: "ping"; ts: number };

export type GridWsServerControl =
  | {
      op: "subscribed";
      id: number;
      muxId: string;
      terminalId: number;
      incarnation: number;
      priority: StreamPriority;
      effectiveMaxFps: number;
      isOwner: boolean;
    }
  | {
      op: "unsubscribed";
      id: number;
      code: number;
      reason: string;
    }
  | {
      op: "error";
      id: number;
      reqId?: number;
      code: WireErrorCodeName | string;
      message: string;
    }
  | {
      op: "stateChanged";
      id: number;
      terminalId: number;
      incarnation: number;
      state: TerminalStateKind;
      exitCode: number | null;
      signal: number | null;
    }
  | {
      op: "terminalEvent";
      id: number;
      terminalId: number;
      incarnation: number;
      eventSeq: number;
      event: TerminalEventBody;
    }
  | {
      op: "pong";
      ts: number;
    };

export type GridWsBinaryFrame =
  | { kind: typeof GRID_BIN_KIND_SNAPSHOT; streamId: number; snapshot: GridSnapshotMsg }
  | { kind: typeof GRID_BIN_KIND_UPDATE; streamId: number; update: GridUpdateMsg }
  | { kind: typeof GRID_BIN_KIND_SCROLLBACK; streamId: number; reqId: number; page: ScrollbackPageMsg };
