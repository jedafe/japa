// §115: implementation moved to @japaconnect/ai-panel; this shim keeps
// existing imports working. Main's deps are initialized in the (app)
// layout onMount before any chat surface sends.
export { type ToolSelectionOverride, type StreamChatOptions } from '@japaconnect/ai-panel';
import { createStreamChat, streamChatWithRetry } from '@japaconnect/ai-panel';
import type { StreamChatOptions as _SCO } from '@japaconnect/ai-panel';

const baseStreamChat = createStreamChat();
// §115 transport-failure contract — the full chat surface gets the same
// pre-first-event retry the panel has: a mobile blip at connection time
// must not surface as a failed turn. Post-first-event failures rethrow
// into the caller's detach-and-poll recovery as before.
export const streamChat = (opts: _SCO) => streamChatWithRetry(baseStreamChat, opts);
