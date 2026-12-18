import * as z from "zod/v3";
export function isBlobLike(val: unknown): val is Blob {
  const blob = val as Blob | null;
  return (
    typeof blob?.arrayBuffer === "function" &&
    typeof blob.type === "string" &&
    typeof blob.size === "number"
  );
}
export const blobLikeSchema = z.custom<Blob>(isBlobLike);
