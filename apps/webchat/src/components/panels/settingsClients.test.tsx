// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { dictionaries } from "../../i18n";
import { SettingsPanel } from "./settings";

beforeEach(() => vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true));
afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals(); });

const props = {
  runtimeConfig: null, ownerProfile: null, connectors: [], notificationBindings: [],
  onUpdateOwner: vi.fn(), onStartNotificationBinding: vi.fn(), onRefreshNotificationBinding: vi.fn(),
  onOpenNotificationBindingBrowser: vi.fn(), onRevokeNotificationBinding: vi.fn(), onUpdateConnector: vi.fn(), onUpdatePolicy: vi.fn(),
};

it("keeps this device's sign-out in Devices without listing or issuing credentials", async () => {
  const fetch = vi.fn(() => { throw new Error("no request expected"); });
  vi.stubGlobal("fetch", fetch);
  const onLogout = vi.fn().mockRejectedValueOnce(new Error("offline")).mockResolvedValue(undefined);
  const host = document.createElement("div"), root = createRoot(host);
  try {
    await act(async () => root.render(<SettingsPanel {...props} section="devices" text={dictionaries.en} language="en" onLogout={onLogout} />));
    expect(fetch).not.toHaveBeenCalled();
    expect(host.textContent).not.toContain(dictionaries.en.settings.clients);
    const signOut = [...host.querySelectorAll<HTMLButtonElement>("button.clientLogout")];
    expect(signOut).toHaveLength(1);
    expect(host.querySelectorAll("button")).toHaveLength(1);
    await act(async () => signOut[0].click());
    expect(host.querySelector('[role="alert"]')?.textContent).toBe(dictionaries.en.settings.clientLogoutFailed);
    await act(async () => signOut[0].click());
    expect(onLogout).toHaveBeenCalledTimes(2);
    expect(host.querySelector('[role="alert"]')).toBeNull();
  } finally { await act(async () => root.unmount()); }
});

it("renders an empty Devices section without a sign-out callback", async () => {
  const host = document.createElement("div"), root = createRoot(host);
  try {
    await act(async () => root.render(<SettingsPanel {...props} section="devices" text={dictionaries.zh} language="zh" />));
    expect(host.querySelector(".clientLogout")).toBeNull();
    expect(host.querySelector(".settingsPanel")).not.toBeNull();
  } finally { await act(async () => root.unmount()); }
});
