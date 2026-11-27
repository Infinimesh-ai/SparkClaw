import path from "node:path";
import { spawn as spawnProcess } from "node:child_process";

import { aiPlatformURL } from "./ai-platform-login.mjs";
import { ControllerError } from "./errors.mjs";

// Opens an AI platform login page in the persistent profile for the owner to
// sign in by hand. The Controller holds the profile reservation meanwhile.
export class BrowserLoginLauncher {
  constructor({ executablePath = "", userDataDir = "", electronAdapter = null, extraEnv = {}, spawn = spawnProcess } = {}) {
    this.executablePath = executablePath;
    this.userDataDir = userDataDir;
    this.electronAdapter = electronAdapter;
    this.extraEnv = extraEnv;
    this.spawn = spawn;
  }

  loginURL(provider) {
    return aiPlatformURL(provider);
  }

  async open(url) {
    if (!path.isAbsolute(this.executablePath) || !path.isAbsolute(this.userDataDir)) {
      throw new ControllerError("browser_extension_unavailable", "Browser launcher is unavailable", { status: 503 });
    }
    const env = { ...process.env, ...this.extraEnv };
    for (const key of Object.keys(env)) {
      if (key.startsWith("PLAYWRIGHT_MCP_") || key === "PLAYWRIGHT_CLI_SESSION") delete env[key];
    }
    if (this.electronAdapter) {
      env.SPARKCLAW_ELECTRON_ADAPTER_SOCKET = this.electronAdapter.socketPath;
      env.SPARKCLAW_ELECTRON_ADAPTER_SECRET_FILE = this.electronAdapter.secretPath;
    }
    const child = this.spawn(this.executablePath, [`--user-data-dir=${this.userDataDir}`, url], {
      env, detached: true, stdio: "ignore", windowsHide: true,
    });
    await new Promise((resolve, reject) => { child.once("spawn", resolve); child.once("error", reject); });
    child.unref();
  }
}
