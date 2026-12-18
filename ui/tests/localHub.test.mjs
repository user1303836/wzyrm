import assert from 'node:assert/strict';
import { test } from 'node:test';
import { testHubConnection } from '../src/lib/api.ts';
import {
  extractErrorMessage,
  formatLocalHubException,
  formatLocalHubStatusError,
  isRawTransportError,
  localHubLogRevealLabel,
  localHubPresentation,
  verifyLocalHubConnection
} from '../src/lib/localHub.ts';

function status(overrides = {}) {
  return {
    reachable: false,
    running_managed: false,
    url: 'http://127.0.0.1:7433',
    binary_path: 'C:\\Program Files\\wzyrm\\wzyrmd.exe',
    version: null,
    server_role: null,
    library_id: null,
    warning: null,
    error: null,
    log_path: 'C:\\Users\\alice\\AppData\\Local\\com.wzyrm.desktop\\logs\\wzyrmd.log',
    ...overrides
  };
}

test('formatLocalHubStatusError replaces raw reqwest/transport errors with calm plain English', () => {
  const rawReqwest = 'error sending request for url (http://127.0.0.1:7433/api/v1/health)';
  assert.equal(isRawTransportError(rawReqwest), true);

  const formatted = formatLocalHubStatusError(status({ error: rawReqwest }));
  assert.doesNotMatch(formatted.summary, /error sending request|\/api\/v1\/health/i);
  assert.match(formatted.summary, /port 7433/i);
  assert.equal(formatted.detail, null);
  assert.equal(formatted.logPath, 'C:\\Users\\alice\\AppData\\Local\\com.wzyrm.desktop\\logs\\wzyrmd.log');

  const startingRaw = formatLocalHubStatusError(status({
    running_managed: true,
    error: rawReqwest
  }));
  assert.match(startingRaw.summary, /still starting/i);
  assert.doesNotMatch(startingRaw.summary, /error sending request/i);
  assert.equal(startingRaw.detail, null);
});

test('formatLocalHubStatusError preserves actionable daemon diagnostics and missing-binary guidance', () => {
  const portBusy = formatLocalHubStatusError(status({
    error: 'Port 7433 is already in use by another app.\nlisten tcp 127.0.0.1:7433: bind: address already in use'
  }));
  assert.equal(portBusy.summary, 'Port 7433 is already in use by another app.');
  assert.equal(portBusy.detail, 'listen tcp 127.0.0.1:7433: bind: address already in use');
  assert.equal(isRawTransportError(portBusy.summary), false);

  const exited = formatLocalHubStatusError(status({
    error: 'wzyrmd exited during startup (exit code 1): failed to open database'
  }));
  assert.equal(exited.summary, 'wzyrmd exited during startup (exit code 1): failed to open database');
  assert.equal(exited.detail, null);

  const missing = formatLocalHubStatusError(status({ binary_path: null, error: null, log_path: null }));
  assert.match(missing.summary, /wzyrmd/i);
  assert.equal(missing.logPath, null);
});

test('formatLocalHubException handles Tauri string rejections without swallowing spawn details', () => {
  assert.equal(extractErrorMessage('plain tauri rejection', 'fallback'), 'plain tauri rejection');
  assert.equal(extractErrorMessage(new Error('boom'), 'fallback'), 'boom');
  assert.equal(extractErrorMessage({ message: 'object error' }, 'fallback'), 'object error');
  assert.equal(extractErrorMessage('   ', 'fallback'), 'fallback');

  const spawnErr = formatLocalHubException(
    "failed to spawn wzyrmd at 'C:\\Program Files\\wzyrm\\wzyrmd.exe': Access is denied. (os error 5)",
    '/tmp/wzyrmd.log'
  );
  assert.equal(spawnErr.summary, 'Could not launch the local hub service on this computer.');
  assert.match(spawnErr.detail ?? '', /Access is denied/);
  assert.equal(spawnErr.logPath, '/tmp/wzyrmd.log');

  const rawErr = formatLocalHubException(
    'error sending request for url (http://127.0.0.1:7433/api/v1/health)'
  );
  assert.doesNotMatch(rawErr.summary, /error sending request/i);
  assert.equal(rawErr.detail, null);
});

test('localHubPresentation reflects stopped, starting, slow cold-start, and live-recovered states consistently', () => {
  const stopped = localHubPresentation({
    inTauri: true,
    probe: status(),
    wsConnected: false,
    isCurrentlyLocal: true,
    starting: false,
    connecting: false,
    slowStart: false
  });
  assert.deepEqual(stopped, {
    state: 'stopped',
    statusText: 'Local hub is stopped.',
    hintText: null,
    buttonLabel: 'Start & Use Local Hub',
    showGreenDot: false
  });

  const startingFast = localHubPresentation({
    inTauri: true,
    probe: status(),
    wsConnected: false,
    isCurrentlyLocal: true,
    starting: true,
    connecting: true,
    slowStart: false
  });
  assert.equal(startingFast.state, 'starting');
  assert.equal(startingFast.statusText, 'Starting local hub…');
  assert.equal(startingFast.hintText, null);
  assert.equal(startingFast.buttonLabel, 'Starting local hub…');

  const startingSlow = localHubPresentation({
    inTauri: true,
    probe: status({ running_managed: true }),
    wsConnected: false,
    isCurrentlyLocal: true,
    starting: true,
    connecting: true,
    slowStart: true
  });
  assert.equal(startingSlow.state, 'starting');
  assert.match(startingSlow.hintText ?? '', /First launch can take a few seconds/i);

  const managedBooting = localHubPresentation({
    inTauri: true,
    probe: status({ running_managed: true }),
    wsConnected: false,
    isCurrentlyLocal: true,
    starting: false,
    connecting: false,
    slowStart: false
  });
  assert.equal(managedBooting.state, 'starting');
  assert.equal(managedBooting.statusText, 'Local hub is starting…');
  assert.equal(managedBooting.buttonLabel, 'Connect Local Hub');

  // If WS connects while probe is still stale, never contradict the green dot with "stopped".
  const recovered = localHubPresentation({
    inTauri: true,
    probe: status({ reachable: false }),
    wsConnected: true,
    isCurrentlyLocal: true,
    starting: false,
    connecting: false,
    slowStart: false
  });
  assert.equal(recovered.state, 'ready');
  assert.equal(recovered.showGreenDot, true);
  assert.equal(recovered.statusText, 'Local hub is already running and ready.');
  assert.equal(recovered.buttonLabel, 'Use This Computer');

  const warning = localHubPresentation({
    inTauri: true,
    probe: status({ reachable: true, warning: 'Older local hub detected.' }),
    wsConnected: true,
    isCurrentlyLocal: true,
    starting: false,
    connecting: false,
    slowStart: false
  });
  assert.equal(warning.state, 'warning');
  assert.equal(warning.statusText, 'Older local hub detected.');
  assert.equal(warning.showGreenDot, true);
});

test('verifyLocalHubConnection retries transient post-start hiccups and stops on auth errors or abort', async () => {
  const seenDelays = [];
  let calls = 0;
  const recovered = await verifyLocalHubConnection(
    'http://127.0.0.1:7433',
    async () => {
      calls++;
      if (calls < 3) return { ok: false, error: 'transient', retryable: true };
      return { ok: true, status: { hub: { library_id: 'lib-local' } } };
    },
    {
      delaysMs: [150, 400],
      wait: async (ms) => { seenDelays.push(ms); }
    }
  );
  assert.equal(recovered.ok, true);
  assert.equal(calls, 3);
  assert.deepEqual(seenDelays, [150, 400]);

  let authCalls = 0;
  const authFailed = await verifyLocalHubConnection(
    'http://127.0.0.1:7433',
    async () => {
      authCalls++;
      return { ok: false, error: 'token required', retryable: false };
    },
    {
      wait: async () => { throw new Error('wait should not run'); }
    }
  );
  assert.equal(authFailed.ok, false);
  assert.equal(authCalls, 1);

  const ctrl = new AbortController();
  ctrl.abort();
  const aborted = await verifyLocalHubConnection(
    'http://127.0.0.1:7433',
    async () => { throw new Error('should not run when aborted'); },
    { signal: ctrl.signal }
  );
  assert.equal(aborted.ok, false);
});

test('testHubConnection uses local-hub copy on loopback failures and remote copy on non-loopback', async (t) => {
  t.mock.method(globalThis, 'fetch', async () => {
    throw new TypeError('Failed to fetch');
  });

  const localNet = await testHubConnection('http://127.0.0.1:7433', null);
  assert.equal(localNet.ok, false);
  assert.equal(localNet.retryable, true);
  assert.match(localNet.error ?? '', /local hub/i);
  assert.doesNotMatch(localNet.error ?? '', /Wi-Fi|Tailscale/i);

  const remoteNet = await testHubConnection('http://192.168.1.25:7433', null);
  assert.equal(remoteNet.ok, false);
  assert.equal(remoteNet.retryable, true);
  assert.match(remoteNet.error ?? '', /Wi-Fi or Tailscale/);

  t.mock.method(globalThis, 'fetch', async () => Response.json({ error: 'unauthorized' }, { status: 401 }));
  const localAuth = await testHubConnection('http://127.0.0.1:7433', null);
  assert.equal(localAuth.ok, false);
  assert.equal(localAuth.retryable, false);
  assert.match(localAuth.error ?? '', /local hub/i);
  assert.doesNotMatch(localAuth.error ?? '', /pairing link/i);

  t.mock.method(globalThis, 'fetch', async () => new Response('boom', { status: 503 }));
  const local503 = await testHubConnection('http://localhost:7433', null);
  assert.equal(local503.ok, false);
  assert.equal(local503.retryable, true);
  assert.match(local503.error ?? '', /local hub/i);
});

test('localHubLogRevealLabel adapts to macOS, Windows, and Linux', () => {
  assert.equal(localHubLogRevealLabel('MacIntel'), 'Show log in Finder');
  assert.equal(localHubLogRevealLabel('Win32'), 'Show log in Explorer');
  assert.equal(localHubLogRevealLabel('Linux x86_64'), 'Show log file');
});
