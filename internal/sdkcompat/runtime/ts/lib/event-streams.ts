export type SseMessage<T> = {
  data?: T;
  event?: string | null;
  id?: string | null;
  retry?: number | null;
};

// A pull reads only as far as the next message. Forward cancellation and stop
// reading immediately on the sentinel, even if the server keeps the body open.
async function* messages(reader: ReadableStreamDefaultReader<Uint8Array>, required: boolean) {
  const decoder = new TextDecoder();
  let buffer = "",
    data: string[] = [],
    event: SseMessage<string> = {};
  try {
    while (true) {
      const chunk = await reader.read();
      buffer += chunk.done ? decoder.decode() + "\n\n" : decoder.decode(chunk.value, { stream: true });
      let start = 0;
      for (let end = 0; end < buffer.length; end++) {
        const c = buffer[end];
        if (c !== "\n" && c !== "\r") continue;
        if (c === "\r" && end + 1 === buffer.length && !chunk.done) break;
        const line = buffer.slice(start, end);
        if (c === "\r" && buffer[end + 1] === "\n") end++;
        start = end + 1;
        if (line === "") {
          if (data.length) event.data = data.join("\n");
          if (data.length || (!required && Object.keys(event).length)) yield event;
          data = [];
          event = {};
          continue;
        }
        if (line.startsWith(":")) continue;
        const colon = line.indexOf(":");
        const field = colon < 0 ? line : line.slice(0, colon);
        const value = colon < 0 ? "" : line.slice(colon + 1).replace(/^ /, "");
        if (field === "data") data.push(value);
        if (field === "id" && !value.includes("\0")) event.id = value;
        if (field === "event") event.event = value;
        if (field === "retry" && /^\d+$/.test(value)) event.retry = Number(value);
      }
      buffer = buffer.slice(start);
      if (chunk.done) break;
    }
  } finally {
    await reader.cancel().catch(() => undefined);
    reader.releaseLock();
  }
}

export class EventStream<T> extends ReadableStream<T> {
  constructor(
    body: ReadableStream<Uint8Array>,
    parse: (message: SseMessage<string>) => IteratorResult<T, undefined>,
    opts?: { dataRequired?: boolean },
  ) {
    const reader = body.getReader();
    const events = messages(reader, opts?.dataRequired ?? true);
    super({
      async pull(controller) {
        try {
          const message = await events.next();
          if (!message.done) {
            const item = parse(message.value);
            if (!item.done) {
              controller.enqueue(item.value);
              return;
            }
          }
          await events.return(undefined);
          controller.close();
        } catch (error) {
          await events.return(undefined);
          controller.error(error);
        }
      },
      async cancel(reason) {
        // Interrupt an in-flight read before closing the async generator.
        // .return() alone waits forever if the upstream connection is idle.
        try {
          await reader.cancel(reason);
        } finally {
          await events.return(undefined);
          reader.releaseLock();
        }
      },
    });
  }

  static decode<T>(
    body: ReadableStream<Uint8Array>,
    parser: { parse(value: unknown): T },
    sentinel = "[DONE]",
  ): EventStream<T> {
    return new EventStream<T>(
      body,
      (event) => {
        if (event.data === sentinel) return { done: true, value: undefined };
        const data = event.data ? JSON.parse(event.data) : undefined;
        return { done: false, value: parser.parse({ ...event, data }) };
      },
      { dataRequired: false },
    );
  }
}
