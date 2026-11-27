import { asControllerError, publicError } from "./errors.mjs";
import { startControllerUnixServer, readJSON, rejectQuery, writeJSON } from "./http-primitives.mjs";

export function createRequestHandler(controller) {
  return async function requestHandler(request, response) {
    try {
      const url = new URL(request.url ?? "/", "http://browser-controller.local");
      if (request.method === "GET" && url.pathname === "/v1/health") {
        rejectQuery(url);
        return writeJSON(response, 200, controller.health());
      }
      if (request.method === "POST" && url.pathname === "/v1/validate-token") {
        rejectQuery(url);
        return writeJSON(response, 200, await controller.validateToken(await readJSON(request)));
      }
      if (request.method === "POST" && url.pathname === "/v1/acquire") {
        rejectQuery(url);
        return writeJSON(response, 201, await controller.acquire(await readJSON(request)));
      }
      if (request.method === "POST" && url.pathname === "/v1/release") {
        rejectQuery(url);
        return writeJSON(response, 200, await controller.release(await readJSON(request)));
      }
      if (request.method === "POST" && url.pathname === "/v1/execute") {
        rejectQuery(url);
        return writeJSON(response, 200, await controller.execute(await readJSON(request)));
      }
      if (request.method === "POST" && url.pathname === "/v1/open-provider-login") {
        rejectQuery(url);
        return writeJSON(response, 200, await controller.openProviderLogin(await readJSON(request)));
      }
      return writeJSON(response, 404, {
        error: "browser controller route was not found",
        code: "not_found",
        retryable: false,
      });
    } catch (error) {
      const safe = asControllerError(error);
      return writeJSON(response, safe.status, publicError(safe));
    }
  };
}

export function startUnixServer({ socketPath, controller }) {
  return startControllerUnixServer({ socketPath, controller, requestHandler: createRequestHandler(controller) });
}
