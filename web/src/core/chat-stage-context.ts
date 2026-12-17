import { createContext, useContext } from "react";
import { DEFAULT_STAGE_HOST, type ChatStageHost } from "./ui-contracts/chat-stage";

export type { ChatStageHost };

/** React binding for the headless {@link ChatStageHost} contract. The contract itself stays React-free under
 *  `core/ui-contracts` (that directory is listed headless in schema/core-paths.txt); the chat page provides this
 *  context and the voice stage reads it. */
export const ChatStageContext = createContext<ChatStageHost>(DEFAULT_STAGE_HOST);

export function useChatStageHost(): ChatStageHost {
  return useContext(ChatStageContext);
}
