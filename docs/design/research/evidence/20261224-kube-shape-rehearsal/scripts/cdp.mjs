// One action on the headless browser's page, over the DevTools protocol.
//   node cdp.mjs goto <url> | eval <js> | text | url | shot <file> | type <selector> <file-or-=value> | click <selector>
import { readFileSync, writeFileSync } from "node:fs";

const port = process.env.CDP_PORT ?? "19222";
const [action, a, b] = process.argv.slice(2);
const targets = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
const page = targets.find((t) => t.type === "page");
const ws = new WebSocket(page.webSocketDebuggerUrl);
await new Promise((ok, no) => {
  ws.onopen = ok;
  ws.onerror = no;
});
let id = 0;
const waiting = new Map();
ws.onmessage = (event) => {
  const message = JSON.parse(event.data);
  waiting.get(message.id)?.(message);
  waiting.delete(message.id);
};
const send = (method, params = {}) =>
  new Promise((ok, no) => {
    waiting.set(++id, (m) => (m.error ? no(new Error(m.error.message)) : ok(m.result)));
    ws.send(JSON.stringify({ id, method, params }));
  });
const run = async (expression) => {
  const r = await send("Runtime.evaluate", { expression, returnByValue: true, awaitPromise: true });
  if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description ?? r.exceptionDetails.text);
  return r.result.value;
};
const settle = () => new Promise((ok) => setTimeout(ok, 2500));
const element = (selector) => `document.querySelector(${JSON.stringify(selector)})`;

if (action === "goto") {
  const r = await send("Page.navigate", { url: a });
  if (r.errorText) throw new Error(r.errorText);
  await settle();
} else if (action === "forget") {
  await send("Network.clearBrowserCookies"); // signs the browser's person out of the provider
} else if (action === "eval") {
  console.log(JSON.stringify(await run(a)));
} else if (action === "text") {
  console.log(await run("document.body.innerText"));
} else if (action === "url") {
  console.log((await run("location.href")).split("?")[0]);
} else if (action === "shot") {
  const r = await send("Page.captureScreenshot", { format: "png" });
  writeFileSync(a, Buffer.from(r.data, "base64"));
} else if (action === "type") {
  const value = b.startsWith("=") ? b.slice(1) : readFileSync(b, "utf8").trim();
  await run(`(() => { const e = ${element(a)}; e.focus(); e.value = ""; })()`);
  await send("Input.insertText", { text: value });
} else if (action === "click") {
  await run(`${element(a)}.click()`);
  await settle();
} else {
  throw new Error(`unknown action ${action}`);
}
ws.close();
