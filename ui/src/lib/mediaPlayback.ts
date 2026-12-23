const MEDIA_PLAY_EVENT = 'wzyrm-audio-play';

export function videoFullscreen(player: HTMLElement, video: HTMLVideoElement & { webkitEnterFullscreen?: () => void }) {
  const doc = player.ownerDocument;
  if (doc.fullscreenEnabled && typeof player.requestFullscreen === 'function') {
    return () => doc.fullscreenElement === player ? doc.exitFullscreen() : player.requestFullscreen();
  }
  // Some iPhones support fullscreen only through the native video controls.
  return video.webkitEnterFullscreen?.bind(video);
}

export function pauseActiveMedia(except?: HTMLMediaElement | null) {
  if (typeof document !== 'undefined') {
    for (const video of document.querySelectorAll('video')) {
      if (video !== except && !video.paused) video.pause();
    }
  }
  if (typeof window !== 'undefined') {
    window.dispatchEvent(new CustomEvent(MEDIA_PLAY_EVENT, { detail: except ?? null }));
  }
}

export function exclusiveVideo(node: HTMLVideoElement) {
  const onPlay = () => pauseActiveMedia(node);
  const onOtherPlay = (event: Event) => {
    if ((event as CustomEvent<unknown>).detail !== node && !node.paused) {
      node.pause();
    }
  };
  node.addEventListener('play', onPlay);
  window.addEventListener(MEDIA_PLAY_EVENT, onOtherPlay);
  return {
    destroy() {
      node.removeEventListener('play', onPlay);
      window.removeEventListener(MEDIA_PLAY_EVENT, onOtherPlay);
    }
  };
}
