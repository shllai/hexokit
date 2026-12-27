import {
  CellAttr,
  CellContentKind,
  CellWidth,
  DEFAULT_CELL_STYLE,
  DEFAULT_COLOR,
  DEFAULT_MAX_FRAME_PAYLOAD_LEN,
  ErrorCode,
  FRAGMENT_HEADER_LEN,
  FRAME_HEADER_LEN,
  FrameFlag,
  GRID_BIN_KIND_SCROLLBACK,
  GRID_BIN_KIND_SNAPSHOT,
  GRID_BIN_KIND_UPDATE,
  MAX_ARGV_COUNT,
  MAX_ARG_STR_LEN,
  MAX_COMM_LEN,
  MAX_ENV_COUNT,
  MAX_ERROR_MSG_LEN,
  MAX_FRAGMENT_COUNT,
  MAX_FRAME_PAYLOAD_LEN,
  MAX_GRAPHEME_BYTES,
  MAX_GRID_COLS,
  MAX_GRID_ROWS,
  MAX_HYPERLINK_PARAM_LEN,
  MAX_HYPERLINK_URI_LEN,
  MAX_INFLIGHT_FRAGMENT_STREAMS,
  MAX_LABELS_COUNT,
  MAX_LABEL_KEY_LEN,
  MAX_LABEL_VAL_LEN,
  MAX_PASTE_LEN,
  MAX_PEER_NAME_LEN,
  MAX_REASSEMBLED_MESSAGE_LEN,
  MAX_SCROLLBACK_PAGE_ROWS,
  MAX_TERMINAL_LIST_LEN,
  MAX_TEXT_INPUT_LEN,
  MAX_TITLE_LEN,
  Opcode,
  PROTOCOL_MAGIC,
  PROTOCOL_VERSION_V1,
  RowFlag,
  ScrollbackPageFlag,
  type CellStyle,
  type ClipboardTarget,
  type Color,
  type CursorShape,
  type CursorState,
  type DirtyRow,
  type GridCell,
  type GridRow,
  type GridSnapshotMsg,
  type GridUpdateMsg,
  type GridWsBinaryFrame,
  type MouseButton,
  type MouseEventKind,
  type MouseTrackingMode,
  type ProgressStateName,
  type ScreenBuffer,
  type ScrollbackAnchor,
  type ScrollbackPageMsg,
  type StreamPriority,
  type TerminalEventBody,
  type TerminalInfo,
  type TerminalRef,
  type TerminalState,
  type TerminalStateKind,
} from "./types";

export type DecodeErrorCode =
  | "invalid_magic"
  | "unsupported_version"
  | "non_zero_reserved"
  | "invalid_flags"
  | "frame_too_large"
  | "message_too_large"
  | "unknown_opcode"
  | "unexpected_eof"
  | "trailing_bytes"
  | "invalid_utf8"
  | "invalid_value"
  | "limit_exceeded"
  | "fragment_error";

export class HexomuxDecodeError extends Error {
  readonly code: DecodeErrorCode;

  constructor(code: DecodeErrorCode, message: string) {
    super(message);
    this.name = "HexomuxDecodeError";
    this.code = code;
  }
}

const utf8Decoder = new TextDecoder("utf-8", { fatal: true });

export function validateGridDims(cols: number, rows: number): void {
  if (cols <= 0 || cols > MAX_GRID_COLS) {
    throw new HexomuxDecodeError("invalid_value", `cols ${cols} outside 1..=${MAX_GRID_COLS}`);
  }
  if (rows <= 0 || rows > MAX_GRID_ROWS) {
    throw new HexomuxDecodeError("invalid_value", `rows ${rows} outside 1..=${MAX_GRID_ROWS}`);
  }
}

function decodeUnicodeScalar(field: string, scalar: number): number {
  if (scalar > 0x10ffff || (scalar >= 0xd800 && scalar <= 0xdfff)) {
    throw new HexomuxDecodeError(
      "invalid_value",
      `invalid Unicode scalar 0x${scalar.toString(16)} for ${field}`,
    );
  }
  return scalar;
}

export class WireReader {
  private readonly bytes: Uint8Array;
  private readonly view: DataView;
  private pos = 0;

  constructor(buf: Uint8Array) {
    this.bytes = buf;
    this.view = new DataView(buf.buffer, buf.byteOffset, buf.byteLength);
  }

  get offset(): number {
    return this.pos;
  }

  remaining(): number {
    return Math.max(0, this.bytes.byteLength - this.pos);
  }

  finish(): void {
    const rem = this.remaining();
    if (rem !== 0) {
      throw new HexomuxDecodeError("trailing_bytes", `${rem} trailing bytes remaining`);
    }
  }

  readExact(n: number): Uint8Array {
    if (n < 0 || n > this.remaining()) {
      throw new HexomuxDecodeError("unexpected_eof", `unexpected end of buffer (need ${n}, have ${this.remaining()})`);
    }
    const slice = this.bytes.subarray(this.pos, this.pos + n);
    this.pos += n;
    return slice;
  }

  readUint8(): number {
    if (this.remaining() < 1) {
      throw new HexomuxDecodeError("unexpected_eof", "unexpected EOF reading u8");
    }
    const v = this.view.getUint8(this.pos);
    this.pos += 1;
    return v;
  }

  readBool(field: string): boolean {
    const v = this.readUint8();
    if (v === 0) return false;
    if (v === 1) return true;
    throw new HexomuxDecodeError("invalid_value", `${field} expected boolean 0 or 1, got ${v}`);
  }

  readUint16(): number {
    if (this.remaining() < 2) {
      throw new HexomuxDecodeError("unexpected_eof", "unexpected EOF reading u16");
    }
    const v = this.view.getUint16(this.pos, true);
    this.pos += 2;
    return v;
  }

  readUint32(): number {
    if (this.remaining() < 4) {
      throw new HexomuxDecodeError("unexpected_eof", "unexpected EOF reading u32");
    }
    const v = this.view.getUint32(this.pos, true);
    this.pos += 4;
    return v;
  }

  readInt32(): number {
    if (this.remaining() < 4) {
      throw new HexomuxDecodeError("unexpected_eof", "unexpected EOF reading i32");
    }
    const v = this.view.getInt32(this.pos, true);
    this.pos += 4;
    return v;
  }

  readUint64(): bigint {
    if (this.remaining() < 8) {
      throw new HexomuxDecodeError("unexpected_eof", "unexpected EOF reading u64");
    }
    const v = this.view.getBigUint64(this.pos, true);
    this.pos += 8;
    return v;
  }

  readBytesU32(field: string, maxLen: number): Uint8Array {
    const n = this.readUint32();
    if (n > maxLen) {
      throw new HexomuxDecodeError("limit_exceeded", `${field} length ${n} exceeds max ${maxLen}`);
    }
    const raw = this.readExact(n);
    return raw.slice();
  }

  readStrU16(field: string, maxLen: number): string {
    const n = this.readUint16();
    if (n > maxLen) {
      throw new HexomuxDecodeError("limit_exceeded", `${field} length ${n} exceeds max ${maxLen}`);
    }
    const raw = this.readExact(n);
    try {
      return utf8Decoder.decode(raw);
    } catch {
      throw new HexomuxDecodeError("invalid_utf8", `${field} contains invalid UTF-8`);
    }
  }

  readStrU32(field: string, maxLen: number): string {
    const n = this.readUint32();
    if (n > maxLen) {
      throw new HexomuxDecodeError("limit_exceeded", `${field} length ${n} exceeds max ${maxLen}`);
    }
    const raw = this.readExact(n);
    try {
      return utf8Decoder.decode(raw);
    } catch {
      throw new HexomuxDecodeError("invalid_utf8", `${field} contains invalid UTF-8`);
    }
  }

  readOptStrU16(field: string, maxLen: number): string | null {
    const present = this.readBool(field);
    if (!present) return null;
    return this.readStrU16(field, maxLen);
  }
}

// --- Enum Decoders ---

const KNOWN_OPCODES = new Set<number>(Object.values(Opcode));
const KNOWN_ERROR_CODES = new Set<number>(Object.values(ErrorCode));

export function decodeOpcode(raw: number): Opcode {
  if (!KNOWN_OPCODES.has(raw)) {
    throw new HexomuxDecodeError("unknown_opcode", `unknown opcode 0x${raw.toString(16).padStart(4, "0")}`);
  }
  return raw as Opcode;
}

export function decodeErrorCode(raw: number): ErrorCode {
  if (!KNOWN_ERROR_CODES.has(raw)) {
    throw new HexomuxDecodeError("invalid_value", `unknown error code ${raw}`);
  }
  return raw as ErrorCode;
}

function decodePriority(raw: number): StreamPriority {
  switch (raw) {
    case 0:
      return "high";
    case 1:
      return "normal";
    case 2:
      return "low";
    case 3:
      return "paused";
    default:
      throw new HexomuxDecodeError("invalid_value", `unknown priority ${raw}`);
  }
}

function decodeScreenBuffer(raw: number): ScreenBuffer {
  switch (raw) {
    case 0:
      return "normal";
    case 1:
      return "alternate";
    default:
      throw new HexomuxDecodeError("invalid_value", `unknown screen kind ${raw}`);
  }
}

function decodeCursorShape(raw: number): CursorShape {
  switch (raw) {
    case 0:
      return "block";
    case 1:
      return "underline";
    case 2:
      return "bar";
    case 3:
      return "hollowBlock";
    default:
      throw new HexomuxDecodeError("invalid_value", `unknown cursor shape ${raw}`);
  }
}

function decodeTerminalStateKind(raw: number): TerminalStateKind {
  switch (raw) {
    case 0:
      return "running";
    case 1:
      return "exited";
    case 2:
      return "restorable";
    default:
      throw new HexomuxDecodeError("invalid_value", `unknown terminal_state tag ${raw}`);
  }
}

function decodeClipboardTarget(raw: number): ClipboardTarget {
  switch (raw) {
    case 0:
      return "clipboard";
    case 1:
      return "primary";
    case 2:
      return "secondary";
    default:
      throw new HexomuxDecodeError("invalid_value", `unknown clipboard_target ${raw}`);
  }
}

function decodeProgressState(raw: number): ProgressStateName {
  switch (raw) {
    case 0:
      return "hidden";
    case 1:
      return "normal";
    case 2:
      return "error";
    case 3:
      return "indeterminate";
    case 4:
      return "paused";
    default:
      throw new HexomuxDecodeError("invalid_value", `unknown progress_state ${raw}`);
  }
}

function decodeMouseTrackingMode(raw: number): MouseTrackingMode {
  switch (raw) {
    case 0:
      return "off";
    case 1:
      return "x10";
    case 2:
      return "buttonEvent";
    case 3:
      return "anyEvent";
    default:
      throw new HexomuxDecodeError("invalid_value", `unknown mouse_tracking_mode ${raw}`);
  }
}

function decodeMouseEventKind(raw: number): MouseEventKind {
  switch (raw) {
    case 0:
      return "press";
    case 1:
      return "release";
    case 2:
      return "move";
    case 3:
      return "scrollUp";
    case 4:
      return "scrollDown";
    case 5:
      return "scrollLeft";
    case 6:
      return "scrollRight";
    default:
      throw new HexomuxDecodeError("invalid_value", `unknown mouse_event_kind ${raw}`);
  }
}

function decodeMouseButton(r: WireReader): MouseButton {
  const raw = r.readUint8();
  switch (raw) {
    case 0:
      return "none";
    case 1:
      return "left";
    case 2:
      return "middle";
    case 3:
      return "right";
    case 4: {
      const extra = r.readUint8();
      return `extra:${extra}`;
    }
    default:
      throw new HexomuxDecodeError("invalid_value", `unknown mouse_button tag ${raw}`);
  }
}

function decodeTerminalRef(r: WireReader): TerminalRef {
  const terminalId = r.readUint64();
  const incarnation = r.readUint64();
  return { terminalId, incarnation };
}

function decodeTerminalState(r: WireReader): TerminalState {
  const kind = decodeTerminalStateKind(r.readUint8());
  if (kind === "exited") {
    const hasCode = r.readBool("exit_code_present");
    const exitCode = hasCode ? r.readInt32() : null;
    const hasSig = r.readBool("signal_present");
    const signal = hasSig ? r.readUint32() : null;
    return { kind, exitCode, signal };
  }
  return { kind, exitCode: null, signal: null };
}

function decodeTerminalInfo(r: WireReader): TerminalInfo {
  const ref = decodeTerminalRef(r);
  const cols = r.readUint16();
  const rows = r.readUint16();
  validateGridDims(cols, rows);
  const state = decodeTerminalState(r);
  const title = r.readStrU16("title", MAX_TITLE_LEN);
  const createdAtMs = r.readUint64();
  return { ref, cols, rows, state, title, createdAtMs };
}

function decodeCursorState(r: WireReader): CursorState {
  const col = r.readUint16();
  const row = r.readUint16();
  const visible = r.readBool("cursor.visible");
  const shape = decodeCursorShape(r.readUint8());
  const blinking = r.readBool("cursor.blinking");
  return { col, row, visible, shape, blinking };
}

function decodeColor(r: WireReader): Color {
  const tag = r.readUint8();
  switch (tag) {
    case 0:
      return DEFAULT_COLOR;
    case 1: {
      const index = r.readUint8();
      return { kind: "indexed", index };
    }
    case 2: {
      const rgb = r.readExact(3);
      return { kind: "rgb", r: rgb[0], g: rgb[1], b: rgb[2] };
    }
    default:
      throw new HexomuxDecodeError("invalid_value", `unknown color tag ${tag}`);
  }
}

function decodeCellStyle(r: WireReader): CellStyle {
  const fg = decodeColor(r);
  const bg = decodeColor(r);
  const rawAttrs = r.readUint16();
  if ((rawAttrs & CellAttr.WireAttrReservedBit) !== 0) {
    throw new HexomuxDecodeError(
      "invalid_value",
      `reserved bit 15 set in cell attrs 0x${rawAttrs.toString(16).padStart(4, "0")}`,
    );
  }
  const underlineColor =
    (rawAttrs & CellAttr.WireHasUnderlineColor) !== 0 ? decodeColor(r) : DEFAULT_COLOR;
  const hyperlinkId = (rawAttrs & CellAttr.WireHasHyperlink) !== 0 ? r.readUint32() : 0;
  return {
    fg,
    bg,
    underlineColor,
    attrs: rawAttrs & CellAttr.PublicMask,
    hyperlinkId,
  };
}

export function decodeGridRow(expectedCols: number, r: WireReader): GridRow {
  const flags = r.readUint8();
  if ((flags & ~RowFlag.KnownMask) !== 0) {
    throw new HexomuxDecodeError("invalid_value", `unknown row flags 0x${flags.toString(16).padStart(2, "0")}`);
  }
  const entryCount = r.readUint16();
  const cells: GridCell[] = new Array<GridCell>(expectedCols);
  let cellIdx = 0;
  let prevStyle: CellStyle | null = null;

  for (let i = 0; i < entryCount; i++) {
    const hdr = r.readUint8();
    if ((hdr & 0x80) !== 0) {
      throw new HexomuxDecodeError(
        "invalid_value",
        `reserved bit 7 set in cell_header 0x${hdr.toString(16).padStart(2, "0")}`,
      );
    }
    const width = (hdr & 0x03) as CellWidth;
    const contentKind = ((hdr >> 2) & 0x03) as CellContentKind;
    const reusePrev = (hdr & (1 << 4)) !== 0;
    const defaultStyle = (hdr & (1 << 5)) !== 0;
    const hasRepeat = (hdr & (1 << 6)) !== 0;

    if (reusePrev && defaultStyle) {
      throw new HexomuxDecodeError("invalid_value", "reuse_prev_style and default_style cannot both be set");
    }

    let repeat = 1;
    if (hasRepeat) {
      repeat = r.readUint16();
      if (repeat === 0) {
        throw new HexomuxDecodeError("invalid_value", "cell repeat count must be >= 1");
      }
    }

    if (cellIdx + repeat > expectedCols) {
      throw new HexomuxDecodeError(
        "invalid_value",
        `decoded cells ${cellIdx + repeat} exceed row width ${expectedCols}`,
      );
    }

    let style: CellStyle;
    if (reusePrev) {
      if (prevStyle === null) {
        throw new HexomuxDecodeError("invalid_value", `reuse_prev_style set on first run (idx ${i})`);
      }
      style = prevStyle;
    } else if (defaultStyle) {
      style = DEFAULT_CELL_STYLE;
    } else {
      style = decodeCellStyle(r);
    }
    prevStyle = style;

    let charCode = 0;
    let grapheme = "";
    switch (contentKind) {
      case CellContentKind.Empty:
        break;
      case CellContentKind.ASCII: {
        const b = r.readUint8();
        if (b >= 0x80) {
          throw new HexomuxDecodeError("invalid_value", `non-ASCII byte 0x${b.toString(16)} in cell.ascii`);
        }
        charCode = b;
        break;
      }
      case CellContentKind.Rune: {
        charCode = decodeUnicodeScalar("cell.char", r.readUint32());
        break;
      }
      case CellContentKind.Grapheme: {
        const n = r.readUint8();
        if (n === 0 || n > MAX_GRAPHEME_BYTES) {
          throw new HexomuxDecodeError(
            "limit_exceeded",
            `cell.grapheme length ${n} outside 1..=${MAX_GRAPHEME_BYTES}`,
          );
        }
        const raw = r.readExact(n);
        try {
          grapheme = utf8Decoder.decode(raw);
        } catch {
          throw new HexomuxDecodeError("invalid_utf8", "cell.grapheme contains invalid UTF-8");
        }
        break;
      }
    }

    const cell: GridCell = { contentKind, charCode, grapheme, width, style };
    for (let rIdx = 0; rIdx < repeat; rIdx++) {
      cells[cellIdx++] = cell;
    }
  }

  if (cellIdx !== expectedCols) {
    throw new HexomuxDecodeError("invalid_value", `decoded ${cellIdx} cells, expected ${expectedCols}`);
  }
  return { flags, cells };
}

// --- Primary Grid & Scrollback Payload Decoders ---

export function decodeGridSnapshot(r: WireReader): GridSnapshotMsg {
  const ref = decodeTerminalRef(r);
  const frameSeq = r.readUint64();
  if (frameSeq === 0n) {
    throw new HexomuxDecodeError("invalid_value", "frame_seq must be >= 1");
  }
  const cols = r.readUint16();
  const rows = r.readUint16();
  validateGridDims(cols, rows);
  const screen = decodeScreenBuffer(r.readUint8());
  const cursor = decodeCursorState(r);
  const modes = r.readUint32();
  const title = r.readStrU16("title", MAX_TITLE_LEN);
  const scrollbackLines = r.readUint32();
  const rowsData: GridRow[] = new Array<GridRow>(rows);
  for (let i = 0; i < rows; i++) {
    rowsData[i] = decodeGridRow(cols, r);
  }
  return {
    opcode: Opcode.GridSnapshot,
    ref,
    frameSeq,
    cols,
    rows,
    screen,
    cursor,
    modes,
    title,
    scrollbackLines,
    rowsData,
  };
}

export function decodeGridUpdate(r: WireReader): GridUpdateMsg {
  const ref = decodeTerminalRef(r);
  const baseSeq = r.readUint64();
  const frameSeq = r.readUint64();
  if (baseSeq === 0n || frameSeq <= baseSeq) {
    throw new HexomuxDecodeError(
      "invalid_value",
      `grid update requires 1 <= base_seq (${baseSeq}) < frame_seq (${frameSeq})`,
    );
  }
  const cols = r.readUint16();
  const rows = r.readUint16();
  validateGridDims(cols, rows);
  const screen = decodeScreenBuffer(r.readUint8());
  const cursor = decodeCursorState(r);
  const modes = r.readUint32();
  const title = r.readOptStrU16("title", MAX_TITLE_LEN);
  const scrollbackLines = r.readUint32();
  const dirtyCount = r.readUint16();
  if (dirtyCount > rows) {
    throw new HexomuxDecodeError("limit_exceeded", `dirty_rows count ${dirtyCount} > rows ${rows}`);
  }
  const dirtyRows: DirtyRow[] = new Array<DirtyRow>(dirtyCount);
  for (let i = 0; i < dirtyCount; i++) {
    const rowIndex = r.readUint16();
    if (rowIndex >= rows) {
      throw new HexomuxDecodeError("invalid_value", `dirty row_index ${rowIndex} >= rows ${rows}`);
    }
    const row = decodeGridRow(cols, r);
    dirtyRows[i] = { rowIndex, row };
  }
  return {
    opcode: Opcode.GridUpdate,
    ref,
    baseSeq,
    frameSeq,
    cols,
    rows,
    screen,
    cursor,
    modes,
    title,
    scrollbackLines,
    dirtyRows,
  };
}

export function decodeScrollbackPage(r: WireReader): ScrollbackPageMsg {
  const ref = decodeTerminalRef(r);
  const totalLines = r.readUint32();
  const offsetFromBottom = r.readUint32();
  const historyEpoch = r.readUint64();
  if (historyEpoch === 0n) {
    throw new HexomuxDecodeError("invalid_value", "scrollback.history_epoch must be >= 1");
  }
  const earliestLineId = r.readUint64();
  if (earliestLineId === 0n) {
    throw new HexomuxDecodeError("invalid_value", "scrollback.earliest_line_id must be >= 1");
  }
  const firstLineId = r.readUint64();
  const truncatedLines = r.readUint64();
  const flags = r.readUint16();
  if ((flags & ~ScrollbackPageFlag.KnownMask) !== 0) {
    throw new HexomuxDecodeError("invalid_value", `unknown scrollback flags 0x${flags.toString(16).padStart(4, "0")}`);
  }
  const cols = r.readUint16();
  validateGridDims(cols, 1);
  const count = r.readUint16();
  if (count > MAX_SCROLLBACK_PAGE_ROWS) {
    throw new HexomuxDecodeError("limit_exceeded", `scrollback.rows ${count} > ${MAX_SCROLLBACK_PAGE_ROWS}`);
  }
  if (count === 0 && firstLineId !== 0n) {
    throw new HexomuxDecodeError("invalid_value", "scrollback.first_line_id must be 0 when rows is empty");
  }
  if (count > 0 && firstLineId === 0n) {
    throw new HexomuxDecodeError("invalid_value", "scrollback.first_line_id must be >= 1 when rows is non-empty");
  }
  const rows: GridRow[] = new Array<GridRow>(count);
  for (let i = 0; i < count; i++) {
    rows[i] = decodeGridRow(cols, r);
  }
  return {
    opcode: Opcode.ScrollbackPage,
    ref,
    totalLines,
    offsetFromBottom,
    historyEpoch,
    earliestLineId,
    firstLineId,
    truncatedLines,
    flags,
    cols,
    rows,
  };
}

export function decodeGridSnapshotPayload(payload: Uint8Array): GridSnapshotMsg {
  const r = new WireReader(payload);
  const msg = decodeGridSnapshot(r);
  r.finish();
  return msg;
}

export function decodeGridUpdatePayload(payload: Uint8Array): GridUpdateMsg {
  const r = new WireReader(payload);
  const msg = decodeGridUpdate(r);
  r.finish();
  return msg;
}

export function decodeScrollbackPagePayload(payload: Uint8Array): ScrollbackPageMsg {
  const r = new WireReader(payload);
  const msg = decodeScrollbackPage(r);
  r.finish();
  return msg;
}

// --- /ws/grid/terminals Binary Envelope Decoder ---

export function decodeWsBinaryFrame(buf: ArrayBuffer | Uint8Array): GridWsBinaryFrame {
  const bytes = buf instanceof Uint8Array ? buf : new Uint8Array(buf);
  if (bytes.byteLength < 5) {
    throw new HexomuxDecodeError("unexpected_eof", `ws binary frame too short (${bytes.byteLength} bytes)`);
  }
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  const streamId = view.getUint32(0, false);
  const kind = bytes[4];
  if (kind === GRID_BIN_KIND_SNAPSHOT) {
    return {
      kind,
      streamId,
      snapshot: decodeGridSnapshotPayload(bytes.subarray(5)),
    };
  }
  if (kind === GRID_BIN_KIND_UPDATE) {
    return {
      kind,
      streamId,
      update: decodeGridUpdatePayload(bytes.subarray(5)),
    };
  }
  if (kind === GRID_BIN_KIND_SCROLLBACK) {
    if (bytes.byteLength < 9) {
      throw new HexomuxDecodeError("unexpected_eof", "scrollback ws binary frame missing reqId");
    }
    const reqId = view.getUint32(5, false);
    return {
      kind,
      streamId,
      reqId,
      page: decodeScrollbackPagePayload(bytes.subarray(9)),
    };
  }
  throw new HexomuxDecodeError("invalid_value", `unknown ws binary frame kind ${kind}`);
}

// --- Full HMXP v1 Framing, Reassembly, and Message Decoding (for .hmx streams & conformance tests) ---

export interface FrameHeader {
  version: number;
  opcode: number;
  flags: number;
  requestId: number;
  payloadLen: number;
}

export interface WireFrame {
  header: FrameHeader;
  payload: Uint8Array;
}

export function decodeFrameHeader(
  bytes: Uint8Array,
  maxFramePayload = DEFAULT_MAX_FRAME_PAYLOAD_LEN,
): FrameHeader {
  if (bytes.byteLength < FRAME_HEADER_LEN) {
    throw new HexomuxDecodeError("unexpected_eof", "frame header shorter than 20 bytes");
  }
  if (
    bytes[0] !== PROTOCOL_MAGIC[0] ||
    bytes[1] !== PROTOCOL_MAGIC[1] ||
    bytes[2] !== PROTOCOL_MAGIC[2] ||
    bytes[3] !== PROTOCOL_MAGIC[3]
  ) {
    throw new HexomuxDecodeError("invalid_magic", "invalid HMXP magic");
  }
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  const version = view.getUint16(4, true);
  if (version !== PROTOCOL_VERSION_V1) {
    throw new HexomuxDecodeError("unsupported_version", `unsupported version ${version}`);
  }
  const opcode = view.getUint16(6, true);
  const flags = view.getUint16(8, true);
  if ((flags & ~FrameFlag.KnownMask) !== 0) {
    throw new HexomuxDecodeError("invalid_flags", `unknown flags 0x${flags.toString(16)}`);
  }
  const fragmented = (flags & FrameFlag.Fragmented) !== 0;
  const first = (flags & FrameFlag.FragmentFirst) !== 0;
  const last = (flags & FrameFlag.FragmentLast) !== 0;
  if (!fragmented && (first || last)) {
    throw new HexomuxDecodeError("invalid_flags", `first/last flags set without Fragmented (0x${flags.toString(16)})`);
  }
  const reserved = view.getUint16(10, true);
  if (reserved !== 0) {
    throw new HexomuxDecodeError("non_zero_reserved", `non-zero reserved field 0x${reserved.toString(16)}`);
  }
  const requestId = view.getUint32(12, true);
  const payloadLen = view.getUint32(16, true);
  const effectiveMax = Math.min(maxFramePayload, MAX_FRAME_PAYLOAD_LEN);
  if (payloadLen > effectiveMax) {
    throw new HexomuxDecodeError("frame_too_large", `payload_len ${payloadLen} > max ${effectiveMax}`);
  }
  return { version, opcode, flags, requestId, payloadLen };
}

export function decodeFrameFromSlice(
  input: Uint8Array,
  maxFramePayload = DEFAULT_MAX_FRAME_PAYLOAD_LEN,
): { frame: WireFrame; bytesConsumed: number } {
  if (input.byteLength < FRAME_HEADER_LEN) {
    throw new HexomuxDecodeError("unexpected_eof", "truncated frame header");
  }
  const header = decodeFrameHeader(input.subarray(0, FRAME_HEADER_LEN), maxFramePayload);
  const total = FRAME_HEADER_LEN + header.payloadLen;
  if (input.byteLength < total) {
    throw new HexomuxDecodeError("unexpected_eof", "truncated frame payload");
  }
  return {
    frame: {
      header,
      payload: input.subarray(FRAME_HEADER_LEN, total),
    },
    bytesConsumed: total,
  };
}

export interface ReassembledMessage {
  opcode: number;
  requestId: number;
  payload: Uint8Array;
}

interface InflightStream {
  opcode: number;
  requestId: number;
  fragmentCount: number;
  nextIndex: number;
  chunks: Uint8Array[];
  totalBytes: number;
}

export class Reassembler {
  private readonly inflight = new Map<number, InflightStream>();

  get inflightCount(): number {
    return this.inflight.size;
  }

  push(frame: WireFrame): ReassembledMessage | null {
    const flags = frame.header.flags;
    if ((flags & ~FrameFlag.KnownMask) !== 0) {
      throw new HexomuxDecodeError("invalid_flags", `invalid flags 0x${flags.toString(16)}`);
    }
    const fragmented = (flags & FrameFlag.Fragmented) !== 0;
    const isFirst = (flags & FrameFlag.FragmentFirst) !== 0;
    const isLast = (flags & FrameFlag.FragmentLast) !== 0;
    if (!fragmented) {
      if (isFirst || isLast) {
        throw new HexomuxDecodeError("invalid_flags", "first/last set without fragmented");
      }
      return {
        opcode: frame.header.opcode,
        requestId: frame.header.requestId,
        payload: frame.payload,
      };
    }

    if (frame.payload.byteLength < FRAGMENT_HEADER_LEN) {
      throw new HexomuxDecodeError("fragment_error", "fragment shorter than 8-byte FragmentHeader");
    }
    const view = new DataView(frame.payload.buffer, frame.payload.byteOffset, FRAGMENT_HEADER_LEN);
    const streamId = view.getUint32(0, true);
    const fragmentIndex = view.getUint16(4, true);
    const fragmentCount = view.getUint16(6, true);
    if (fragmentCount === 0 || fragmentCount > MAX_FRAGMENT_COUNT) {
      throw new HexomuxDecodeError("fragment_error", `invalid fragment_count ${fragmentCount}`);
    }
    if (fragmentIndex >= fragmentCount) {
      throw new HexomuxDecodeError("fragment_error", `fragment_index ${fragmentIndex} >= ${fragmentCount}`);
    }
    if (isFirst !== (fragmentIndex === 0)) {
      throw new HexomuxDecodeError("fragment_error", `FlagFragmentFirst mismatch at index ${fragmentIndex}`);
    }
    if (isLast !== (fragmentIndex + 1 === fragmentCount)) {
      throw new HexomuxDecodeError("fragment_error", `FlagFragmentLast mismatch at index ${fragmentIndex}/${fragmentCount}`);
    }

    const chunk = frame.payload.subarray(FRAGMENT_HEADER_LEN);
    if (fragmentIndex === 0) {
      if (this.inflight.has(streamId)) {
        throw new HexomuxDecodeError("fragment_error", `duplicate stream_id ${streamId}`);
      }
      if (chunk.byteLength > MAX_REASSEMBLED_MESSAGE_LEN) {
        throw new HexomuxDecodeError("message_too_large", `chunk length ${chunk.byteLength} > max`);
      }
      if (fragmentCount === 1) {
        return {
          opcode: frame.header.opcode,
          requestId: frame.header.requestId,
          payload: chunk.slice(),
        };
      }
      if (this.inflight.size >= MAX_INFLIGHT_FRAGMENT_STREAMS) {
        throw new HexomuxDecodeError("fragment_error", "exceeded max in-flight fragment streams");
      }
      this.inflight.set(streamId, {
        opcode: frame.header.opcode,
        requestId: frame.header.requestId,
        fragmentCount,
        nextIndex: 1,
        chunks: [chunk],
        totalBytes: chunk.byteLength,
      });
      return null;
    }

    const stream = this.inflight.get(streamId);
    if (!stream) {
      throw new HexomuxDecodeError("fragment_error", `unexpected fragment for unknown stream_id ${streamId}`);
    }
    if (stream.opcode !== frame.header.opcode) {
      this.inflight.delete(streamId);
      throw new HexomuxDecodeError("fragment_error", `opcode mismatch on stream ${streamId}`);
    }
    if (stream.requestId !== frame.header.requestId) {
      this.inflight.delete(streamId);
      throw new HexomuxDecodeError("fragment_error", `request_id mismatch on stream ${streamId}`);
    }
    if (stream.fragmentCount !== fragmentCount) {
      this.inflight.delete(streamId);
      throw new HexomuxDecodeError("fragment_error", `fragment_count mismatch on stream ${streamId}`);
    }
    if (stream.nextIndex !== fragmentIndex) {
      this.inflight.delete(streamId);
      throw new HexomuxDecodeError("fragment_error", `out-of-order fragment on stream ${streamId}`);
    }
    if (stream.totalBytes + chunk.byteLength > MAX_REASSEMBLED_MESSAGE_LEN) {
      this.inflight.delete(streamId);
      throw new HexomuxDecodeError("message_too_large", "reassembled message exceeds maximum");
    }
    stream.chunks.push(chunk);
    stream.totalBytes += chunk.byteLength;
    stream.nextIndex++;

    if (stream.nextIndex === stream.fragmentCount) {
      this.inflight.delete(streamId);
      const out = new Uint8Array(stream.totalBytes);
      let off = 0;
      for (const c of stream.chunks) {
        out.set(c, off);
        off += c.byteLength;
      }
      return {
        opcode: stream.opcode,
        requestId: stream.requestId,
        payload: out,
      };
    }
    return null;
  }
}

export type DecodedHmxpMessage =
  | GridSnapshotMsg
  | GridUpdateMsg
  | ScrollbackPageMsg
  | {
      opcode: typeof Opcode.Hello;
      clientMinVersion: number;
      clientMaxVersion: number;
      capabilities: bigint;
      maxFramePayloadLen: number;
      clientName: string;
    }
  | {
      opcode: typeof Opcode.Welcome;
      negotiatedVersion: number;
      serverCapabilities: bigint;
      negotiatedCapabilities: bigint;
      maxFramePayloadLen: number;
      maxPasteLen: number;
      serverName: string;
      serverInstanceId: bigint;
    }
  | { opcode: typeof Opcode.Ping; nonce: bigint; timestampUs: bigint }
  | { opcode: typeof Opcode.Pong; nonce: bigint; timestampUs: bigint }
  | { opcode: typeof Opcode.Ok }
  | { opcode: typeof Opcode.Error; code: ErrorCode; terminalRef: TerminalRef | null; message: string }
  | { opcode: typeof Opcode.TerminalCreate; cols: number; rows: number; argv: string[]; cwd: string | null; env: Array<{ key: string; val: string }> }
  | { opcode: typeof Opcode.TerminalCreateResponse; info: TerminalInfo }
  | { opcode: typeof Opcode.TerminalList }
  | { opcode: typeof Opcode.TerminalListResponse; terminals: TerminalInfo[] }
  | { opcode: typeof Opcode.TerminalClose; ref: TerminalRef; force: boolean }
  | { opcode: typeof Opcode.TerminalRespawn; ref: TerminalRef; argv: string[]; cwd: string | null; env: Array<{ key: string; val: string }> }
  | { opcode: typeof Opcode.TerminalRespawnResponse; info: TerminalInfo }
  | { opcode: typeof Opcode.TerminalSignal; ref: TerminalRef; signal: number; raw?: number }
  | { opcode: typeof Opcode.TerminalWait; ref: TerminalRef; timeoutMs: number }
  | { opcode: typeof Opcode.TerminalWaitResponse; ref: TerminalRef; status: "running" | "exited" | "timedOut"; exitCode: number | null; signal: number | null }
  | { opcode: typeof Opcode.TerminalStateChanged; ref: TerminalRef; state: TerminalState }
  | { opcode: typeof Opcode.Subscribe; terminalId: bigint; incarnation: bigint | null; priority: StreamPriority; maxFps: number; flags: number }
  | { opcode: typeof Opcode.SubscribeResponse; ref: TerminalRef; priority: StreamPriority; effectiveMaxFps: number }
  | { opcode: typeof Opcode.Unsubscribe; terminalId: bigint }
  | { opcode: typeof Opcode.Resync; ref: TerminalRef; lastSeenSeq: bigint }
  | { opcode: typeof Opcode.SetPriority; terminalId: bigint; priority: StreamPriority; maxFps: number }
  | { opcode: typeof Opcode.InputText; ref: TerminalRef; text: string }
  | { opcode: typeof Opcode.InputKey; ref: TerminalRef; keyKind: number; charCode?: number; fNum?: number; modifiers: number; eventKind: string }
  | { opcode: typeof Opcode.InputPaste; ref: TerminalRef; data: Uint8Array }
  | { opcode: typeof Opcode.InputRaw; ref: TerminalRef; bytes: Uint8Array }
  | { opcode: typeof Opcode.Resize; ref: TerminalRef; cols: number; rows: number; cellWidthPx: number; cellHeightPx: number }
  | { opcode: typeof Opcode.ScrollbackGet; ref: TerminalRef; anchor: ScrollbackAnchor; limit: number }
  | { opcode: typeof Opcode.TerminalEvent; ref: TerminalRef; eventSeq: bigint; event: TerminalEventBody }
  | { opcode: typeof Opcode.InputMouse; ref: TerminalRef; kind: MouseEventKind; button: MouseButton; col: number; row: number; modifiers: number }
  | { opcode: typeof Opcode.InputFocus; ref: TerminalRef; focused: boolean }
  | { opcode: typeof Opcode.TerminalDescribe; terminalId: bigint; incarnation: bigint | null }
  | {
      opcode: typeof Opcode.TerminalDescribeResponse;
      info: TerminalInfo;
      cwd: string;
      shellPid: number | null;
      foregroundPid: number | null;
      foregroundComm: string | null;
      argv: string[];
      labels: Record<string, string>;
      ownerConnected: boolean;
      subscriberCount: number;
    }
  | { opcode: typeof Opcode.TerminalSetLabels; terminalId: bigint; incarnation: bigint | null; replace: boolean; set: Record<string, string>; remove: string[] }
  | { opcode: typeof Opcode.SubscribeLifecycle }
  | { opcode: typeof Opcode.UnsubscribeLifecycle }
  | { opcode: typeof Opcode.LifecycleEvent; seq: bigint; kind: number; info?: TerminalInfo; ref?: TerminalRef; exitCode?: number | null; signal?: number | null; title?: string; cwd?: string };

function decodeSpawnParams(r: WireReader) {
  const argc = r.readUint16();
  if (argc > MAX_ARGV_COUNT) {
    throw new HexomuxDecodeError("limit_exceeded", `argv count ${argc} > ${MAX_ARGV_COUNT}`);
  }
  const argv: string[] = [];
  for (let i = 0; i < argc; i++) argv.push(r.readStrU16("argv[]", MAX_ARG_STR_LEN));
  const cwd = r.readOptStrU16("cwd", MAX_ARG_STR_LEN);
  const envc = r.readUint16();
  if (envc > MAX_ENV_COUNT) {
    throw new HexomuxDecodeError("limit_exceeded", `env count ${envc} > ${MAX_ENV_COUNT}`);
  }
  const env: Array<{ key: string; val: string }> = [];
  for (let i = 0; i < envc; i++) {
    env.push({
      key: r.readStrU16("env.key", MAX_ARG_STR_LEN),
      val: r.readStrU16("env.val", MAX_ARG_STR_LEN),
    });
  }
  return { argv, cwd, env };
}

function decodeLabelsMap(r: WireReader): Record<string, string> {
  const count = r.readUint16();
  if (count > MAX_LABELS_COUNT) {
    throw new HexomuxDecodeError("limit_exceeded", `labels count ${count} > ${MAX_LABELS_COUNT}`);
  }
  const labels: Record<string, string> = {};
  for (let i = 0; i < count; i++) {
    const k = r.readStrU16("labels.key", MAX_LABEL_KEY_LEN);
    if (!k) throw new HexomuxDecodeError("invalid_value", "label key must be non-empty");
    labels[k] = r.readStrU16("labels.val", MAX_LABEL_VAL_LEN);
  }
  return labels;
}

function toBase64(bytes: Uint8Array): string {
  let bin = "";
  for (let i = 0; i < bytes.length; i++) {
    bin += String.fromCharCode(bytes[i]);
  }
  return btoa(bin);
}

function decodeTerminalEventBody(r: WireReader): TerminalEventBody {
  const kind = r.readUint8();
  switch (kind) {
    case 1:
      return { type: "bell" };
    case 2: {
      const target = decodeClipboardTarget(r.readUint8());
      const data = r.readBytesU32("clipboard.data", MAX_PASTE_LEN);
      return { type: "clipboardSet", target, dataBase64: toBase64(data) };
    }
    case 3: {
      const state = decodeProgressState(r.readUint8());
      const percent = r.readUint8();
      if (percent > 100) {
        throw new HexomuxDecodeError("invalid_value", `progress.percent ${percent} > 100`);
      }
      return { type: "progress", state, percent };
    }
    case 4: {
      const hyperlinkId = r.readUint32();
      if (hyperlinkId === 0) {
        throw new HexomuxDecodeError("invalid_value", "hyperlink_id must be non-zero");
      }
      const uri = r.readStrU16("hyperlink.uri", MAX_HYPERLINK_URI_LEN);
      const idParam = r.readOptStrU16("hyperlink.id_param", MAX_HYPERLINK_PARAM_LEN);
      return idParam !== null
        ? { type: "hyperlinkDefine", hyperlinkId, uri, idParam }
        : { type: "hyperlinkDefine", hyperlinkId, uri };
    }
    case 5: {
      const focused = r.readBool("focus.focused");
      return { type: "focusChanged", focused };
    }
    case 6: {
      const tracking = decodeMouseTrackingMode(r.readUint8());
      const sgrEncoding = r.readBool("mouse.sgr_encoding");
      return { type: "mouseModeChanged", tracking, sgrEncoding };
    }
    case 7: {
      const ownerConnected = r.readBool("ownership.owner_connected");
      const isOwner = r.readBool("ownership.is_owner");
      if (isOwner && !ownerConnected) {
        throw new HexomuxDecodeError("invalid_value", "is_owner cannot be true when owner_connected is false");
      }
      return { type: "ownershipChanged", ownerConnected, isOwner };
    }
    default:
      throw new HexomuxDecodeError("invalid_value", `unknown terminal_event tag ${kind}`);
  }
}

export function decodeMessage(opcodeRaw: number, payload: Uint8Array): DecodedHmxpMessage {
  const opcode = decodeOpcode(opcodeRaw);
  const r = new WireReader(payload);
  let msg: DecodedHmxpMessage;

  switch (opcode) {
    case Opcode.Hello:
      msg = {
        opcode,
        clientMinVersion: r.readUint16(),
        clientMaxVersion: r.readUint16(),
        capabilities: r.readUint64(),
        maxFramePayloadLen: r.readUint32(),
        clientName: r.readStrU16("client_name", MAX_PEER_NAME_LEN),
      };
      break;
    case Opcode.Welcome:
      msg = {
        opcode,
        negotiatedVersion: r.readUint16(),
        serverCapabilities: r.readUint64(),
        negotiatedCapabilities: r.readUint64(),
        maxFramePayloadLen: r.readUint32(),
        maxPasteLen: r.readUint32(),
        serverName: r.readStrU16("server_name", MAX_PEER_NAME_LEN),
        serverInstanceId: r.readUint64(),
      };
      break;
    case Opcode.Ping:
      msg = { opcode, nonce: r.readUint64(), timestampUs: r.readUint64() };
      break;
    case Opcode.Pong:
      msg = { opcode, nonce: r.readUint64(), timestampUs: r.readUint64() };
      break;
    case Opcode.Ok:
      msg = { opcode };
      break;
    case Opcode.Error: {
      const code = decodeErrorCode(r.readUint16());
      const hasRef = r.readBool("error.has_terminal_ref");
      const terminalRef = hasRef ? decodeTerminalRef(r) : null;
      const message = r.readStrU16("error.message", MAX_ERROR_MSG_LEN);
      msg = { opcode, code, terminalRef, message };
      break;
    }
    case Opcode.TerminalCreate: {
      const cols = r.readUint16();
      const rows = r.readUint16();
      validateGridDims(cols, rows);
      const sp = decodeSpawnParams(r);
      msg = { opcode, cols, rows, ...sp };
      break;
    }
    case Opcode.TerminalCreateResponse:
      msg = { opcode, info: decodeTerminalInfo(r) };
      break;
    case Opcode.TerminalList:
      msg = { opcode };
      break;
    case Opcode.TerminalListResponse: {
      const count = r.readUint32();
      if (count > MAX_TERMINAL_LIST_LEN) {
        throw new HexomuxDecodeError("limit_exceeded", `terminals count ${count} > ${MAX_TERMINAL_LIST_LEN}`);
      }
      const terminals: TerminalInfo[] = [];
      for (let i = 0; i < count; i++) terminals.push(decodeTerminalInfo(r));
      msg = { opcode, terminals };
      break;
    }
    case Opcode.TerminalClose:
      msg = { opcode, ref: decodeTerminalRef(r), force: r.readBool("close.force") };
      break;
    case Opcode.TerminalRespawn: {
      const ref = decodeTerminalRef(r);
      const sp = decodeSpawnParams(r);
      msg = { opcode, ref, ...sp };
      break;
    }
    case Opcode.TerminalRespawnResponse:
      msg = { opcode, info: decodeTerminalInfo(r) };
      break;
    case Opcode.TerminalSignal: {
      const ref = decodeTerminalRef(r);
      const signal = r.readUint8();
      if (!((signal >= 1 && signal <= 9) || signal === 255)) {
        throw new HexomuxDecodeError("invalid_value", `unknown signal tag ${signal}`);
      }
      const raw = signal === 255 ? r.readUint32() : undefined;
      msg = { opcode, ref, signal, raw };
      break;
    }
    case Opcode.TerminalWait:
      msg = { opcode, ref: decodeTerminalRef(r), timeoutMs: r.readUint32() };
      break;
    case Opcode.TerminalWaitResponse: {
      const ref = decodeTerminalRef(r);
      const tag = r.readUint8();
      if (tag === 0) msg = { opcode, ref, status: "running", exitCode: null, signal: null };
      else if (tag === 2) msg = { opcode, ref, status: "timedOut", exitCode: null, signal: null };
      else if (tag === 1) {
        const exitCode = r.readBool("exit_code_present") ? r.readInt32() : null;
        const signal = r.readBool("signal_present") ? r.readUint32() : null;
        msg = { opcode, ref, status: "exited", exitCode, signal };
      } else {
        throw new HexomuxDecodeError("invalid_value", `unknown wait_status tag ${tag}`);
      }
      break;
    }
    case Opcode.TerminalStateChanged:
      msg = { opcode, ref: decodeTerminalRef(r), state: decodeTerminalState(r) };
      break;
    case Opcode.Subscribe: {
      const terminalId = r.readUint64();
      const incarnation = r.readBool("subscribe.has_incarnation") ? r.readUint64() : null;
      const priority = decodePriority(r.readUint8());
      const maxFps = r.readUint16();
      const flags = r.readUint16();
      if ((flags & ~0x000f) !== 0) {
        throw new HexomuxDecodeError("invalid_value", `unknown subscribe flags 0x${flags.toString(16)}`);
      }
      msg = { opcode, terminalId, incarnation, priority, maxFps, flags };
      break;
    }
    case Opcode.SubscribeResponse:
      msg = {
        opcode,
        ref: decodeTerminalRef(r),
        priority: decodePriority(r.readUint8()),
        effectiveMaxFps: r.readUint16(),
      };
      break;
    case Opcode.Unsubscribe:
      msg = { opcode, terminalId: r.readUint64() };
      break;
    case Opcode.Resync:
      msg = { opcode, ref: decodeTerminalRef(r), lastSeenSeq: r.readUint64() };
      break;
    case Opcode.SetPriority:
      msg = {
        opcode,
        terminalId: r.readUint64(),
        priority: decodePriority(r.readUint8()),
        maxFps: r.readUint16(),
      };
      break;
    case Opcode.GridSnapshot:
      msg = decodeGridSnapshot(r);
      break;
    case Opcode.GridUpdate:
      msg = decodeGridUpdate(r);
      break;
    case Opcode.InputText:
      msg = {
        opcode,
        ref: decodeTerminalRef(r),
        text: r.readStrU32("input.text", MAX_TEXT_INPUT_LEN),
      };
      break;
    case Opcode.InputKey: {
      const ref = decodeTerminalRef(r);
      const keyKind = r.readUint8();
      if (keyKind < 1 || keyKind > 17) {
        throw new HexomuxDecodeError("invalid_value", `unknown key_code tag ${keyKind}`);
      }
      let charCode: number | undefined;
      let fNum: number | undefined;
      if (keyKind === 1) charCode = decodeUnicodeScalar("key.char", r.readUint32());
      else if (keyKind === 16) {
        fNum = r.readUint8();
        if (fNum === 0 || fNum > 35) {
          throw new HexomuxDecodeError("invalid_value", `function key F${fNum} out of range 1..=35`);
        }
      }
      const modifiers = r.readUint8();
      if ((modifiers & ~0x7f) !== 0) {
        throw new HexomuxDecodeError("invalid_value", `unknown modifier bit 0x${modifiers.toString(16)}`);
      }
      const rawKind = r.readUint8();
      const eventKind = rawKind === 0 ? "press" : rawKind === 1 ? "repeat" : rawKind === 2 ? "release" : null;
      if (!eventKind) {
        throw new HexomuxDecodeError("invalid_value", `unknown key_event_kind ${rawKind}`);
      }
      msg = { opcode, ref, keyKind, charCode, fNum, modifiers, eventKind };
      break;
    }
    case Opcode.InputPaste:
      msg = {
        opcode,
        ref: decodeTerminalRef(r),
        data: r.readBytesU32("input.paste", MAX_PASTE_LEN),
      };
      break;
    case Opcode.InputRaw:
      msg = {
        opcode,
        ref: decodeTerminalRef(r),
        bytes: r.readBytesU32("input.raw", MAX_TEXT_INPUT_LEN),
      };
      break;
    case Opcode.Resize: {
      const ref = decodeTerminalRef(r);
      const cols = r.readUint16();
      const rows = r.readUint16();
      validateGridDims(cols, rows);
      msg = { opcode, ref, cols, rows, cellWidthPx: r.readUint16(), cellHeightPx: r.readUint16() };
      break;
    }
    case Opcode.ScrollbackGet: {
      const ref = decodeTerminalRef(r);
      const anchorTag = r.readUint8();
      let anchor: ScrollbackAnchor;
      if (anchorTag === 0) anchor = { kind: "offsetFromBottom", offset: r.readUint32() };
      else if (anchorTag === 1) {
        const lineId = r.readUint64();
        if (lineId === 0n) throw new HexomuxDecodeError("invalid_value", "before_line_id must be >= 1");
        anchor = { kind: "beforeLineId", lineId };
      } else if (anchorTag === 2) {
        const lineId = r.readUint64();
        if (lineId === 0n) throw new HexomuxDecodeError("invalid_value", "from_line_id must be >= 1");
        anchor = { kind: "fromLineId", lineId };
      } else {
        throw new HexomuxDecodeError("invalid_value", `unknown scrollback.anchor tag ${anchorTag}`);
      }
      const limit = r.readUint16();
      if (limit === 0 || limit > MAX_SCROLLBACK_PAGE_ROWS) {
        throw new HexomuxDecodeError("invalid_value", `scrollback.limit ${limit} outside 1..=${MAX_SCROLLBACK_PAGE_ROWS}`);
      }
      msg = { opcode, ref, anchor, limit };
      break;
    }
    case Opcode.ScrollbackPage:
      msg = decodeScrollbackPage(r);
      break;
    case Opcode.TerminalEvent: {
      const ref = decodeTerminalRef(r);
      const eventSeq = r.readUint64();
      if (eventSeq === 0n) {
        throw new HexomuxDecodeError("invalid_value", "event_seq must be >= 1");
      }
      const event = decodeTerminalEventBody(r);
      msg = { opcode, ref, eventSeq, event };
      break;
    }
    case Opcode.InputMouse: {
      const ref = decodeTerminalRef(r);
      const kind = decodeMouseEventKind(r.readUint8());
      const button = decodeMouseButton(r);
      const col = r.readUint16();
      const row = r.readUint16();
      const modifiers = r.readUint8();
      if ((modifiers & ~0x7f) !== 0) {
        throw new HexomuxDecodeError("invalid_value", `unknown modifier bit 0x${modifiers.toString(16)}`);
      }
      msg = { opcode, ref, kind, button, col, row, modifiers };
      break;
    }
    case Opcode.InputFocus:
      msg = { opcode, ref: decodeTerminalRef(r), focused: r.readBool("focus.focused") };
      break;
    case Opcode.TerminalDescribe:
      msg = {
        opcode,
        terminalId: r.readUint64(),
        incarnation: r.readBool("describe.has_incarnation") ? r.readUint64() : null,
      };
      break;
    case Opcode.TerminalDescribeResponse: {
      const info = decodeTerminalInfo(r);
      const cwd = r.readStrU16("details.cwd", MAX_ARG_STR_LEN);
      const shellPid = r.readBool("details.has_shell_pid") ? r.readUint32() : null;
      const foregroundPid = r.readBool("details.has_foreground_pid") ? r.readUint32() : null;
      const foregroundComm = r.readOptStrU16("details.foreground_comm", MAX_COMM_LEN);
      const argc = r.readUint16();
      if (argc > MAX_ARGV_COUNT) {
        throw new HexomuxDecodeError("limit_exceeded", `details.argv count ${argc} > ${MAX_ARGV_COUNT}`);
      }
      const argv: string[] = [];
      for (let i = 0; i < argc; i++) argv.push(r.readStrU16("details.argv[]", MAX_ARG_STR_LEN));
      const labels = decodeLabelsMap(r);
      const ownerConnected = r.readBool("details.owner_connected");
      const subscriberCount = r.readUint32();
      msg = { opcode, info, cwd, shellPid, foregroundPid, foregroundComm, argv, labels, ownerConnected, subscriberCount };
      break;
    }
    case Opcode.TerminalSetLabels: {
      const terminalId = r.readUint64();
      const incarnation = r.readBool("set_labels.has_incarnation") ? r.readUint64() : null;
      const replace = r.readBool("set_labels.replace");
      const set = decodeLabelsMap(r);
      const removeCount = r.readUint16();
      if (removeCount > MAX_LABELS_COUNT) {
        throw new HexomuxDecodeError("limit_exceeded", `labels.remove count ${removeCount} > ${MAX_LABELS_COUNT}`);
      }
      const remove: string[] = [];
      for (let i = 0; i < removeCount; i++) {
        const k = r.readStrU16("labels.remove[]", MAX_LABEL_KEY_LEN);
        if (!k) throw new HexomuxDecodeError("invalid_value", "labels.remove[] key must be non-empty");
        remove.push(k);
      }
      msg = { opcode, terminalId, incarnation, replace, set, remove };
      break;
    }
    case Opcode.SubscribeLifecycle:
      msg = { opcode };
      break;
    case Opcode.UnsubscribeLifecycle:
      msg = { opcode };
      break;
    case Opcode.LifecycleEvent: {
      const seq = r.readUint64();
      if (seq === 0n) throw new HexomuxDecodeError("invalid_value", "lifecycle.seq must be >= 1");
      const kind = r.readUint8();
      if (kind === 1 || kind === 2) {
        msg = { opcode, seq, kind, info: decodeTerminalInfo(r) };
      } else if (kind === 3) {
        const ref = decodeTerminalRef(r);
        const exitCode = r.readBool("lifecycle.exit_code_present") ? r.readInt32() : null;
        const signal = r.readBool("lifecycle.signal_present") ? r.readUint32() : null;
        msg = { opcode, seq, kind, ref, exitCode, signal };
      } else if (kind === 4) {
        msg = { opcode, seq, kind, ref: decodeTerminalRef(r) };
      } else if (kind === 5) {
        msg = { opcode, seq, kind, ref: decodeTerminalRef(r), title: r.readStrU16("lifecycle.title", MAX_TITLE_LEN) };
      } else if (kind === 6) {
        msg = { opcode, seq, kind, ref: decodeTerminalRef(r), cwd: r.readStrU16("lifecycle.cwd", MAX_ARG_STR_LEN) };
      } else {
        throw new HexomuxDecodeError("invalid_value", `unknown lifecycle_event tag ${kind}`);
      }
      break;
    }
  }

  r.finish();
  return msg;
}

export interface DecodedHmxpStreamResult {
  wireFrameCount: number;
  messages: Array<{ requestId: number; message: DecodedHmxpMessage }>;
}

export function decodeHmxpStream(
  bytes: Uint8Array,
  maxFramePayload = DEFAULT_MAX_FRAME_PAYLOAD_LEN,
): DecodedHmxpStreamResult {
  let offset = 0;
  let wireFrameCount = 0;
  const reassembler = new Reassembler();
  const messages: Array<{ requestId: number; message: DecodedHmxpMessage }> = [];

  while (offset < bytes.byteLength) {
    const { frame, bytesConsumed } = decodeFrameFromSlice(bytes.subarray(offset), maxFramePayload);
    offset += bytesConsumed;
    wireFrameCount++;
    const reassembled = reassembler.push(frame);
    if (reassembled) {
      const message = decodeMessage(reassembled.opcode, reassembled.payload);
      messages.push({ requestId: reassembled.requestId, message });
    }
  }

  if (reassembler.inflightCount !== 0) {
    throw new HexomuxDecodeError(
      "fragment_error",
      `stream ended with ${reassembler.inflightCount} incomplete fragmented messages`,
    );
  }

  return { wireFrameCount, messages };
}

/** Helper to convert a GridRow's cells to a plain string (trimming trailing empty cells). */
export function gridRowToText(row: GridRow): string {
  let lastNonEmpty = -1;
  for (let i = 0; i < row.cells.length; i++) {
    const c = row.cells[i];
    if (c.width === CellWidth.SpacerTail || c.width === CellWidth.SpacerHead) continue;
    if (c.contentKind !== CellContentKind.Empty) {
      lastNonEmpty = i;
    }
  }
  if (lastNonEmpty < 0) return "";
  let out = "";
  for (let i = 0; i <= lastNonEmpty; i++) {
    const c = row.cells[i];
    if (c.width === CellWidth.SpacerTail || c.width === CellWidth.SpacerHead) continue;
    switch (c.contentKind) {
      case CellContentKind.Empty:
        out += " ";
        break;
      case CellContentKind.ASCII:
      case CellContentKind.Rune:
        out += String.fromCodePoint(c.charCode);
        break;
      case CellContentKind.Grapheme:
        out += c.grapheme;
        break;
    }
  }
  return out;
}
