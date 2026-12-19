import type { IconName } from '../components/Icon.svelte';
import type { SupportedPlatformStatus } from './types';

const categories: { title: string; icon: IconName; keywords: string; sources: Record<string, string> }[] = [
  { title: 'Video & clips', icon: 'video', keywords: 'film reels animation', sources: {
    bilibili: 'Bilibili', facebook: 'Facebook', kick: 'Kick', medal: 'Medal.tv', streamable: 'Streamable',
    tiktok: 'TikTok', twitch: 'Twitch Clips', vimeo: 'Vimeo', youtube: 'YouTube'
  } },
  { title: 'Audio & podcasts', icon: 'waveform', keywords: 'music samples', sources: {
    apple_podcasts: 'Apple Podcasts', bandcamp: 'Bandcamp', bandlab: 'BandLab', freesound: 'Freesound',
    soundcloud: 'SoundCloud', substack: 'Substack'
  } },
  { title: 'Research & documents', icon: 'book-open', keywords: 'papers docs pdf', sources: {
    arxiv: 'arXiv', huggingface_papers: 'Hugging Face Papers', internet_archive: 'Internet Archive', openreview: 'OpenReview'
  } },
  { title: 'Art & galleries', icon: 'image', keywords: 'gallery design photos creative', sources: {
    arena: 'Are.na', artstation: 'ArtStation', behance: 'Behance', cosmos: 'Cosmos', flickr: 'Flickr',
    imgur: 'Imgur', pinterest: 'Pinterest', tumblr: 'Tumblr', wikimedia: 'Wikimedia Commons'
  } },
  { title: 'Social & cloud', icon: 'globe', keywords: 'shared files', sources: {
    bluesky: 'Bluesky', discord: 'Discord', dropbox: 'Dropbox', gdrive: 'Google Drive', instagram: 'Instagram',
    mastodon: 'Mastodon', reddit: 'Reddit', x: 'X / Twitter'
  } }
];

type Platform = Pick<SupportedPlatformStatus, 'id' | 'label' | 'enabled'>;
type Group = { title: string; icon: IconName; sources: Platform[] };

const searchable = (text: string) => text.toLowerCase().replace(/[\s_./-]+/g, '');

export function platformGroups(
  supported: (Platform | string)[] | undefined,
  preferences: Record<string, boolean>,
  filter = ''
): Group[] {
  const advertised = new Map<string, Partial<Platform>>(supported?.map(p => typeof p === 'string' ? [p, { id: p }] : [p.id, p]));
  const groups: Group[] = [];
  const query = searchable(filter);
  function add(title: string, icon: IconName, entries: [string, string][], keywords = '') {
    const sources: Platform[] = [];
    for (const [id, fallback] of entries) {
      const platform = advertised.get(id);
      if (supported && !platform) continue;
      advertised.delete(id);
      const label = platform?.label || fallback;
      const enabled = preferences[id] ?? platform?.enabled ?? true;
      if ([title, id, label, keywords].some(text => searchable(text).includes(query))) sources.push({ id, label, enabled });
    }
    if (sources.length) groups.push({ title, icon, sources });
  }
  for (const { title, icon, sources, keywords } of categories) add(title, icon, Object.entries(sources), keywords);
  if (advertised.size) add('Other sources', 'link', [...advertised.keys()].map(id => [id, id]));
  return groups;
}

export function setMediaPlatforms(previous: Record<string, boolean>, ids: string[], enabled: boolean) {
  const next = { ...previous };
  for (const id of ids) next[id] = enabled;
  return next;
}
