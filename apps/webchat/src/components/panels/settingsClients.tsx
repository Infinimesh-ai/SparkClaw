import { CircleAlert, LogOut } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import type { Copy as CopyText } from "../../i18n";

// Devices join and leave through the console (D8); Settings keeps only this
// device's own sign-out.
export function ClientLogoutSettings({ text, onLogout }: { text: CopyText; onLogout: () => Promise<void> }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const mounted = useRef(false);
  const action = useRef(false);

  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);

  async function logout() {
    if (action.current) return;
    action.current = true;
    setBusy(true);
    setError("");
    try { await onLogout(); }
    catch { if (mounted.current) setError(text.settings.clientLogoutFailed); }
    finally { action.current = false; if (mounted.current) setBusy(false); }
  }

  return <article className="settingsBlock clientSettings">
    {error && <p className="credentialValidationFeedback error" role="alert">
      <span className="credentialValidationIcon" aria-hidden="true"><CircleAlert size={18} strokeWidth={1.75} /></span>
      <span className="credentialValidationCopy">{error}</span>
    </p>}
    <button type="button" className="ghost clientLogout" disabled={busy} onClick={() => void logout()}><LogOut size={14} /> {text.settings.logoutClient}</button>
  </article>;
}
