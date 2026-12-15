// The toolbar popup of a task tab: who uses the browser now and the one
// button that swaps control.
const status = document.querySelector("#control-status");
const button = document.querySelector("#control-swap");

const COPY = {
  agent: { status: "SparkX 正在使用浏览器", button: "接管" },
  switching: { status: "正在交接控制权…", button: "" },
  owner: { status: "你正在使用浏览器", button: "交还" },
  none: { status: "这不是任务页面", button: "" },
};

let tabId = null;

async function render() {
  const response = await chrome.runtime.sendMessage({ type: "sparkclawGetControl", tabId }).catch(() => null);
  const state = COPY[response?.state] ? response.state : "none";
  status.textContent = COPY[state].status;
  button.textContent = COPY[state].button;
  button.hidden = !COPY[state].button;
  button.className = state === "agent" ? "attention" : "";
  if (state === "switching") setTimeout(render, 300);
}

button.addEventListener("click", async () => {
  button.disabled = true;
  await chrome.runtime.sendMessage({ type: "sparkclawSwapControl", tabId }).catch(() => null);
  button.disabled = false;
  await render();
});

const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
tabId = Number.isInteger(tab?.id) ? tab.id : null;
await render();
