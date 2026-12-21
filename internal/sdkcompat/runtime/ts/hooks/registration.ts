// Register custom hooks here. Bartolo only creates this file once.
import { GlobalHook } from "./global.js";
import type { Hooks } from "./types.js";

export function initHooks(hooks: Hooks) {
  hooks.registerBeforeRequestHook(new GlobalHook());
}
