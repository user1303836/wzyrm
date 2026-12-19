import { createContext, onDestroy } from 'svelte';
import { getEffectiveHubUrl, HttpError, installFFmpeg } from './api';
import type { StatusResponse } from './types';

const [useMediaTools, setTools] = createContext<ReturnType<typeof mediaTools>>();
export { useMediaTools };

export function provideMediaTools(status: () => StatusResponse | null, update: (next: StatusResponse) => void) {
  const tools = mediaTools(status, update);
  onDestroy(tools.reset);
  return setTools(tools);
}

function mediaTools(status: () => StatusResponse | null, update: (next: StatusResponse) => void) {
  let request = $state.raw<AbortController>();
  let error = $state('');
  let active = $state<symbol>();
  let dismissed = $state(false);
  let fallbackEnabled = $state<boolean>();
  const hub = $derived(status()?.hub);
  const enabled = $derived(hub?.ffmpeg_enabled ?? fallbackEnabled);
  const missing = $derived(enabled === false);
  const passiveInstalling = $derived(Boolean(hub?.ffmpeg_installing || (missing && hub?.media_tools_installing)));
  const busy = $derived(!!request || passiveInstalling);

  async function enable() {
    if (!missing || busy) return;
    const hub = getEffectiveHubUrl();
    const controller = request = new AbortController();
    error = '';
    try {
      const result = await installFFmpeg(controller.signal);
      if (controller.signal.aborted || hub !== getEffectiveHubUrl()) return;
      if (!result.installed) throw new Error();
      active = undefined;
      fallbackEnabled = true;
      const current = status();
      if (current) update({ ...current, hub: {
        ...current.hub, ffmpeg_enabled: true, ffmpeg_installing: false, ffmpeg_managed: result.managed,
        ffmpeg_path: result.ffmpeg_path, ffprobe_path: result.ffprobe_path
      } });
    } catch (err) {
      if (controller.signal.aborted || hub !== getEffectiveHubUrl()) return;
      if (err instanceof HttpError && err.status === 403) error = 'Ask the hub owner to enable these tools.';
      else if (err instanceof HttpError && err.status === 404) error = 'Update your hub to enable these tools.';
      else if (err instanceof HttpError && [501, 502, 503].includes(err.status)) error = err.message;
      else error = 'Couldn’t reach the hub. Check your connection and try again.';
    } finally {
      if (request === controller) request = undefined;
    }
  }

  return {
    get missing() { return missing; },
    get enabled() { return enabled === true; },
    get busy() { return busy; },
    get passiveInstalling() { return passiveInstalling; },
    get error() { return error; },
    get active() { return active; },
    get dismissed() { return dismissed; },
    enable,
    reportMissing() {
      const current = status();
      fallbackEnabled = false;
      if (current) update({ ...current, hub: { ...current.hub, ffmpeg_enabled: false } });
    },
    show(id: symbol) { if (missing) active = id; },
    release(id: symbol) { if (active === id) active = undefined; },
    later() { dismissed = true; active = undefined; error = ''; },
    reset() {
      request?.abort();
      request = undefined;
      fallbackEnabled = undefined;
      error = '';
      dismissed = false;
      active = undefined;
    }
  };
}
