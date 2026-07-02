const LENGTH_PREFIX_BYTES = 4;

export function encodeFrame(message: unknown): Buffer {
  const payload = Buffer.from(JSON.stringify(message), "utf8");
  const header = Buffer.alloc(LENGTH_PREFIX_BYTES);
  header.writeUInt32BE(payload.length, 0);
  return Buffer.concat([header, payload]);
}

export class FrameDecoder {
  #buffer = Buffer.alloc(0);

  push(chunk: Buffer): unknown[] {
    this.#buffer = Buffer.concat([this.#buffer, chunk]);
    const messages: unknown[] = [];

    while (this.#buffer.length >= LENGTH_PREFIX_BYTES) {
      const length = this.#buffer.readUInt32BE(0);
      const frameEnd = LENGTH_PREFIX_BYTES + length;
      if (this.#buffer.length < frameEnd) {
        break;
      }
      const payload = this.#buffer.subarray(LENGTH_PREFIX_BYTES, frameEnd);
      messages.push(JSON.parse(payload.toString("utf8")));
      this.#buffer = this.#buffer.subarray(frameEnd);
    }

    return messages;
  }
}
