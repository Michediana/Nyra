const LENGTH_PREFIX_BYTES = 4;

/** Upper bound on a single frame's payload, to keep a malformed or malicious
 * peer from making the receiver allocate unbounded memory. Sized to fit
 * MAX_FS_FILE_BYTES of base64 content plus the JSON envelope. */
export const MAX_FRAME_LENGTH = 8 * 1024 * 1024;

export function encodeFrame(message: unknown): Buffer {
  const payload = Buffer.from(JSON.stringify(message), "utf8");
  if (payload.length > MAX_FRAME_LENGTH) {
    throw new Error(`frame payload of ${payload.length} bytes exceeds MAX_FRAME_LENGTH (${MAX_FRAME_LENGTH})`);
  }
  const header = Buffer.alloc(LENGTH_PREFIX_BYTES);
  header.writeUInt32BE(payload.length, 0);
  return Buffer.concat([header, payload]);
}

export class FrameDecoder {
  #buffer = Buffer.alloc(0);

  /** Throws on an oversized frame or invalid JSON payload. After a throw the
   * stream offset is unrecoverable: callers must close the connection. */
  push(chunk: Buffer): unknown[] {
    this.#buffer = Buffer.concat([this.#buffer, chunk]);
    const messages: unknown[] = [];

    while (this.#buffer.length >= LENGTH_PREFIX_BYTES) {
      const length = this.#buffer.readUInt32BE(0);
      if (length > MAX_FRAME_LENGTH) {
        throw new Error(`declared frame length ${length} exceeds MAX_FRAME_LENGTH (${MAX_FRAME_LENGTH})`);
      }
      const frameEnd = LENGTH_PREFIX_BYTES + length;
      if (this.#buffer.length < frameEnd) {
        break;
      }
      const payload = this.#buffer.subarray(LENGTH_PREFIX_BYTES, frameEnd);
      try {
        messages.push(JSON.parse(payload.toString("utf8")));
      } catch {
        throw new Error("frame payload is not valid JSON");
      }
      this.#buffer = this.#buffer.subarray(frameEnd);
    }

    return messages;
  }
}
