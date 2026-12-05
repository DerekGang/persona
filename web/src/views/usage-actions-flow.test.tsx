// @vitest-environment jsdom
// Contract for #23729: in usage popover rows whose end already shows a plan chip (per-account name line) or the
// reading age (merged single-account card header), the pencil/pin action group stays in the row's flow with its room
// reserved (opacity-only reveal on hover), instead of being absolutely overlaid on the chip/age. Rows whose end has
// neither (the table's name column, where plan/age live on the meta line below) keep the absolute overlay so the
// name keeps its full width. The CSS source contract pins the selector shape so a regression to a blanket overlay is
// caught, and the markup assertions pin which render sites opt into the flow layout.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import type { UsageAccount } from "../lib/usage-windows";
import { UsagePopover } from "./UsagePopover";

const NOW = new Date(2026, 10, 5, 10, 0, 0).getTime();
const H = 3600_000;
const iso = (ms: number) => new Date(NOW + ms).toISOString();

// A codex-provider account named exactly like its provider title ("Codex") with a mixed-case plan label as the hub
// sends it ("ChatGPT Plus"): the merged single-account card header shows the plan chip and the actions at the end.
const mergedSingleAccount = (over: Partial<UsageAccount> = {}): UsageAccount => ({
  id: "chatgpt-plus",
  provider: "codex",
  name: "Codex",
  plan: "ChatGPT Plus",
  sampled_at: iso(-12_000),
  windows: [{ label: "5h", window_minutes: 300, used_percent: 10, resets_at: iso(H) }],
  ...over,
});

const actionTags = (html: string, tag: "span" | "div"): string[] =>
  html.match(new RegExp(`<${tag}[^>]*class="usage-acct-actions[^"]*"[^>]*>`, "g")) ?? [];

describe("usage account actions reserve flow room beside plan chip/age (#23729)", () => {
  const css = readFileSync(join(__dirname, "usage-popover.css"), "utf8");

  it("scopes the absolute overlay to action groups that are not flow-marked", () => {
    // The old blanket rule `.usage-acct-actions[data-has-pinned="false"] { position: absolute; … }` must gain the
    // :not([data-actions-flow="true"]) exclusion, otherwise flow rows keep overlay positioning.
    expect(css).toMatch(
      /\.usage-acct-actions\[data-has-pinned="false"\]:not\(\[data-actions-flow="true"\]\)\s*\{[^}]*position:\s*absolute/,
    );
    // The flow marker has an explicit in-flow declaration (no absolute offset/gradient padding).
    expect(css).toMatch(/\.usage-acct-actions\[data-actions-flow="true"\]\s*\{[^}]*position:\s*static/);
  });

  it("marks the merged single-account card header actions in-flow when the header shows the plan chip", () => {
    const html = renderToStaticMarkup(<UsagePopover accounts={[mergedSingleAccount()]} now={NOW} />);
    expect(html).toContain("ChatGPT Plus");
    const tags = actionTags(html, "span");
    expect(tags).toHaveLength(1);
    expect(tags[0]).toContain('data-has-pinned="false"');
    expect(tags[0]).toContain('data-actions-flow="true"');
  });

  it("marks the merged header actions in-flow when only the reading age occupies the header end", () => {
    // No plan note (plan repeats the name) but a fresh sample age is rendered in the merged header.
    const html = renderToStaticMarkup(
      <UsagePopover accounts={[mergedSingleAccount({ plan: "Codex" })]} now={NOW} />,
    );
    // planNote suppresses a plan that is already the name ("Codex"), so no data-usage-plan chip.
    expect(html).not.toContain('data-usage-plan');
    const tags = actionTags(html, "span");
    expect(tags).toHaveLength(1);
    expect(tags[0]).toContain('data-actions-flow="true"');
  });

  it("marks each per-account card row's actions in-flow when that row's name line carries a plan chip", () => {
    const accounts = [
      mergedSingleAccount({ id: "seat-a", name: "Team Seat A", plan: "Plus" }),
      mergedSingleAccount({ id: "seat-b", name: "Team Seat B", plan: "Pro" }),
    ];
    const html = renderToStaticMarkup(<UsagePopover accounts={accounts} now={NOW} />);
    // Two accounts in one provider group -> the card header has no action group; each AccountSection name row has one.
    const tags = actionTags(html, "span");
    expect(tags).toHaveLength(2);
    for (const tag of tags) expect(tag).toContain('data-actions-flow="true"');
    expect(html).toContain("Plus");
    expect(html).toContain("Pro");
  });

  it("leaves table-view action groups unmarked: plan/age sit on the meta line below the name row", () => {
    const html = renderToStaticMarkup(
      <UsagePopover accounts={[mergedSingleAccount({ id: "seat-a", name: "Team Seat A", plan: "Plus" })]} now={NOW} defaultViewMode="table" />,
    );
    const tags = actionTags(html, "div");
    expect(tags).toHaveLength(1);
    expect(tags[0]).toContain('data-has-pinned="false"');
    expect(tags[0]).not.toContain("data-actions-flow");
  });

  it("does not mark action groups on rows with neither chip nor age at the row end", () => {
    // A codex account without a plan and with a fresh sample: the per-account name row end has only actions (the age
    // meta line is suppressed for a single-account group whose header age matches), so the overlay remains the
    // intended full-width-name treatment.
    const bare = mergedSingleAccount({ id: "bare", name: "Bare Seat", plan: undefined });
    const html = renderToStaticMarkup(<UsagePopover accounts={[bare]} now={NOW} />);
    const tags = actionTags(html, "span");
    expect(tags.length).toBeGreaterThanOrEqual(1);
    for (const tag of tags) expect(tag).not.toContain("data-actions-flow");
  });
});
