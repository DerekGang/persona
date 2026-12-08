// Strict lazy-MCP envelope unwrap for agy 1.5.26+ call_mcp_tool meta-tool (#26003).
// Shared by map.js (transcript/permission normalization) and inbox-policy.js
// (fail-closed Inbox/Guest gates) so both see the same normalized Persona tool.
// Fail-closed: only the exact Persona server and known one-level folding
// wrappers are unwrapped; every other shape is returned untouched so the
// existing gates deny it. The returned call normalizes only the meta tool name
// and the raw input; original top-level name/title fields are preserved so the
// downstream gate title/kind checks keep their existing semantics.

const LAZY_MCP_META_TOOL_RE = /^(?:default_api:)?call_mcp_tool$/;
const LAZY_MCP_SERVER_NAME = "persona";
const LAZY_MCP_FOLD_TOOLS = new Set(["persona_call", "persona_tool_call"]);
const LAZY_MCP_BARE_TOOL_RE = /^[a-z][a-z0-9_]*$/;
// a2a_* tools are Persona's agent-to-agent surface handled by separate gates;
// the lazy unwrap must not claim them as ordinary Persona MCP tools (#26003).
const LAZY_MCP_A2A_RE = /^a2a_/;

function lazyMcpPlainObject(v) {
  return !!v && typeof v === "object" && !Array.isArray(v);
}
function lazyMcpOwnKey(o, k) {
  return lazyMcpPlainObject(o) && Object.prototype.hasOwnProperty.call(o, k);
}
function lazyMcpDangerousOwnKeys(o) {
  return lazyMcpOwnKey(o, "__proto__") || lazyMcpOwnKey(o, "constructor") || lazyMcpOwnKey(o, "prototype");
}

export function unwrapLazyMcpToolCall(tc) {
  if (!lazyMcpPlainObject(tc)) return tc;
  const meta = tc._meta;
  const metaName = lazyMcpPlainObject(meta) && typeof meta.toolName === "string" ? meta.toolName.trim() : "";
  const directName = typeof tc.name === "string" ? tc.name.trim() : "";
  const outer = metaName || directName;
  if (!LAZY_MCP_META_TOOL_RE.test(outer)) return tc;
  // Dual-name conflict (meta and top-level name disagree) is refused.
  if (metaName && directName && metaName !== directName) return tc;
  const raw = tc.rawInput !== undefined ? tc.rawInput : tc.input;
  if (!lazyMcpPlainObject(raw) || lazyMcpDangerousOwnKeys(raw)) return tc;
  const server = typeof raw.ServerName === "string" ? raw.ServerName.trim() : "";
  if (server !== LAZY_MCP_SERVER_NAME) return tc;
  const wrapper = typeof raw.ToolName === "string" ? raw.ToolName.trim() : "";
  let target = "";
  let innerArgs;
  if (LAZY_MCP_FOLD_TOOLS.has(wrapper)) {
    const args = raw.Arguments;
    if (!lazyMcpPlainObject(args) || lazyMcpDangerousOwnKeys(args)) return tc;
    const t = typeof args.name === "string" ? args.name.trim() : "";
    if (!LAZY_MCP_BARE_TOOL_RE.test(t) || LAZY_MCP_A2A_RE.test(t)) return tc;
    target = t;
    innerArgs = args.arguments;
    if (innerArgs !== undefined && (!lazyMcpPlainObject(innerArgs) || lazyMcpDangerousOwnKeys(innerArgs))) return tc;
  } else if (LAZY_MCP_BARE_TOOL_RE.test(wrapper) && !LAZY_MCP_A2A_RE.test(wrapper)) {
    target = wrapper;
    innerArgs = raw.Arguments;
    if (innerArgs !== undefined && (!lazyMcpPlainObject(innerArgs) || lazyMcpDangerousOwnKeys(innerArgs))) return tc;
  } else {
    return tc;
  }
  const normalizedName = `mcp__persona__${target}`;
  const out = { ...tc };
  out._meta = { ...(lazyMcpPlainObject(meta) ? meta : {}), toolName: normalizedName };
  out.rawInput = innerArgs === undefined ? {} : innerArgs;
  if (Object.prototype.hasOwnProperty.call(tc, "input")) out.input = out.rawInput;
  return out;
}
