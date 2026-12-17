export async function readableStreamToArrayBuffer(body: ReadableStream<Uint8Array>): Promise<ArrayBuffer> {
  return new Response(body).arrayBuffer();
}
export function getContentTypeFromFileName(name: string): string | null {
  const types: Record<string, string> = {
    json: "application/json",
    csv: "text/csv",
    txt: "text/plain",
    pdf: "application/pdf",
    jpg: "image/jpeg",
    jpeg: "image/jpeg",
    png: "image/png",
    gif: "image/gif",
    webp: "image/webp",
    wav: "audio/wav",
    mp3: "audio/mpeg",
    m4a: "audio/mp4",
    mp4: "video/mp4",
    webm: "video/webm",
    ogg: "audio/ogg",
    flac: "audio/flac",
    zip: "application/zip",
  };
  const ext = name.split(".").at(-1)?.toLowerCase() ?? "";
  return Object.hasOwn(types, ext) ? types[ext] ?? null : null;
}
export function bytesToBlob(content: Uint8Array | ArrayBuffer | Blob | string, contentType: string): Blob {
  if (content instanceof Blob && content.type) return content;
  return new Blob([content instanceof Uint8Array ? new Uint8Array(content) : content], {
    type: contentType,
  });
}
