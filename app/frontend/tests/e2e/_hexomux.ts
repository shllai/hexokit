import { spawn, type ChildProcess } from "node:child_process";
import { appendFileSync, mkdirSync, rmSync, statSync, writeFileSync } from "node:fs";
import { createConnection, type Socket } from "node:net";
import { join } from "node:path";
import {
  decodeFrameFromSlice,
  decodeMessage,
  Reassembler,
} from "../../src/lib/hexomux/codec";
import {
  DEFAULT_MAX_FRAME_PAYLOAD_LEN,
  FRAME_HEADER_LEN,
  Opcode,
  type TerminalInfo,
  type TerminalRef,
} from "../../src/lib/hexomux/types";

function stateHomeDir(): string {
  const xdg = process.env.XDG_STATE_HOME;
  if (xdg && xdg.length > 0) return xdg;
  return join(process.env.HOME || "/tmp", ".local", "state");
}

export function hexomuxSocketPath(muxId: string): string {
  return join(stateHomeDir(), "hexokit", "mux", muxId, "hexomux.sock");
}

function encodeFrame(opcode: number, requestId: number, payload: Uint8Array): Buffer {
  const out = Buffer.allocUnsafe(FRAME_HEADER_LEN + payload.byteLength);
  out.write("HMXP", 0, 4, "ascii");
  out.writeUInt16LE(1, 4);
  out.writeUInt16LE(opcode, 6);
  out.writeUInt16LE(0, 8);
  out.writeUInt16LE(0, 10);
  out.writeUInt32LE(requestId, 12);
  out.writeUInt32LE(payload.byteLength, 16);
  Buffer.from(payload.buffer, payload.byteOffset, payload.byteLength).copy(
    out,
    FRAME_HEADER_LEN,
  );
  return out;
}

class HexomuxRpcClient {
  private readonly socket: Socket;
  private readonly reassembler = new Reassembler();
  private rxBuf = Buffer.alloc(0);
  private nextReqId = 1;
  private readonly pending = new Map<
    number,
    { resolve: (msg: ReturnType<typeof decodeMessage>) => void; reject: (err: Error) => void }
  >();

  private constructor(socket: Socket) {
    this.socket = socket;
    socket.on("data", (chunk: Buffer) => this.onData(chunk));
    socket.on("error", (err) => this.rejectAll(err));
    socket.on("close", () => this.rejectAll(new Error("hexomux rpc socket closed")));
  }

  static async dial(sockPath: string): Promise<HexomuxRpcClient> {
    const socket = await new Promise<Socket>((resolve, reject) => {
      const s = createConnection(sockPath);
      const onErr = (err: Error) => {
        s.destroy();
        reject(err);
      };
      s.once("error", onErr);
      s.once("connect", () => {
        s.off("error", onErr);
        resolve(s);
      });
    });
    const client = new HexomuxRpcClient(socket);
    await client.hello();
    return client;
  }

  private async hello(): Promise<void> {
    const nameBytes = Buffer.from("e2e-harness", "utf8");
    const payload = Buffer.allocUnsafe(18 + nameBytes.length);
    payload.writeUInt16LE(1, 0);
    payload.writeUInt16LE(1, 2);
    payload.writeBigUInt64LE(0x7fffn, 4);
    payload.writeUInt32LE(DEFAULT_MAX_FRAME_PAYLOAD_LEN, 12);
    payload.writeUInt16LE(nameBytes.length, 16);
    nameBytes.copy(payload, 18);
    await this.call(Opcode.Hello, payload);
  }

  async createTerminal(opts?: {
    cols?: number;
    rows?: number;
    argv?: string[];
  }): Promise<TerminalInfo> {
    const cols = opts?.cols ?? 80;
    const rows = opts?.rows ?? 24;
    const argv = opts?.argv ?? ["/bin/sh"];
    const argBufs = argv.map((a) => Buffer.from(a, "utf8"));
    const totalArgBytes = argBufs.reduce((s, b) => s + 2 + b.length, 0);
    const payload = Buffer.allocUnsafe(4 + 2 + totalArgBytes + 1 + 2);
    let off = 0;
    payload.writeUInt16LE(cols, off); off += 2;
    payload.writeUInt16LE(rows, off); off += 2;
    payload.writeUInt16LE(argBufs.length, off); off += 2;
    for (const b of argBufs) {
      payload.writeUInt16LE(b.length, off); off += 2;
      b.copy(payload, off); off += b.length;
    }
    payload.writeUInt8(0, off); off += 1; // hasCwd = false
    payload.writeUInt16LE(0, off); // envCount = 0

    const resp = await this.call(Opcode.TerminalCreate, payload);
    if (resp.opcode !== Opcode.TerminalCreateResponse) {
      throw new Error(`unexpected create response opcode 0x${resp.opcode.toString(16)}`);
    }
    return resp.info;
  }

  async sendText(ref: TerminalRef, text: string): Promise<void> {
    const textBytes = Buffer.from(text, "utf8");
    const payload = Buffer.allocUnsafe(16 + 4 + textBytes.length);
    payload.writeBigUInt64LE(ref.terminalId, 0);
    payload.writeBigUInt64LE(ref.incarnation, 8);
    payload.writeUInt32LE(textBytes.length, 16);
    textBytes.copy(payload, 20);
    await this.call(Opcode.InputText, payload);
  }

  async closeTerminal(ref: TerminalRef, force = true): Promise<void> {
    const payload = Buffer.allocUnsafe(17);
    payload.writeBigUInt64LE(ref.terminalId, 0);
    payload.writeBigUInt64LE(ref.incarnation, 8);
    payload.writeUInt8(force ? 1 : 0, 16);
    await this.call(Opcode.TerminalClose, payload);
  }

  close(): void {
    this.socket.destroy();
  }

  private call(opcode: number, payload: Buffer): Promise<ReturnType<typeof decodeMessage>> {
    const reqId = this.nextReqId++;
    return new Promise((resolve, reject) => {
      this.pending.set(reqId, { resolve, reject });
      this.socket.write(encodeFrame(opcode, reqId, payload));
    });
  }

  private onData(chunk: Buffer): void {
    this.rxBuf = Buffer.concat([this.rxBuf, chunk]);
    while (this.rxBuf.length >= FRAME_HEADER_LEN) {
      let parsed: ReturnType<typeof decodeFrameFromSlice>;
      try {
        parsed = decodeFrameFromSlice(
          new Uint8Array(this.rxBuf.buffer, this.rxBuf.byteOffset, this.rxBuf.byteLength),
          DEFAULT_MAX_FRAME_PAYLOAD_LEN,
        );
      } catch {
        break;
      }
      this.rxBuf = this.rxBuf.subarray(parsed.bytesConsumed);
      const msg = this.reassembler.push(parsed.frame);
      if (!msg) continue;
      const decoded = decodeMessage(msg.opcode, msg.payload);
      const pending = this.pending.get(msg.requestId);
      if (pending) {
        this.pending.delete(msg.requestId);
        if (decoded.opcode === Opcode.Error) {
          pending.reject(new Error(`hexomux error ${decoded.code}: ${decoded.message}`));
        } else {
          pending.resolve(decoded);
        }
      }
    }
  }

  private rejectAll(err: Error): void {
    for (const p of this.pending.values()) {
      p.reject(err);
    }
    this.pending.clear();
  }
}

export interface IsolatedHexomux {
  readonly muxId: string;
  readonly stateDir: string;
  readonly sockPath: string;
  createTerminal(opts?: { cols?: number; rows?: number; argv?: string[] }): Promise<TerminalInfo>;
  createScriptedTerminal(opts?: { cols?: number; rows?: number }): Promise<{
    info: TerminalInfo;
    runScript: (shSnippet: string) => void;
  }>;
  sendText(ref: TerminalRef, text: string): Promise<void>;
  closeTerminal(ref: TerminalRef): Promise<void>;
  stop(): Promise<void>;
}

export async function startIsolatedHexomux(muxId: string): Promise<IsolatedHexomux> {
  const stateDir = join(stateHomeDir(), "hexokit", "mux", muxId);
  const sockPath = join(stateDir, "hexomux.sock");
  rmSync(stateDir, { recursive: true, force: true });
  mkdirSync(stateDir, { recursive: true, mode: 0o700 });

  const proc: ChildProcess = spawn(
    "hexomuxd",
    ["--state-dir", stateDir, "--shards", "2", "--no-manifest"],
    { stdio: ["ignore", "pipe", "pipe"] },
  );

  let stderrBuf = "";
  proc.stderr?.on("data", (d: Buffer) => {
    stderrBuf += d.toString("utf8");
  });

  let client: HexomuxRpcClient | null = null;
  const deadline = Date.now() + 8000;
  while (Date.now() < deadline) {
    if (proc.exitCode !== null) {
      throw new Error(`hexomuxd exited prematurely (${proc.exitCode}): ${stderrBuf}`);
    }
    try {
      statSync(sockPath);
      client = await HexomuxRpcClient.dial(sockPath);
      break;
    } catch {
      await new Promise((r) => setTimeout(r, 40));
    }
  }
  if (!client) {
    proc.kill("SIGKILL");
    throw new Error(`timed out waiting for hexomuxd socket ${sockPath}: ${stderrBuf}`);
  }

  const rpc = client;
  let scriptSeq = 0;
  return {
    muxId,
    stateDir,
    sockPath,
    createTerminal: (opts) => rpc.createTerminal(opts),
    async createScriptedTerminal(opts) {
      const cmdFile = join(stateDir, `cmd-${++scriptSeq}.sh`);
      writeFileSync(cmdFile, "");
      const info = await rpc.createTerminal({
        cols: opts?.cols ?? 80,
        rows: opts?.rows ?? 24,
        argv: ["/bin/sh", "-c", `tail -n +1 -f "$1" | /bin/sh`, "_", cmdFile],
      });
      return {
        info,
        runScript(shSnippet: string) {
          const line = shSnippet.endsWith("\n") ? shSnippet : `${shSnippet}\n`;
          appendFileSync(cmdFile, line, "utf8");
        },
      };
    },
    sendText: (ref, text) => rpc.sendText(ref, text),
    closeTerminal: (ref) => rpc.closeTerminal(ref),
    async stop() {
      rpc.close();
      if (proc.exitCode === null) {
        proc.kill("SIGTERM");
        await new Promise<void>((resolve) => {
          const timer = setTimeout(() => {
            if (proc.exitCode === null) proc.kill("SIGKILL");
            resolve();
          }, 2000);
          proc.once("exit", () => {
            clearTimeout(timer);
            resolve();
          });
        });
      }
      rmSync(stateDir, { recursive: true, force: true });
    },
  };
}
