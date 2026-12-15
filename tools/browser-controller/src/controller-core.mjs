import crypto from "node:crypto";
import operations from "./generic-operations.json" with { type: "json" };

import { ControllerError } from "./errors.mjs";
import { notApplied, ownerControl } from "./mcp-errors.mjs";
import {
  MAX_SESSION_TTL_MS,
  MAX_WAIT_MS,
  parseBoundedMilliseconds,
  parseGeneration,
  parseID,
  parseOperationArguments,
  parseProfileID,
  parseToken,
  requireExactObject,
} from "./protocol.mjs";

const DEFAULT_SESSION_TTL_MS = 2 * 60_000;
const GENERIC_OPERATIONS = new Set(Object.keys(operations));
const PAGE_MUTATING_OPERATIONS = new Set(Object.entries(operations).filter(([, spec]) => spec.mutation).map(([name]) => name));

export class BrowserController {
  constructor({
    profileID = "default",
    clientFactory,
    loginLauncher = null,
    controllerGeneration = randomGeneration(),
    defaultSessionTTLMS = DEFAULT_SESSION_TTL_MS,
  }) {
    if (!clientFactory || typeof clientFactory.open !== "function") {
      throw new TypeError("clientFactory.open is required");
    }
    if (
      loginLauncher !== null &&
      (typeof loginLauncher.loginURL !== "function" || typeof loginLauncher.open !== "function")
    ) {
      throw new TypeError("loginLauncher is invalid");
    }
    this.profileID = parseID(profileID, "profile_id");
    this.clientFactory = clientFactory;
    this.loginLauncher = loginLauncher;
    this.controllerGeneration = parseGeneration(controllerGeneration, "controller_generation");
    this.defaultSessionTTLMS = parseBoundedMilliseconds(
      defaultSessionTTLMS,
      "default_session_ttl_ms",
      MAX_SESSION_TTL_MS,
      DEFAULT_SESSION_TTL_MS,
    );
    this.sessionGeneration = 0;
    this.active = null;
    this.changed = deferred();
    this.shuttingDown = false;
  }

  health() {
    return {
      schema_version: 1,
      state: this.shuttingDown ? "stopping" : this.active ? "busy" : "ready",
      profile_id: this.profileID,
      controller_generation: this.controllerGeneration,
      active_session: Boolean(this.active),
      versions: this.#versions(),
    };
  }

  async validateToken(input) {
    requireExactObject(input, ["profile_id", "token"]);
    parseProfileID(input.profile_id, this.profileID);
    const token = parseToken(input.token);
    const reservation = await this.#reserve(0, "validation", "validation");
    let client;
    try {
      client = await this.clientFactory.open({
        token,
        sessionID: reservation.sessionID,
        taskID: reservation.taskID,
        controllerGeneration: this.controllerGeneration,
        sessionGeneration: reservation.sessionGeneration,
        pageGeneration: 1,
      });
      await client.createTaskPage();
      reservation.pageGeneration = 1;
      await client.closeTaskPage();
      return {
        schema_version: 1,
        state: "ready",
        profile_id: this.profileID,
        controller_generation: this.controllerGeneration,
        session_generation: reservation.sessionGeneration,
        page_generation: reservation.pageGeneration,
        versions: this.#versions(),
      };
    } catch (error) {
      throw normalizeClientError(error);
    } finally {
      await client?.close().catch(() => {});
      this.#finishReservation(reservation);
      input.token = "";
    }
  }

  async acquire(input) {
    requireExactObject(
      input,
      ["profile_id", "lane", "task_id", "credential_generation", "token"],
      ["wait_timeout_ms", "session_ttl_ms"],
    );
    parseProfileID(input.profile_id, this.profileID);
    if (input.lane !== "mcp") {
      throw new ControllerError("browser_lane_unavailable", "browser lane is unavailable", {
        status: 400,
      });
    }
    const taskID = parseID(input.task_id, "task_id");
    const credentialGeneration = parseGeneration(input.credential_generation, "credential_generation");
    const token = parseToken(input.token);
    const waitMS = parseBoundedMilliseconds(input.wait_timeout_ms, "wait_timeout_ms", MAX_WAIT_MS, 0);
    const sessionTTLMS = parseBoundedMilliseconds(
      input.session_ttl_ms,
      "session_ttl_ms",
      MAX_SESSION_TTL_MS,
      this.defaultSessionTTLMS,
    );
    if (sessionTTLMS === 0) throw new ControllerError("invalid_request", "session_ttl_ms is invalid", { status: 400 });

    const reservation = await this.#reserve(waitMS, input.lane, taskID);
    let client;
    try {
      client = await this.clientFactory.open({
        token,
        sessionID: reservation.sessionID,
        taskID: reservation.taskID,
        controllerGeneration: this.controllerGeneration,
        sessionGeneration: reservation.sessionGeneration,
        pageGeneration: 1,
      });
      await client.createTaskPage();
      if (this.shuttingDown) throw new ControllerError("browser_controller_stopping", "browser controller is stopping", { status: 503, retryable: true });
      reservation.client = client;
      reservation.credentialGeneration = credentialGeneration;
      reservation.pageGeneration = 1;
      reservation.timer = setTimeout(() => {
        void this.#releaseReservation(reservation);
      }, sessionTTLMS);
      reservation.timer.unref?.();
      void client.closed.then(() => this.#clientClosed(reservation));
      return {
        schema_version: 1,
        state: "acquired",
        profile_id: this.profileID,
        lane: reservation.lane,
        session_id: reservation.sessionID,
        credential_generation: reservation.credentialGeneration,
        controller_generation: this.controllerGeneration,
        session_generation: reservation.sessionGeneration,
        page_generation: reservation.pageGeneration,
        expires_at: new Date(Date.now() + sessionTTLMS).toISOString(),
      };
    } catch (error) {
      await client?.closeTaskPage().catch(() => {});
      await client?.close().catch(() => {});
      this.#finishReservation(reservation);
      throw normalizeClientError(error);
    } finally {
      input.token = "";
    }
  }

  async release(input) {
    requireExactObject(input, ["session_id", "controller_generation", "session_generation"]);
    const sessionID = parseID(input.session_id, "session_id");
    const controllerGeneration = parseGeneration(input.controller_generation, "controller_generation");
    const sessionGeneration = parseGeneration(input.session_generation, "session_generation");
    if (controllerGeneration !== this.controllerGeneration) {
      throw new ControllerError("browser_controller_stale", "browser controller generation is stale", {
        status: 409,
      });
    }
    const active = this.active;
    if (!active || active.sessionID !== sessionID) {
      throw new ControllerError("browser_session_not_found", "browser session was not found", {
        status: 404,
      });
    }
    if (active.sessionGeneration !== sessionGeneration) {
      throw new ControllerError("browser_session_stale", "browser session generation is stale", {
        status: 409,
      });
    }
    await this.#releaseReservation(active);
    return {
      schema_version: 1,
      state: "released",
      profile_id: this.profileID,
      controller_generation: this.controllerGeneration,
      session_generation: active.sessionGeneration,
    };
  }

  async execute(input) {
    let active, operation, args;
    try {
      requireExactObject(input, [
        "session_id",
        "controller_generation",
        "session_generation",
        "page_generation",
        "operation",
        "arguments",
      ]);
      active = this.#requireActiveSession(input);
      operation = parseID(input.operation, "operation");
      if (active.lane !== "mcp" || !GENERIC_OPERATIONS.has(operation)) {
        throw new ControllerError("browser_operation_unavailable", "browser operation is unavailable", {
          status: 400,
        });
      }
      args = parseOperationArguments(input.arguments);
    } catch (error) {
      // Nothing reached the browser: a rejected request is not applied.
      throw notApplied(error);
    }
    let result;
    try {
      // While the owner holds the task's pages no operation starts.
      if (operation !== "control.status" && await active.client.ownerHoldsControl?.()) throw ownerControl();
      result = await active.client.execute(operation, args);
    } catch (error) {
      throw normalizeClientError(error);
    }
    if (PAGE_MUTATING_OPERATIONS.has(operation)) {
      active.pageGeneration++;
    }
    return {
      schema_version: 1,
      state: "completed",
      profile_id: this.profileID,
      lane: active.lane,
      session_id: active.sessionID,
      credential_generation: active.credentialGeneration,
      controller_generation: this.controllerGeneration,
      session_generation: active.sessionGeneration,
      page_generation: active.pageGeneration,
      operation,
      result,
    };
  }

  async openProviderLogin(input) {
    requireExactObject(input, ["profile_id", "task_id", "provider"], ["wait_timeout_ms"]);
    parseProfileID(input.profile_id, this.profileID);
    const taskID = parseID(input.task_id, "task_id");
    const provider = parseID(input.provider, "provider");
    const waitMS = parseBoundedMilliseconds(
      input.wait_timeout_ms,
      "wait_timeout_ms",
      MAX_WAIT_MS,
      0,
    );
    if (!this.loginLauncher) {
      throw new ControllerError("browser_script_unavailable", "browser login launcher is unavailable", {
        status: 503,
        retryable: true,
      });
    }
    // Only AI platform providers have a login page; unknown names are rejected
    // before the profile is reserved.
    const url = this.loginLauncher.loginURL(provider);

    const reservation = await this.#reserve(waitMS, "login", taskID);
    try {
      await this.loginLauncher.open(url);
      return {
        schema_version: 1,
        state: "opened",
        profile_id: this.profileID,
        provider,
        controller_generation: this.controllerGeneration,
        session_generation: reservation.sessionGeneration,
      };
    } catch (error) {
      throw normalizeClientError(error);
    } finally {
      this.#finishReservation(reservation);
    }
  }

  async shutdown() {
    if (this.shutdownPromise) return this.shutdownPromise;
    this.shuttingDown = true;
    this.#notifyWaiters();
    const reservation = this.active;
    this.shutdownPromise = (async () => {
      if (!reservation) return;
      if (reservation.lane === "mcp" && reservation.client) await this.#releaseReservation(reservation);
      else await reservation.done.promise;
    })();
    await this.shutdownPromise;
  }

  async #reserve(waitMS, lane, taskID) {
    const assertRunning = () => {
      if (this.shuttingDown) throw new ControllerError("browser_controller_stopping", "browser controller is stopping", {
        status: 503, retryable: true,
      });
    };
    assertRunning();
    const deadline = Date.now() + waitMS;
    while (this.active) {
      assertRunning();
      const remaining = deadline - Date.now();
      if (remaining <= 0) throw new ControllerError("browser_busy", "browser profile is busy", {
        status: 409, retryable: true,
      });
      await waitForDone(this.changed, remaining);
    }
    assertRunning();
    const reservation = {
      sessionID: `session_${crypto.randomUUID().replaceAll("-", "")}`,
      sessionGeneration: ++this.sessionGeneration,
      pageGeneration: 0,
      credentialGeneration: 0,
      lane,
      taskID,
      client: null,
      timer: null,
      done: deferred(),
      cleanupPromise: null,
    };
    this.active = reservation;
    return reservation;
  }

  #versions() {
    return { ...(this.clientFactory.info?.() ?? {}) };
  }

  #requireActiveSession(input) {
    const sessionID = parseID(input.session_id, "session_id");
    const controllerGeneration = parseGeneration(input.controller_generation, "controller_generation");
    const sessionGeneration = parseGeneration(input.session_generation, "session_generation");
    const pageGeneration = parseGeneration(input.page_generation, "page_generation");
    if (controllerGeneration !== this.controllerGeneration) {
      throw new ControllerError("browser_controller_stale", "browser controller generation is stale", {
        status: 409,
      });
    }
    const active = this.active;
    if (!active || active.sessionID !== sessionID) {
      throw new ControllerError("browser_session_not_found", "browser session was not found", {
        status: 404,
      });
    }
    if (active.sessionGeneration !== sessionGeneration) {
      throw new ControllerError("browser_session_stale", "browser session generation is stale", {
        status: 409,
      });
    }
    if (active.pageGeneration !== pageGeneration) {
      throw new ControllerError("browser_page_stale", "browser page generation is stale", {
        status: 409,
      });
    }
    return active;
  }

  async #releaseReservation(reservation) {
    if (reservation.cleanupPromise) return reservation.cleanupPromise;
    reservation.cleanupPromise = (async () => {
      if (reservation.timer) clearTimeout(reservation.timer);
      try {
        await reservation.client?.closeTaskPage();
      } catch {
        // The MCP process is still terminated below and the lease is released.
      }
      await reservation.client?.close().catch(() => {});
      this.#finishReservation(reservation);
    })();
    return reservation.cleanupPromise;
  }

  #finishReservation(reservation) {
    if (reservation.timer) clearTimeout(reservation.timer);
    if (this.active === reservation) this.active = null;
    reservation.done.resolve();
    this.#notifyWaiters();
  }

  #notifyWaiters() {
    const changed = this.changed;
    this.changed = deferred();
    changed.resolve();
  }

  async #clientClosed(reservation) {
    if (this.active !== reservation) return;
    await this.#releaseReservation(reservation);
  }
}

function normalizeClientError(error) {
  if (error instanceof ControllerError) return error;
  return new ControllerError("browser_extension_unavailable", "browser extension is unavailable", {
    status: 503,
    retryable: true,
    cause: error,
  });
}

function randomGeneration() {
  const bytes = crypto.randomBytes(6);
  return bytes.readUIntBE(0, 6) + 1;
}

function deferred() {
  let resolve;
  const promise = new Promise((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

async function waitForDone(done, timeoutMS) {
  let timer;
  const timedOut = new Promise((_, reject) => {
    timer = setTimeout(() => {
      reject(new ControllerError("browser_busy", "browser profile is busy", {
        status: 409,
        retryable: true,
      }));
    }, timeoutMS);
    timer.unref?.();
  });
  try {
    await Promise.race([done.promise, timedOut]);
  } finally {
    clearTimeout(timer);
  }
}
