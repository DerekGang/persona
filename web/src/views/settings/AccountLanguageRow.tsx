// Settings › General › Appearance › Assistant and hub reply language (docs/protocol/i18n.md): account-wide, explicit,
// and separate from this browser's UI language. Only this control calls the Hub setting; LanguageRow stays local.
import { useCallback, useEffect, useRef, useState } from "react";
import { LANG_NAMES, LANGS, t } from "../../i18n";
import { api, errorText, isAbort, onCredentialChange } from "../../lib/api";
import { Spinner, toast } from "../../ui/atoms";
import { Row, RowFailed } from "./SettingsParts";

type AccountLanguage = { locale: string; configured: boolean };
type State = "loading" | "unsupported" | AccountLanguage | { error: string };

function missingRoute(e: unknown): boolean {
  return typeof e === "object" && e !== null && "status" in e && (e.status === 404 || e.status === 405);
}

export function AccountLanguageRow() {
  const [state, setState] = useState<State>("loading");
  const [busy, setBusy] = useState(false);
  const latest = useRef(0);
  const abort = useRef<AbortController | null>(null);

  const load = useCallback(() => {
    const id = ++latest.current;
    abort.current?.abort();
    const controller = new AbortController();
    abort.current = controller;
    setBusy(false);
    setState("loading");
    api<AccountLanguage>("/settings/account-language", { signal: controller.signal }).then(
      (r) => {
        if (id === latest.current) setState(r);
      },
      (e) => {
        if (id !== latest.current || isAbort(e)) return;
        setState(missingRoute(e) ? "unsupported" : { error: errorText(e) });
      },
    );
  }, []);

  useEffect(() => {
    load();
    const stop = onCredentialChange(load);
    return () => {
      stop();
      latest.current++;
      abort.current?.abort();
    };
  }, [load]);

  const choose = async (locale: string) => {
    if (typeof state !== "object" || !("locale" in state) || locale === state.locale) return;
    const previous = state;
    const id = ++latest.current;
    abort.current?.abort();
    setBusy(true);
    setState({ ...previous, locale, configured: true });
    try {
      const next = await api<AccountLanguage>("/settings/account-language", { method: "PUT", json: { locale } });
      if (id === latest.current) setState(next);
    } catch (e) {
      if (id !== latest.current) return;
      setState(previous);
      if (!isAbort(e)) toast(t("language.account_save_failed", { error: errorText(e) }), "error");
    } finally {
      if (id === latest.current) setBusy(false);
    }
  };

  const label = t("language.account_label");
  const hint = typeof state === "object" && "locale" in state && !state.configured ? t("language.account_unset_hint") : t("language.account_hint");
  if (typeof state === "object" && "error" in state) {
    return (
      <div data-settings-row="account-language">
        <RowFailed text={t("language.account_load_failed")} retry={t("language.retry")} onRetry={load} />
      </div>
    );
  }
  return (
    <Row label={label} hint={state === "unsupported" ? t("language.account_unsupported") : hint} wrapHint stackOnNarrow anchor="account-language">
      {state === "loading" ? (
        <Spinner />
      ) : state === "unsupported" ? null : (
        <select
          value={state.locale}
          onChange={(e) => void choose(e.target.value)}
          disabled={busy}
          className="h-8 min-w-[140px] rounded-control bg-field px-2.5 text-[12.5px] text-ink shadow-inset-field outline-none focus:shadow-[inset_0_0_0_1px_var(--accent)] disabled:opacity-60 max-sm:w-full"
          aria-label={label}
        >
          {LANGS.map((l) => (
            <option key={l} value={l} lang={l}>
              {LANG_NAMES[l]}
            </option>
          ))}
        </select>
      )}
    </Row>
  );
}
