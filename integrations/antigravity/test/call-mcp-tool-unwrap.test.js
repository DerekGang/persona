import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { mapPermissionToolCall, mapToolCall, unwrapLazyMcpToolCall } from '../lib/map.js'
import { isGuestToolAllowed, isInboxPersonaMcpAllowed } from '../lib/inbox-policy.js'

// #26003: agy 1.5.26+ lazy-loads MCP tools through the built-in call_mcp_tool
// meta-tool. The envelope must be strictly unwrapped for exact ServerName
// "persona" (plus one-level persona_call/persona_tool_call folding) so the
// Inbox/Guest fail-closed gates and transcript normalization see the real
// mcp__persona__<tool> name. Every malformed/spoofed envelope must fall through
// unchanged so the existing gates deny it.

const LAZY_META = 'call_mcp_tool'

function acpFoldedEnvelope(overrides = {}) {
  return {
    _meta: { toolName: LAZY_META },
    kind: 'execute',
    toolCallId: 'tc-1',
    rawInput: {
      ServerName: 'persona',
      ToolName: 'persona_call',
      Arguments: { name: 'lark_messages', arguments: { limit: 40, chat_id: 'chat-1' } },
      ...overrides.rawInput,
    },
    ...overrides.tc,
  }
}

describe('unwrapLazyMcpToolCall (#26003)', () => {
  it('unwraps the ACP call_mcp_tool + persona_call folded envelope', () => {
    const tc = acpFoldedEnvelope()
    const out = unwrapLazyMcpToolCall(tc)
    // The helper normalizes the meta tool name and unwraps the inner arguments;
    // the mapping layer derives the display name from _meta.
    assert.equal(out._meta.toolName, 'mcp__persona__lark_messages')
    assert.deepEqual(out.rawInput, { limit: 40, chat_id: 'chat-1' })
    // Original call is not mutated.
    assert.equal(tc._meta.toolName, LAZY_META)
    assert.equal(tc.rawInput.ServerName, 'persona')
    assert.deepEqual(tc.rawInput.Arguments, { name: 'lark_messages', arguments: { limit: 40, chat_id: 'chat-1' } })
    // Idempotent: the normalized call passes through unchanged.
    assert.equal(unwrapLazyMcpToolCall(out), out)
  })

  it('unwraps direct non-folded envelopes with a real ToolName', () => {
    const tc = {
      _meta: { toolName: 'default_api:call_mcp_tool' },
      rawInput: { ServerName: 'persona', ToolName: 'kb_get', Arguments: { id: 'doc-1' } },
    }
    const out = unwrapLazyMcpToolCall(tc)
    assert.equal(out._meta.toolName, 'mcp__persona__kb_get')
    assert.deepEqual(out.rawInput, { id: 'doc-1' })
  })

  it('accepts the persona_tool_call folding alias', () => {
    const tc = {
      name: LAZY_META,
      rawInput: {
        ServerName: 'persona',
        ToolName: 'persona_tool_call',
        Arguments: { name: 'lark_send', arguments: { text: 'hi' } },
      },
    }
    const out = unwrapLazyMcpToolCall(tc)
    assert.equal(out._meta.toolName, 'mcp__persona__lark_send')
    assert.deepEqual(out.rawInput, { text: 'hi' })
    // The top-level name field is preserved for downstream title/kind checks.
    assert.equal(out.name, LAZY_META)
  })

  it('returns the original call for non-persona or malformed envelopes (fail-closed)', () => {
    const lazy = (rawInput, extra = {}) => ({
      _meta: { toolName: LAZY_META },
      kind: 'execute',
      toolCallId: 'tc-bad',
      rawInput,
      ...extra,
    })
    const bad = [
      ['other server', lazy({ ServerName: 'other', ToolName: 'persona_call', Arguments: { name: 'x', arguments: {} } })],
      ['missing server', lazy({ ToolName: 'persona_call', Arguments: { name: 'x' } })],
      ['bad target name', lazy({ ServerName: 'persona', ToolName: 'persona_call', Arguments: { name: 'bad-name', arguments: {} } })],
      ['path-like target', lazy({ ServerName: 'persona', ToolName: 'persona_call', Arguments: { name: '../etc', arguments: {} } })],
      ['a2a target excluded', lazy({ ServerName: 'persona', ToolName: 'persona_call', Arguments: { name: 'a2a_send', arguments: {} } })],
      ['a2a direct tool', lazy({ ServerName: 'persona', ToolName: 'a2a_list', Arguments: {} })],
      ['missing Arguments', lazy({ ServerName: 'persona', ToolName: 'persona_call' })],
      ['bad outer tool', lazy({ ServerName: 'persona', ToolName: 'weird tool', Arguments: {} })],
      ['non-object rawInput', { _meta: { toolName: LAZY_META }, rawInput: 'nope' }],
      ['meta/name conflict', { _meta: { toolName: LAZY_META }, name: 'mcp__persona__evil', rawInput: { ServerName: 'persona', ToolName: 'kb_get', Arguments: {} } }],
      ['proto pollution key', lazy(JSON.parse('{"ServerName":"persona","ToolName":"kb_get","Arguments":{},"__proto__":{"x":1}}'))],
      ['unrelated tool name', { _meta: { toolName: 'run_command' }, rawInput: { CommandLine: 'id' } }],
      ['null call', null],
      ['undefined call', undefined],
    ]
    for (const [label, tc] of bad) {
      const out = unwrapLazyMcpToolCall(tc)
      assert.equal(out, tc, `expected original call returned for: ${label}`)
    }
  })
})

describe('lazy MCP unwrap through mapping and gates (#26003)', () => {
  it('mapPermissionToolCall and mapToolCall normalize the ACP envelope for transcript/UI', () => {
    const tc = acpFoldedEnvelope()
    const perm = mapPermissionToolCall(tc)
    assert.equal(perm.toolName, 'mcp__persona__lark_messages')
    assert.deepEqual(perm.toolInput, { limit: 40, chat_id: 'chat-1' })

    const direct = mapToolCall(LAZY_META, tc.rawInput)
    assert.equal(direct.toolName, 'mcp__persona__lark_messages')
    assert.deepEqual(direct.toolInput, { limit: 40, chat_id: 'chat-1' })
  })

  it('Inbox gate auto-allows the unwrapped exact persona tool and rejects mismatches', () => {
    const tc = acpFoldedEnvelope()
    const { toolName } = mapPermissionToolCall(tc)
    assert.equal(
      isInboxPersonaMcpAllowed({ toolName, rawToolCall: unwrapLazyMcpToolCall(tc) }),
      true,
      'attested Inbox session should allow the read-only Persona MCP call via allow_once',
    )
    // The raw (unwrapped) envelope alone must still be denied by the gate.
    assert.equal(isInboxPersonaMcpAllowed({ toolName: 'call_mcp_tool', rawToolCall: tc }), false)
    // A non-persona server envelope normalized nowhere stays denied.
    const spoof = acpFoldedEnvelope({ rawInput: { ServerName: 'acme', ToolName: 'persona_call', Arguments: { name: 'lark_messages', arguments: {} } } })
    const spoofUnwrapped = unwrapLazyMcpToolCall(spoof)
    assert.equal(spoofUnwrapped, spoof)
    assert.equal(isInboxPersonaMcpAllowed({ toolName: 'call_mcp_tool', rawToolCall: spoof }), false)
  })

  it('Guest gate honors the allowlist against the unwrapped tool and denies unlisted', () => {
    const tc = acpFoldedEnvelope()
    const unwrapped = unwrapLazyMcpToolCall(tc)
    const { toolName } = mapPermissionToolCall(tc)
    assert.equal(
      isGuestToolAllowed({ toolName, rawToolCall: unwrapped, allowedTools: ['lark_messages'] }),
      true,
    )
    assert.equal(
      isGuestToolAllowed({ toolName, rawToolCall: unwrapped, allowedTools: ['meeting_say'] }),
      false,
      'guest allowlist is exact per tool',
    )
    assert.equal(
      isGuestToolAllowed({ toolName: 'call_mcp_tool', rawToolCall: tc, allowedTools: ['lark_messages'] }),
      false,
      'raw lazy envelope must not match the guest MCP regex',
    )
  })
})
