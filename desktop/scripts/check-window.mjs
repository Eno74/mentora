// Run against the installed app in the disposable Windows CI runner.
import assert from 'node:assert/strict';
import { writeFile } from 'node:fs/promises';
import { setTimeout as delay } from 'node:timers/promises';

const [port, screenshot] = process.argv.slice(2);
const deadline = Date.now() + 60_000;
let target;
while (Date.now() < deadline && !target) {
  try {
    const pages = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
    target = pages.find((page) => page.type === 'page' && new URL(page.url).hostname === '127.0.0.1'
      && new URL(page.url).pathname === '/');
  } catch {
    // WebView2 starts on the splash page while the local backend prepares the session.
  }
  if (!target) await delay(500);
}
assert.ok(target, 'Mentora did not open the local study web app');
const socket = new WebSocket(target.webSocketDebuggerUrl);
await new Promise((resolve, reject) => {
  socket.addEventListener('open', resolve, { once: true });
  socket.addEventListener('error', reject, { once: true });
});
let id = 0;
function command(method, params = {}) {
  const request = ++id;
  return new Promise((resolve, reject) => {
    const timeout = setTimeout(() => reject(new Error(`${method} timed out`)), 10000);
    function receive(event) {
      const response = JSON.parse(event.data);
      if (response.id !== request) return;
      clearTimeout(timeout);
      socket.removeEventListener('message', receive);
      if (response.error) reject(new Error(response.error.message));
      else resolve(response.result);
    }
    socket.addEventListener('message', receive);
    socket.send(JSON.stringify({ id: request, method, params }));
  });
}
async function evaluate(expression) {
  const result = await command('Runtime.evaluate', { expression, returnByValue: true });
  assert.ok(!result.exceptionDetails, 'Window interaction failed');
  return result.result.value;
}
try {
  await command('Emulation.setDeviceMetricsOverride', { width: 1280, height: 800, deviceScaleFactor: 1, mobile: false });
  while (Date.now() < deadline && !await evaluate("document.querySelector('main h1')?.textContent === '과목'")) {
    await delay(250);
  }
  assert.equal(await evaluate("document.querySelector('main h1')?.textContent"), '과목');
  await evaluate("document.querySelector('nav a[href=\"#/settings\"]').click()");
  while (Date.now() < deadline && !await evaluate("document.querySelector('main h1')?.textContent === '설정'")) {
    await delay(250);
  }
  assert.equal(await evaluate("document.querySelector('main h1')?.textContent"), '설정');
  assert.ok(await evaluate('document.documentElement.scrollWidth <= innerWidth'));
  // At 1280 the menu is the sidebar beside the page, not the bar over it.
  assert.equal(await evaluate("getComputedStyle(document.querySelector('.side-slot')).display"), 'flex');
  const { data } = await command('Page.captureScreenshot');
  await writeFile(screenshot, Buffer.from(data, 'base64'));
} finally {
  socket.close();
}
