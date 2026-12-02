import { spawn } from 'node:child_process';
import { readFile } from 'node:fs/promises';
import { createInterface } from 'node:readline';
import { setTimeout as sleep } from 'node:timers/promises';

const inputChunks = [];
for await (const chunk of process.stdin) inputChunks.push(chunk);
const input = JSON.parse(Buffer.concat(inputChunks).toString('utf8'));
const url = 'https://game-preview.invalid/';
const browser = spawn(process.argv[2], [
  '--headless=new',
  '--disable-background-networking',
  '--disable-component-update',
  '--disable-default-apps',
  '--disable-domain-reliability',
  '--disable-extensions',
  '--disable-sync',
  '--no-first-run',
  '--no-default-browser-check',
  '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE localhost',
  '--user-data-dir=./chrome',
  '--remote-debugging-port=0',
  '--window-size=1280,920',
  'about:blank',
], { stdio: ['ignore', 'ignore', 'pipe'] });

let socket;
try {
  const port = await debugPort();
  const targets = await (await fetch(`http://127.0.0.1:${port}/json/list`)).json();
  socket = new WebSocket(targets.find(target => target.type === 'page').webSocketDebuggerUrl);
  await new Promise((resolve, reject) => {
    socket.addEventListener('open', resolve, { once: true });
    socket.addEventListener('error', reject, { once: true });
  });
  const pending = new Map();
  let next = 0;
  let violation = '';
  let pageError = '';
  function send(method, params = {}) {
    const id = ++next;
    return new Promise((resolve, reject) => {
      pending.set(id, { resolve, reject });
      socket.send(JSON.stringify({ id, method, params }));
    });
  }
  socket.addEventListener('message', ({ data }) => {
    const message = JSON.parse(data);
    if (message.id !== undefined) {
      const listener = pending.get(message.id);
      if (!listener) return;
      pending.delete(message.id);
      if (message.error) listener.reject(Error(message.error.message));
      else listener.resolve(message.result);
    }
    if (message.method === 'Runtime.exceptionThrown') {
      const e = message.params.exceptionDetails;
      pageError ||= (e.exception?.description ?? e.text).split('\n')[0].slice(0, 170);
    }
    if (message.method === 'Fetch.requestPaused') {
      const { request, requestId } = message.params;
      if (request.url === url) {
        const responseHeaders = [
          { name: 'Content-Type', value: 'text/html; charset=utf-8' },
          { name: 'Content-Security-Policy', value: input.policy },
        ];
        send('Fetch.fulfillRequest', { requestId, responseCode: 200, responseHeaders, body: Buffer.from(input.html).toString('base64') }).catch(() => {});
      } else {
        if (request.url !== `${url}favicon.ico`) violation = 'The game tried to load an external resource.';
        send('Fetch.failRequest', { requestId, errorReason: 'BlockedByClient' }).catch(() => {});
      }
    }
  });
  await send('Runtime.enable');
  await send('Page.enable');
  await send('Fetch.enable', { patterns: [{ urlPattern: '*' }] });
  if (input.images) {
    await send('Page.addScriptToEvaluateOnNewDocument', { source: `
      const artworkDrawn = new Set();
      const sources = new WeakMap();
      const draw = CanvasRenderingContext2D.prototype.drawImage;
      CanvasRenderingContext2D.prototype.drawImage = function(image, ...args) {
        const result = draw.call(this, image, ...args);
        const ids = sources.get(image) || new Set();
        if (image instanceof HTMLImageElement && /^lolo-image[1-4]$/.test(image.id)) ids.add(image.id);
        const own = sources.get(this.canvas) || new Set();
        for (const id of ids) {
          own.add(id);
          if (this.canvas.isConnected && this.canvas.getClientRects().length) artworkDrawn.add(id);
        }
        sources.set(this.canvas, own);
        return result;
      };
      window.loloSmokeArtwork = () => artworkDrawn.size;
    ` });
  }
  await send('Page.navigate', { url });

  async function evaluate(expression) {
    const r = await send('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true });
    if (r.exceptionDetails) throw Error(r.exceptionDetails.exception?.description?.split('\n')[0] ?? 'Browser evaluation failed');
    return r.result.value;
  }
  async function waitFor(expression, issue, duration = 2800) {
    const expires = Date.now() + duration;
    do {
      try {
        const value = await evaluate(expression);
        if (value) return value;
      } catch {
        // The script may be in the first frame of booting.
      }
      await sleep(45);
    } while (Date.now() < expires);
    throw Error(pageError || issue);
  }
  const state = 'window.LoloGameState?.()';
  async function coordinates(id) {
    const query = JSON.stringify(id);
    return waitFor(`(() => {
      const e = document.getElementById(${query});
      if (!e || e.disabled || !e.getClientRects().length || getComputedStyle(e).visibility !== 'visible') return null;
      e.scrollIntoView({block:'nearest'});
      const {x,y,width,height} = e.getBoundingClientRect();
      if (width < 10 || height < 10) return null;
      const p = {x:x+width/2,y:y+height/2};
      return e.contains(document.elementFromPoint(p.x,p.y)) ? p : null;
    })()`, `The #${id} control is missing or covered.`);
  }
  async function click(id, touch = false) {
    const p = await coordinates(id);
    if (touch) {
      await send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [p] });
      await sleep(100);
      await send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
      return;
    }
    const position = { ...p, button: 'left', clickCount: 1 };
    await send('Input.dispatchMouseEvent', { type: 'mousePressed', ...position });
    await send('Input.dispatchMouseEvent', { type: 'mouseReleased', ...position });
  }
  async function keyboard(code) {
    const key = code === 'Space' ? ' ' : code.startsWith('Key') ? code.slice(3).toLowerCase() : code;
    const windowsVirtualKeyCode = { ArrowLeft: 37, ArrowUp: 38, ArrowRight: 39, ArrowDown: 40, Space: 32, Enter: 13 }[code] ?? key.toUpperCase().charCodeAt(0);
    const params = { key, code, windowsVirtualKeyCode, nativeVirtualKeyCode: windowsVirtualKeyCode };
    await send('Input.dispatchKeyEvent', { type: 'rawKeyDown', ...params });
    await sleep(110);
    await send('Input.dispatchKeyEvent', { type: 'keyUp', ...params });
  }

  await waitFor(`Boolean(window.Phaser?.VERSION === '4.2.1' && window.LoloAudio && ${state})`, 'Phaser, the audio runtime or LoloGameState did not load.', 5500);
  await click('game-start');
  await waitFor(`${state}?.active === true && document.querySelector('canvas')?.getClientRects().length > 0`, 'Start did not begin play on a visible canvas.');
  await waitFor(`LoloAudio.level() > .001 && LoloAudio.musicSource() === "${input.soundtrack ? 'suno' : 'scrimshaw'}"`, 'The soundtrack did not produce audio.', 5000);
  if (input.effects > 0) {
    const count = await evaluate('LoloAudio.decodedEffects()');
    if (count !== input.effects) throw Error('A bundled effect could not be decoded.');
  }
  const start = await evaluate(state);
  await keyboard(input.smoke.key);
  await waitFor(`${state}?.moves > ${Number(start.moves)}`, 'The declared keyboard key did not change gameplay.');
  await click('game-restart');
  await waitFor(`${state}?.round > ${Number(start.round)} && ${state}?.moves === 0`, 'Restart did not reset the round.');

  await send('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 2, mobile: true });
  await send('Emulation.setTouchEmulationEnabled', { enabled: true, maxTouchPoints: 1 });
  await click(input.smoke.touch, true);
  await waitFor(`${state}?.moves > 0`, 'The declared touch control did not change gameplay.');
  await click('game-mute', true);
  await waitFor(`document.getElementById('game-mute').getAttribute('aria-pressed') === 'true'`, 'Mute did not update its accessible state.');
  await sleep(350);
  if (await evaluate('LoloAudio.level()') > .001) throw Error('Mute did not silence the game.');
  if (input.images) await waitFor(`window.loloSmokeArtwork() === ${input.images}`, 'Draw each supplied game image on the visible canvas during play.');
  if (violation || pageError) throw Error(violation || pageError);
  console.log('OK: Phaser, gameplay, keyboard, touch, restart and audio');
} catch (error) {
  console.error(`FAIL: ${String(error.message).replace(/[\r\n]/g, ' ').slice(0, 300)}`);
  process.exitCode = 1;
} finally {
  socket?.close();
  browser.kill();
}

async function debugPort() {
  const lines = createInterface({ input: browser.stderr });
  try {
    for await (const line of lines) {
      const match = /DevTools listening on ws:\/\/127\.0\.0\.1:(\d+)\//.exec(line);
      if (match) return match[1];
    }
  } finally {
    lines.close();
    browser.stderr.resume();
  }
  // Recover the port if the Chromium build only writes the discovery file.
  try {
    return (await readFile('./chrome/DevToolsActivePort', 'utf8')).split('\n')[0];
  } catch {
    throw Error('Chrome did not start or could not open a sandbox.');
  }
}
