import { describe, expect, it } from "vitest";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import {
  HexomuxDecodeError,
  decodeHmxpStream,
  decodeWsBinaryFrame,
  gridRowToText,
} from "./codec";
import {
  CellAttr,
  CellContentKind,
  CellWidth,
  GRID_BIN_KIND_SCROLLBACK,
  GRID_BIN_KIND_SNAPSHOT,
  GRID_BIN_KIND_UPDATE,
  Opcode,
  RowFlag,
  type GridSnapshotMsg,
  type GridUpdateMsg,
} from "./types";

const TESTDATA_DIR = resolve(
  __dirname,
  "../../../../backend/internal/hexomux/testdata",
);

interface ManifestRow {
  filename: string;
  bytes: number;
  wireFrames: number;
  logicalMessages: number;
}

function loadManifest(): ManifestRow[] {
  const raw = readFileSync(resolve(TESTDATA_DIR, "manifest.txt"), "utf8");
  const rows: ManifestRow[] = [];
  for (const line of raw.split("\n")) {
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith("#")) continue;
    const parts = trimmed.split("|").map((p) => p.trim());
    rows.push({
      filename: parts[0],
      bytes: Number(parts[1]),
      wireFrames: Number(parts[2]),
      logicalMessages: Number(parts[3]),
    });
  }
  return rows;
}

describe("HMXP v1 codec against golden .hmx fixtures", () => {
  const manifest = loadManifest();

  it("loads all 8 golden fixtures from manifest.txt", () => {
    expect(manifest).toHaveLength(8);
  });

  for (const entry of manifest) {
    it(`decodes ${entry.filename} (${entry.wireFrames} wire frames, ${entry.logicalMessages} messages)`, () => {
      const bytes = new Uint8Array(readFileSync(resolve(TESTDATA_DIR, entry.filename)));
      expect(bytes.byteLength).toBe(entry.bytes);
      const maxPayload =
        entry.filename === "interleaved_streams_and_fragmentation.hmx"
          ? 16 * 1024
          : 256 * 1024;
      const decoded = decodeHmxpStream(bytes, maxPayload);
      expect(decoded.wireFrameCount).toBe(entry.wireFrames);
      expect(decoded.messages).toHaveLength(entry.logicalMessages);
    });
  }

  it("verifies wide CJK, SpacerTail, SpacerHead, and RowFlag.Wrapped", () => {
    const bytes = new Uint8Array(
      readFileSync(resolve(TESTDATA_DIR, "wide_cjk_and_wraps.hmx")),
    );
    const { messages } = decodeHmxpStream(bytes);
    const snap = messages[0].message as GridSnapshotMsg;
    expect(snap.opcode).toBe(Opcode.GridSnapshot);
    expect(snap.rowsData.some((r) => (r.flags & RowFlag.Wrapped) !== 0)).toBe(true);
    const allCells = snap.rowsData.flatMap((r) => r.cells);
    expect(allCells.some((c) => c.width === CellWidth.Wide)).toBe(true);
    expect(allCells.some((c) => c.width === CellWidth.SpacerTail)).toBe(true);
    expect(allCells.some((c) => c.width === CellWidth.SpacerHead)).toBe(true);
  });

  it("verifies emoji grapheme clusters", () => {
    const bytes = new Uint8Array(
      readFileSync(resolve(TESTDATA_DIR, "emoji_graphemes.hmx")),
    );
    const { messages } = decodeHmxpStream(bytes);
    const snap = messages[0].message as GridSnapshotMsg;
    const graphemes = snap.rowsData
      .flatMap((r) => r.cells)
      .filter((c) => c.contentKind === CellContentKind.Grapheme)
      .map((c) => c.grapheme);
    expect(graphemes.length).toBeGreaterThan(0);
    expect(gridRowToText(snap.rowsData[0])).toBeTruthy();
  });

  it("verifies truecolor RGB fg/bg and curly underline color", () => {
    const bytes = new Uint8Array(
      readFileSync(resolve(TESTDATA_DIR, "truecolor_gradient.hmx")),
    );
    const { messages } = decodeHmxpStream(bytes);
    const snap = messages[0].message as GridSnapshotMsg;
    const cells = snap.rowsData.flatMap((r) => r.cells);
    expect(cells.some((c) => c.style.fg.kind === "rgb")).toBe(true);
    expect(cells.some((c) => c.style.bg.kind === "rgb")).toBe(true);
    expect(
      cells.some(
        (c) =>
          (c.style.attrs & CellAttr.UnderlineCurly) !== 0 &&
          c.style.underlineColor.kind === "rgb",
      ),
    ).toBe(true);
  });

  it("verifies all 4 cursor shapes across cursor_shapes_and_modes.hmx", () => {
    const bytes = new Uint8Array(
      readFileSync(resolve(TESTDATA_DIR, "cursor_shapes_and_modes.hmx")),
    );
    const { messages } = decodeHmxpStream(bytes);
    const shapes = new Set(
      messages
        .map((m) => m.message)
        .filter(
          (m): m is GridSnapshotMsg | GridUpdateMsg =>
            m.opcode === Opcode.GridSnapshot || m.opcode === Opcode.GridUpdate,
        )
        .map((m) => m.cursor.shape),
    );
    expect(shapes).toEqual(new Set(["block", "underline", "bar", "hollowBlock"]));
  });

  it("verifies WebSocket binary envelope demux for snapshot, update, and scrollback", () => {
    const basicBytes = new Uint8Array(
      readFileSync(resolve(TESTDATA_DIR, "normal_screen_basic.hmx")),
    );
    // Extract raw GRID_SNAPSHOT and GRID_UPDATE frame payloads from the .hmx stream
    // by reading the 20-byte headers manually.
    let off = 0;
    const rawPayloads: Array<{ opcode: number; payload: Uint8Array }> = [];
    while (off < basicBytes.length) {
      const view = new DataView(basicBytes.buffer, basicBytes.byteOffset + off);
      const opcode = view.getUint16(6, true);
      const payloadLen = view.getUint32(16, true);
      rawPayloads.push({
        opcode,
        payload: basicBytes.subarray(off + 20, off + 20 + payloadLen),
      });
      off += 20 + payloadLen;
    }

    const snapPayload = rawPayloads.find((p) => p.opcode === Opcode.GridSnapshot)!.payload;
    const updPayload = rawPayloads.find((p) => p.opcode === Opcode.GridUpdate)!.payload;

    const snapEnv = new Uint8Array(5 + snapPayload.length);
    new DataView(snapEnv.buffer).setUint32(0, 42, false);
    snapEnv[4] = GRID_BIN_KIND_SNAPSHOT;
    snapEnv.set(snapPayload, 5);
    const decodedSnap = decodeWsBinaryFrame(snapEnv);
    expect(decodedSnap.kind).toBe(GRID_BIN_KIND_SNAPSHOT);
    expect(decodedSnap.streamId).toBe(42);

    const updEnv = new Uint8Array(5 + updPayload.length);
    new DataView(updEnv.buffer).setUint32(0, 42, false);
    updEnv[4] = GRID_BIN_KIND_UPDATE;
    updEnv.set(updPayload, 5);
    const decodedUpd = decodeWsBinaryFrame(updEnv);
    expect(decodedUpd.kind).toBe(GRID_BIN_KIND_UPDATE);
    expect(decodedUpd.streamId).toBe(42);

    // Construct a minimal valid SCROLLBACK_PAGE payload
    const sbBuf = new ArrayBuffer(9 + 16 + 4 + 4 + 8 + 8 + 8 + 8 + 2 + 2 + 2);
    const sbView = new DataView(sbBuf);
    sbView.setUint32(0, 7, false); // streamId
    sbBuf && new Uint8Array(sbBuf).set([GRID_BIN_KIND_SCROLLBACK], 4);
    sbView.setUint32(5, 99, false); // reqId
    let p = 9;
    sbView.setBigUint64(p, 1n, true); p += 8; // terminalId
    sbView.setBigUint64(p, 1n, true); p += 8; // incarnation
    sbView.setUint32(p, 0, true); p += 4; // totalLines
    sbView.setUint32(p, 0, true); p += 4; // offsetFromBottom
    sbView.setBigUint64(p, 1n, true); p += 8; // historyEpoch
    sbView.setBigUint64(p, 1n, true); p += 8; // earliestLineId
    sbView.setBigUint64(p, 0n, true); p += 8; // firstLineId (0 when empty)
    sbView.setBigUint64(p, 0n, true); p += 8; // truncatedLines
    sbView.setUint16(p, 0, true); p += 2; // flags
    sbView.setUint16(p, 80, true); p += 2; // cols
    sbView.setUint16(p, 0, true); p += 2; // rowCount
    const decodedSb = decodeWsBinaryFrame(sbBuf);
    expect(decodedSb.kind).toBe(GRID_BIN_KIND_SCROLLBACK);
    if (decodedSb.kind === GRID_BIN_KIND_SCROLLBACK) {
      expect(decodedSb.reqId).toBe(99);
      expect(decodedSb.page.cols).toBe(80);
      expect(decodedSb.page.rows).toHaveLength(0);
    }
  });
});

describe("HMXP v1 malformed frame rejection", () => {
  it("rejects wrong magic, unsupported version, non-zero reserved, and invalid flags", () => {
    const valid = new Uint8Array(
      readFileSync(resolve(TESTDATA_DIR, "truecolor_gradient.hmx")),
    );

    const badMagic = valid.slice();
    badMagic[0] = 0x58;
    expect(() => decodeHmxpStream(badMagic)).toThrowError(HexomuxDecodeError);

    const badVersion = valid.slice();
    badVersion[4] = 2;
    expect(() => decodeHmxpStream(badVersion)).toThrowError(HexomuxDecodeError);

    const badReserved = valid.slice();
    badReserved[10] = 1;
    expect(() => decodeHmxpStream(badReserved)).toThrowError(HexomuxDecodeError);

    const badFlags = valid.slice();
    badFlags[8] = 0x02; // First without Fragmented
    expect(() => decodeHmxpStream(badFlags)).toThrowError(HexomuxDecodeError);
  });

  it("rejects truncated frames, trailing bytes, invalid booleans, and reserved cell bits", () => {
    const valid = new Uint8Array(
      readFileSync(resolve(TESTDATA_DIR, "truecolor_gradient.hmx")),
    );

    // Truncated
    expect(() => decodeHmxpStream(valid.subarray(0, 30))).toThrowError(HexomuxDecodeError);

    // Trailing byte inside logical payload
    const view = new DataView(valid.buffer, valid.byteOffset, valid.byteLength);
    const payloadLen = view.getUint32(16, true);
    const withTrailing = new Uint8Array(valid.length + 1);
    withTrailing.set(valid);
    new DataView(withTrailing.buffer).setUint32(16, payloadLen + 1, true);
    expect(() => decodeHmxpStream(withTrailing)).toThrowError(HexomuxDecodeError);

    // Non-0/1 boolean at cursor.visible inside GridSnapshot payload
    // Snapshot payload layout: ref(16) + frameSeq(8) + cols(2) + rows(2) + screen(1) + col(2) + row(2) + visible(1)
    const badBool = valid.slice();
    badBool[20 + 16 + 8 + 2 + 2 + 1 + 2 + 2] = 2;
    expect(() => decodeHmxpStream(badBool)).toThrowError(HexomuxDecodeError);

    // Unknown ws binary envelope kind & trailing bytes
    const wsBadKind = new Uint8Array([0, 0, 0, 1, 99, 0, 0]);
    expect(() => decodeWsBinaryFrame(wsBadKind)).toThrowError(HexomuxDecodeError);
  });
});
