/** Containers where a module (such as a live call's video stage) can mount without touching the scroll area: above the
 *  chat transcript, and, on pages that have them, a column beside the conversation and a layer over it. The chat page
 *  draws those two beside its conversation, in `[data-chat-call]` around it (a module finds them from `host`), so the
 *  first screen carries no state for them.
 *
 *  This is the React-free headless contract (schema/core-paths.txt lists `web/src/core/ui-contracts` as headless). The
 *  React context and `useChatStageHost` that bind it live in `core/chat-stage-context.ts`. */
export interface ChatStageHost {
  host: HTMLDivElement | null;
  /** The column beside the conversation, as tall as it (empty: no column). Default: the page's `[data-chat-stage-side]`. */
  side?: HTMLDivElement | null;
  /** The layer over the whole conversation: while it holds anything only the dock stays over it (styles.css). Default:
   *  the page's `[data-chat-stage-cover]`. */
  cover?: HTMLDivElement | null;
  visible: boolean;
  /** True on narrow screens while an open waiting card or on-screen keyboard needs vertical room above the dock. */
  compact?: boolean;
  /** The page lays its conversation out as a phone's (a narrow window, a side panel). */
  narrow?: boolean;
  /** Keeps a bottom-pinned transcript aligned synchronously during stage height animations. */
  syncScroll?: () => void;
}

export const DEFAULT_STAGE_HOST: ChatStageHost = { host: null, visible: true, compact: false };
