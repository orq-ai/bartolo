import * as z from "zod/v3";

export function bytesToBase64(bytes: Uint8Array): string {
  let data = "";
  for (let i = 0; i < bytes.length; i += 0x4000)
    data += String.fromCharCode(...bytes.subarray(i, i + 0x4000));
  return btoa(data);
}
export function bytesFromBase64(encoded: string): Uint8Array {
  return Uint8Array.from(atob(encoded), (c) => c.charCodeAt(0));
}
export function stringToBytes(value: string): Uint8Array {
  return new TextEncoder().encode(value);
}
export function stringFromBytes(bytes: Uint8Array): string {
  return new TextDecoder().decode(bytes);
}
export function stringToBase64(str: string): string {
  return bytesToBase64(stringToBytes(str));
}
export function stringFromBase64(encoded: string): string {
  return stringFromBytes(bytesFromBase64(encoded));
}

export const zodOutbound = z.union([z.instanceof(Uint8Array), z.string().transform(stringToBytes)]);
export const zodInbound = z.union([z.instanceof(Uint8Array), z.string().transform(bytesFromBase64)]);
