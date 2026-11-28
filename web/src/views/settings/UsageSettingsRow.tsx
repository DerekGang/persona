// Settings' way to every subscription window while the sidebar card is hidden below its attention threshold.
import { useRef, useState } from "react";
import { t } from "../../i18n";
import { useUsageWindows } from "../../lib/usage-windows";
import { Button } from "../../ui/atoms";
import { lazyDialog } from "../LazyOverlay";
import { Row } from "./SettingsParts";

const UsagePopover = lazyDialog<{ open: boolean; accounts: ReturnType<typeof useUsageWindows>; anchor?: HTMLElement | null; onClose: () => void }>(
  () => import("../UsagePopover").then((m) => ({ open, accounts, anchor, onClose }) => <m.UsagePopover open={open} accounts={accounts} anchor={anchor} onClose={onClose} />),
);

export function UsageSettingsRow() {
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const accounts = useUsageWindows();
  return (
    <>
      <Row label={t("usage.title")} hint={t("usage.settings_hint")} wrapHint anchor="usage">
        <Button ref={trigger} onClick={() => setOpen(true)}>{t("usage.view_all")}</Button>
      </Row>
      <UsagePopover open={open} accounts={accounts} anchor={trigger.current} onClose={() => setOpen(false)} />
    </>
  );
}
