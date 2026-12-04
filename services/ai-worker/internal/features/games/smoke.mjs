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
let checkingGame = false;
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
      const used = new Set(), copies = new WeakMap();
      const originals = () => [...document.querySelectorAll('img[id^="lolo-image"]')];
      const visible = el => el?.isConnected && el.getClientRects().length && getComputedStyle(el).visibility === 'visible';
      function ids(image) {
        const original = image instanceof HTMLImageElement && originals().find(el => el.src === image.src);
        return original ? [original.id] : copies.get(image) || [];
      }
      function record(canvas, images) {
        const marks = new Set(copies.get(canvas));
        for (const id of images) marks.add(id);
        copies.set(canvas, marks);
        if (visible(canvas)) for (const id of marks) used.add(id);
      }
      const draw = CanvasRenderingContext2D.prototype.drawImage;
      CanvasRenderingContext2D.prototype.drawImage = function(image, ...args) {
        const result = draw.call(this, image, ...args);
        record(this.canvas, ids(image));
        return result;
      };
      for (const gl of [window.WebGLRenderingContext, window.WebGL2RenderingContext]) {
        if (!gl) continue;
        for (const name of ['texImage2D', 'texSubImage2D']) {
          const upload = gl.prototype[name];
          gl.prototype[name] = function(...args) {
            const result = upload.apply(this, args);
            record(this.canvas, ids(args.at(-1)));
            return result;
          };
        }
      }
      const bitmap = window.createImageBitmap;
      window.createImageBitmap = async function(image, ...args) {
        const result = await bitmap.call(window, image, ...args);
        copies.set(result, ids(image));
        return result;
      };
      window.loloSmokeArtwork = () => {
        for (const el of document.querySelectorAll('body *')) {
          if (!visible(el)) continue;
          for (const id of ids(el)) used.add(id);
          const css = getComputedStyle(el).backgroundImage;
          if (css !== 'none') for (const img of originals()) if (css.includes(img.src)) used.add(img.id);
        }
        return used.size;
      };
    ` });
  }
  checkingGame = true;
  console.log('Checking game preview');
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
  async function point(selector, x = .5, y = .5) {
    return waitFor(`(() => {
      const e = document.querySelector(${JSON.stringify(selector)});
      if (!e || e.disabled || !e.getClientRects().length || getComputedStyle(e).visibility !== 'visible') return null;
      e.scrollIntoView({block:'nearest'});
      const r = e.getBoundingClientRect();
      if (!r.width || !r.height) return null;
      const p = {x:r.x+r.width*${x}, y:r.y+r.height*${y}};
      return e.contains(document.elementFromPoint(p.x,p.y)) ? p : null;
    })()`, `The player cannot reach ${selector}.`);
  }
  async function perform(action) {
    if (action.key) {
      const {key} = action;
      const code = action.code ?? (/^[a-z]$/i.test(key) ? 'Key' + key.toUpperCase() : key === ' ' ? 'Space' : key);
      const params = { key, code };
      await send('Input.dispatchKeyEvent', {type:'keyDown', ...params, text:key.length === 1 ? key : ''});
      await sleep(110);
      await send('Input.dispatchKeyEvent', {type:'keyUp', ...params});
      return;
    }
    const start = await point(action.target, action.x, action.y);
    const end = action.to_x === undefined ? start : await point(action.target, action.to_x, action.to_y);
    if (action.touch) {
      await send('Emulation.setTouchEmulationEnabled', {enabled:true, maxTouchPoints:1});
      await send('Input.dispatchTouchEvent', {type:'touchStart', touchPoints:[start]});
      if (end !== start) await send('Input.dispatchTouchEvent', {type:'touchMove', touchPoints:[end]});
      await sleep(80);
      await send('Input.dispatchTouchEvent', {type:'touchEnd', touchPoints:[]});
    } else {
      await send('Input.dispatchMouseEvent', {type:'mousePressed', ...start, button:'left', buttons:1, clickCount:1});
      if (end !== start) await send('Input.dispatchMouseEvent', {type:'mouseMoved', ...end, button:'left', buttons:1});
      await send('Input.dispatchMouseEvent', {type:'mouseReleased', ...end, button:'left', clickCount:1});
    }
  }

  const check = 'window.LoloGameCheck()';
  await waitFor("typeof window.LoloGameCheck === 'function' && [...document.body.children].some(el => el.getClientRects().length)", 'The game did not render or expose its play check.', 5500);
  for (const action of input.smoke.slice(0, -1)) await perform(action);
  if (await evaluate(check) !== false) throw Error('The gameplay check must be false before the final player action.');
  await perform(input.smoke.at(-1));
  await waitFor(`${check} === true`, 'The final player action did not achieve the declared gameplay result.');
  if (input.music) {
    await waitFor(`LoloAudio.level() > .001 && LoloAudio.musicSource() === "${input.soundtrack ? 'suno' : 'scrimshaw'}"`, 'The requested soundtrack did not play.', 5000);
  }
  if (input.effects) {
    await waitFor(`LoloAudio.decodedEffects() === ${input.effects}`, 'A bundled effect could not be decoded.');
  }
  if (input.images) await waitFor(`window.loloSmokeArtwork() === ${input.images}`, 'Show the supplied artwork during the play check.');
  if (violation || pageError) throw Error(violation || pageError);
  console.log('OK: browser gameplay check passed');
} catch (error) {
  console.error(`${checkingGame ? 'FAIL' : 'BROWSER'}: ${String(error.message).replace(/[\r\n]/g, ' ').slice(0, 300)}`);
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
