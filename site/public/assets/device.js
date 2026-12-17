export function detectDevice({ userAgent = '', platform = '', maxTouchPoints = 0, userAgentData }, hints) {
  const ua = userAgent || userAgentData?.platform || platform;
  if (/CrOS|Chrome OS|Windows Phone/i.test(ua)) return { os: 'other' };
  if (/iPhone|iPod/i.test(ua)) return { os: 'iphone' };
  if (/Android/i.test(ua)) return { os: 'android' };
  if (/iPad/i.test(ua) || (/Mac/i.test(ua) && maxTouchPoints > 1)) return { os: 'ipad' };

  const arm = /\b(?:arm(?:64|v\d+l?)?|aarch64|Apple Silicon|Apple M\d+)\b/i.test(ua);
  const x64 = /\b(?:x86_64|x64|amd64|Win64|WOW64)\b/i.test(ua);
  const x86 = /\b(?:i[3-6]86|x86|Win32)\b/i.test(ua) && !x64;
  if (/Macintosh|Mac OS|macOS|MacIntel|MacARM/i.test(ua)) {
    // Modern Apple Silicon browsers can report both “Intel Mac OS X” and “MacIntel”.
    if (arm || /MacARM/i.test(ua)) return { os: 'mac', arch: 'arm' };
    if (x64) return { os: 'mac', arch: 'x64' };
    if ((hints?.platform ?? userAgentData?.platform) === 'macOS' && hints?.bitness === '64') {
      if (hints.architecture === 'arm') return { os: 'mac', arch: 'arm' };
      if (hints.architecture === 'x86') return { os: 'mac', arch: 'x64' };
    }
    return { os: 'mac' };
  }
  if (/Windows|Win32|Win64/i.test(ua)) return { os: 'windows', arch: arm ? 'arm' : x86 ? 'x86' : 'x64' };
  if (/Linux/i.test(ua)) return { os: 'linux', arch: arm ? 'arm' : x86 ? 'x86' : 'x64' };
  return { os: 'other' };
}

export async function identifyMac(browser) {
  try {
    const hints = await browser.userAgentData?.getHighEntropyValues(['architecture', 'bitness']);
    return detectDevice(browser, hints);
  } catch {
    return detectDevice(browser);
  }
}

export function installer({ os, arch }) {
  if (os === 'mac' && arch === 'arm') return 'silicon';
  if (os === 'mac' && arch === 'x64') return 'intel';
  if ((os === 'windows' || os === 'linux') && arch === 'x64') return os;
  if (os === 'android') return 'android';
  return null;
}
