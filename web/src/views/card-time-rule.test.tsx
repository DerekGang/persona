// @vitest-environment jsdom
// #23768: the six Agent-chat card/row times listed in the issue must follow the one time rule
// (DESIGN_SYSTEM 5.8 / #23234, shared spec/fixtures/time-rule/cases.json via lib/format.when and ui/When):
// within the local calendar day the relative words, before today the date, with the exact moment on hover and for
// screen readers. The two future deadline sites (DecisionRow defaultLine, ShellQuestionCard) stay on clock() by scope.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { initI18n, t } from "../i18n";
import { when, whenExact } from "../lib/format";
import type { FeedItem } from "../lib/feed";
import type { Item } from "../lib/types";
import { draftTasks } from "./assistant/Tasks";
import MessageDraft from "./assistant/MessageDraft";
import { lastActive } from "./assistant/Handoff";
import { RefusalNotice } from "./chat/RefusalNotice";

const src = (p: string) => readFileSync(join(__dirname, p), "utf8");

const DECISION_ROW = src("assistant/DecisionRow.tsx");
const MESSAGE_DRAFT = src("assistant/MessageDraft.tsx");
const DELEGATED = src("chat/Delegated.tsx");
const HANDOFF = src("assistant/Handoff.tsx");
const REFUSAL = src("chat/RefusalNotice.tsx");

describe("#23768 source contract: the six sites use the one time rule", () => {
  it("DecisionRow source sentence uses when(from.at), while the future deadline keeps clock()", () => {
    expect(DECISION_ROW).toMatch(/import \{[^}]*\bwhen\b[^}]*\} from "\.\.\/\.\.\/lib\/format";/);
    expect(DECISION_ROW).toContain("const date = when(from.at) || loc;");
    // The default-line deadline (a future moment) is explicitly out of scope and stays on clock.
    expect(DECISION_ROW).toContain("clock(ask.deadline)");
  });

  it("MessageDraft renders <When> for the sent time instead of a clock string", () => {
    expect(MESSAGE_DRAFT).toContain('import { When } from "../../ui/When";');
    expect(MESSAGE_DRAFT).toContain('<When at={sent.at} className="ml-auto font-normal text-ink-3" />');
    expect(MESSAGE_DRAFT).not.toContain("clock(sent.at)");
  });

  it("Delegated history rows render <When> for the answer time instead of ago()", () => {
    expect(DELEGATED).toContain('import { When } from "../../ui/When";');
    expect(DELEGATED).toContain('<When at={new Date(d.at).toISOString()} className="mb-1 block text-[11px] text-ink-3" />');
    expect(DELEGATED).not.toContain("ago(new Date(d.at).toISOString())");
  });

  it("Handoff lastActive builds both compact and full forms from when()", () => {
    expect(HANDOFF).toContain('import { stateOf, when } from "../../lib/format";');
    expect(HANDOFF).toContain("const words = when(at, now);");
    expect(HANDOFF).toContain("return compact ? words : t(\"assistant-tasks.handoff_last_active\", { when: words });");
    expect(HANDOFF).not.toContain("ago(");
  });

  it("RefusalNotice puts whenExact on both hover titles", () => {
    expect(REFUSAL).toContain('import { whenExact } from "../../lib/format";');
    expect(REFUSAL).not.toContain("clock(item.ts)");
    expect(REFUSAL.match(/title=\{whenExact\(item\.ts\)\}/g)).toHaveLength(2);
  });
});

describe("#23768 behavior: lastActive speaks the rule's date before today", () => {
  // Pin the calendar timezone so the cross-day date form is deterministic on any CI runner.
  const savedTZ = process.env.TZ;
  beforeEach(() => {
    process.env.TZ = "Asia/Shanghai";
  });
  afterEach(() => {
    if (savedTZ === undefined) delete process.env.TZ;
    else process.env.TZ = savedTZ;
  });
  // Fixed instants: now 2026-12-05 10:00 +08; the activity is 2026-12-02 18:20 +08 (three calendar days before).
  const now = Date.parse("2026-12-05T10:00:00+08:00");
  const threeDaysAgo = "2026-12-02T18:20:00+08:00";

  it("full form wraps the rule words in the existing last-active sentence", async () => {
    await initI18n("zh-Hans");
    const words = when(threeDaysAgo, now);
    expect(words).toBe("12月2日"); // the rule's date, not ago()'s "3 天前"
    expect(lastActive({ updated_at: threeDaysAgo }, now, false)).toBe(
      t("assistant-tasks.handoff_last_active", { when: words }),
    );
  });

  it("compact (phone narrow card) returns the same rule words, not the short relative form", () => {
    expect(lastActive({ updated_at: threeDaysAgo }, now, true)).toBe(when(threeDaysAgo, now));
    expect(lastActive({ updated_at: threeDaysAgo }, now, true)).not.toContain("天前");
  });

  it("keeps the existing just-now sentence for a 10-second-old activity", () => {
    const recent = new Date(now - 10_000).toISOString();
    expect(lastActive({ activity_at: recent }, now)).toBe(t("assistant-tasks.handoff_active_now"));
  });
});

describe("#23768 markup: the card sites carry <time> with the exact hover moment", () => {
  it("MessageDraft's sent heading renders a <time dateTime title=whenExact> with rule words", () => {
    const sentAt = "2026-11-04T10:23:00Z";
    const item = {
      id: "m1", conversation: "c1", at: new Date().toISOString(), kind: "message", ref: "example:1",
      body: { source: "github", sender: "reviewer", text: "clearBadges?", draft: "draft", sent_at: sentAt, sent: "已回复" },
    } as unknown as FeedItem;
    const html = renderToStaticMarkup(<MessageDraft tasks={draftTasks} item={item} />);
    expect(html).toContain("<time");
    // React server markup keeps the dateTime prop casing in this render path; match the attribute case-insensitively.
    expect(html).toMatch(new RegExp(`datetime="${sentAt.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}"`, "i"));
    expect(html).toContain(`title="${whenExact(sentAt)}"`);
    // Before today the rule writes the date (zh-Hans catalog is loaded by the vitest setup).
    expect(html).toContain("11月4日");
  });

  it("RefusalNotice's card title is the exact moment via whenExact", () => {
    const ts = "2026-12-04T10:20:00+08:00";
    const item: Item = {
      id: "r1", seq: 3, role: "system", kind: "notice", text: "refused", ts,
      model_refusal: { subtype: "model_refusal", text: "refused words" },
    } as unknown as Item;
    const html = renderToStaticMarkup(<RefusalNotice item={item} />);
    const title = html.match(/data-testid="refusal-notice" title="([^"]*)"/)?.[1];
    expect(title).toBe(whenExact(ts));
    expect(title).toContain("2026");
  });
});
