import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { mkdtemp, rm } from 'node:fs/promises';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';

export async function startHub() {
  const binary = resolve(process.env.WZYRM_TEST_DAEMON);
  const socket = createServer().listen(0, '127.0.0.1');
  await once(socket, 'listening');
  const listen = '127.0.0.1:' + socket.address().port;
  await new Promise(done => socket.close(done));
  const baseURL = 'http://' + listen;
  const home = await mkdtemp(join(tmpdir(), 'wzyrm-bughunt-'));
  const daemon = spawn(binary, ['--data-dir', home, '--listen', listen, '--ts-mode', 'none'], {
    env: { HOME: home, WZYRM_DATA_DIR: home, WZYRM_LAN_DISCOVERY: 'false', WZYRM_AUTO_DOWNLOAD_MEDIA: 'false' },
    stdio: 'inherit'
  });
  async function close() {
    if (daemon.pid && daemon.exitCode === null) {
      const exited = once(daemon, 'exit');
      daemon.kill();
      await exited;
    }
    await rm(home, { recursive: true, force: true });
  }
  try {
    await once(daemon, 'spawn');
    for (let i = 0; i < 100; ++i) {
      if (daemon.exitCode !== null) throw new Error('Test hub exited');
      if (await fetch(baseURL).then(r => r.ok).catch(() => false)) return { baseURL, home, close };
      await delay(50);
    }
    throw new Error('Test hub did not start');
  } catch (err) {
    await close();
    throw err;
  }
}

export async function closePage(page) {
  if (!page || page.isClosed?.()) return;
  await page.unrouteAll({ behavior: 'wait' });
  if (!page.isClosed?.()) await page.close();
}

export async function closeContext(context) {
  if (!context || context.isClosed?.()) return;
  for (const page of context.pages()) {
    if (!page.isClosed?.()) await page.unrouteAll({ behavior: 'wait' });
  }
  if (!context.isClosed?.()) {
    await context.unrouteAll({ behavior: 'wait' });
    await context.close();
  }
}
