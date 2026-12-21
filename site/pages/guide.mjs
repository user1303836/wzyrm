import { assetLink, discord, enterKey, escapeHTML, macInstallCommand, macInstallSummary, shortcut } from './layout.mjs';
import { icon } from './icons.mjs';
import { fallback, latest, repository } from '../public/assets/releases.js';

function copy(label) {
  return `<button type="button" data-copy aria-label="Copy ${escapeHTML(label)}" title="Copy">
    ${icon('copy')}${icon('check')}
  </button>`;
}

function command(text, label = 'command') {
  return `<div class="command"><pre><code>${escapeHTML(text)}</code></pre>${copy(label)}</div>`;
}

function queries(rows) {
  return `<dl class="examples">${rows.map(([query, use]) => `<div>
    <dt><code>${escapeHTML(query)}</code></dt>
    <dd>${escapeHTML(use)}${copy('search ' + query)}</dd>
  </div>`).join('\n')}</dl>`;
}

function topic(id, title, body, keywords = '') {
  return { id, title, body, keywords };
}

const installMac = command(macInstallCommand, 'Mac install command');
const macScript = '<a href="/install.sh" target="_blank" rel="noreferrer">install.sh</a>';
const openMac = 'Open <strong>wzyrm</strong> from the Applications folder shown in Terminal.';

const quickStart = {
  id: 'quick-start', title: 'Quick start', icon: 'download', keywords: 'getting started setup first time',
  lead: 'Choose a computer for your library. Then <a href="#devices">connect your other devices</a>.',
  topics: [
    topic('install', 'Install the desktop app', `
      <div class="tabs" id="platforms" role="group" aria-label="Operating system">
        <a href="#mac">Mac</a><a href="#windows">Windows</a><a href="#linux">Linux</a>
      </div>
      <div class="platform" id="mac" data-keywords="m1 m2 m3 m4 arm64 x64 curl install.sh">
        <h4>Mac</h4>
        <p>On macOS 13 or later, press <kbd>Command–Space</kbd> and open <strong>Terminal</strong>.
        Read ${macScript}. If you trust it, paste this line and press <strong>Return</strong>.</p>
        ${installMac}
        <p>${macInstallSummary} If needed, it uses your personal Applications folder (<code>~/Applications</code>).
        ${openMac}</p>
        <p><strong>Prefer a disk image?</strong> Check <strong>About This Mac</strong> and choose
        ${assetLink('silicon', 'Apple silicon')} for an Apple chip or ${assetLink('intel', 'Intel')} for an Intel processor.
        Open the <code>.dmg</code>, drag <strong>wzyrm</strong> to <strong>Applications</strong> and open it there.
        The <code>.app.tar.gz</code> files are for the in-app updater.</p>
        <p class="note">Apple hasn’t notarized wzyrm. If macOS blocks a browser download, follow the
        <a href="#first-launch">Mac first launch steps</a>.</p>
      </div>
      <div class="platform" id="windows" data-keywords="exe pc smartscreen">
        <h4>Windows</h4>
        <p>Run the ${assetLink('windows', 'Windows x64 installer')} and open wzyrm from Start.
        For a managed PC, you can use the ${assetLink('msi', 'MSI package')}.</p>
        <p class="note">Unsigned build: if Windows SmartScreen says unrecognized app, choose <strong>More info</strong> → <strong>Run anyway</strong>.</p>
      </div>
      <div class="platform" id="linux" data-keywords="deb">
        <h4>Linux</h4>
        <p>On 64-bit Intel or AMD Linux, download the ${assetLink('linux', 'AppImage')}.
        In its file properties, allow it to run as a program, then open it.
        On Debian or Ubuntu you can install the ${assetLink('deb', 'Debian package')} instead.</p>
      </div>`, 'download installer setup'),
    topic('start', 'Start your library', `
      <p>Open wzyrm. This computer is your hub. If asked, choose <strong>Use This Computer</strong>.</p>`, 'local hub setup'),
    topic('first-save', 'Save your first file', `
      <p>Open <code>#general</code>. Drop in a screenshot and type <strong>cover for side&nbsp;B</strong>.
      Press ${enterKey} to save.</p>`, 'add note dropping first post'),
    topic('first-recall', 'Find it from another app', `
      <p>Switch apps. Press ${shortcut('Shift K')} for Quick Find.
      Type <strong>side&nbsp;B</strong> and drag the screenshot into place.</p>`, 'find it later global search finding saved files'),
    topic('first-launch', 'Mac first launch', `
      <p>wzyrm has no Apple Developer ID or notarization. Check the exact message.
      Different alerts can show the same buttons.</p>
      <p><strong>“wzyrm” is damaged and can’t be opened.</strong> Choose <strong>Move to Trash</strong> for that copy.
      Check the original disk image below. If it matches, <a href="${repository}/issues">report the alert</a>
      with the filename, macOS version and chip.</p>
      <p><strong>No Open Anyway button?</strong> Leave the two App Store options unchanged.
      On a managed Mac, ask your administrator. For a fresh copy on your own Mac,
      <a href="#mac-installer">review the Terminal installer</a>.</p>
      <div id="mac-check" hidden>
        <p><label for="mac-image"><strong>Check your <span data-release>${fallback.tag}</span> disk image</strong></label></p>
        <p class="note" id="mac-check-help">Choose your <code>.dmg</code> to compare its SHA-256 checksum with the release.
        The file stays on your Mac.</p>
        <input type="file" id="mac-image" accept=".dmg" aria-describedby="mac-check-help">
        <p class="note" role="status"></p>
      </div>
      <p class="note">See ${assetLink('checksums', 'SHA256SUMS.txt')} for the published checksums.</p>
      <p><strong>Apple could not verify wzyrm.</strong> Click <strong>Done</strong>. If you trust the source and the
      disk image matches, find wzyrm in <strong>System Settings → Privacy &amp; Security</strong>.
      Click <strong>Open</strong> if shown, then <strong>Open Anyway</strong> if offered.
      <a href="https://support.apple.com/guide/mac-help/mh40617/mac">Apple allows about an hour</a> after the launch attempt.</p>
      <p><strong>“Will damage your computer” or malware detected.</strong> Don’t install or open the app.
      See <a href="https://support.apple.com/en-us/102445">Apple’s guide to Mac security alerts</a>.</p>
      <h4 id="mac-installer" tabindex="-1">Install from Terminal</h4>
      <p>On macOS 13 or later, read ${macScript}. If you trust it, open <strong>Terminal</strong>
      from Spotlight, paste this line and press <strong>Return</strong>.</p>
      ${installMac}
      <p class="note">${macInstallSummary} ${openMac}</p>`,
    'mac version gatekeeper damaged you should move it to the trash unverified developer unsigned checksums notarization cannot opened open anyway missing quarantine allow applications downloaded from app store and identified developers')
  ]
};

const devices = {
  id: 'devices', title: 'Phones & computers', icon: 'devices', keywords: 'sync connect devices',
  lead: 'All your devices connect to one library. Keep your hub awake and online. On v0.3.2, <a href="#updates">update</a> before pairing.',
  topics: [
    topic('pair', 'Add a device', `
      <p>On the computer where you <a href="#quick-start">set up your library</a>, choose
      <strong>Add a device</strong> in the sidebar. Choose <a href="#wifi">Local Wi‑Fi</a>
      or <a href="#tailscale">Tailscale</a>. Wait for the connection check.</p>
      <p>Scan the QR code or open the pairing link on your other device. Check all six digits
      on both screens, then click <strong>Approve</strong> on the hub.
      Keep the other device open until it connects. Get a new code if you switch networks or the link expires.</p>
      <p>Send a photo from your phone. Drag it out of the pairing window or click <strong>Show</strong>.
      Find later saves in <strong>From devices</strong>.</p>`, 'pairing link expired 6 digit verification setup connect phone'),
    topic('wifi', 'Local Wi-Fi', `
      <p>Join the same trusted Wi‑Fi network on both devices. Choose
      <strong>At home or in the studio</strong> on the hub.
      You approve each device, but traffic on this connection is unencrypted.</p>
      <p>Local Wi‑Fi stays on after a restart. To stop it, choose <strong>Turn off</strong>
      in <strong>Add a device</strong>. On a shared or public network,
      use <a href="#tailscale">Tailscale</a> instead.</p>`, 'wifi lan nearby discovery connect find troubleshooting not working'),
    topic('tailscale', 'Private access with Tailscale', `
      <p>Choose <strong>Anywhere</strong> for an encrypted connection away from home.
      Use Tailscale if it’s already installed on the hub or sign in with the built-in version.
      Enable private access when prompted. Sign in to the same network on the other device
      and open a fresh <a href="#pair">pairing link</a>.</p>`, 'setup remote outside android iphone laptop'),
    topic('android', 'Android', `
      <p>Install the ${assetLink('android', 'Android APK')} <span data-release>${fallback.tag}</span> on your phone.
      Choose <strong>Nearby on this Wi‑Fi</strong>, paste a link or scan the QR code from
      <a href="#pair">Add a device</a>. Check the codes before approving. Share a photo to wzyrm.</p>
      <p>Upgrading from v0.3.0–v0.3.2? Finish pending uploads and check that they arrived on the hub.
      Uninstalling clears unsent files and pairing. Remove the preview once, install
      <a href="${latest}">v0.4.0 or later</a> and pair again. Future updates install in place.</p>
      <p>For browser access, scan the QR code, approve the connection and choose
      <strong>Add to Home screen</strong> in Chrome.</p>`, 'sideload download phone setup preview reinstall apk update signing'),
    topic('iphone', 'iPhone and iPad', `
      <p>On your computer, open <a href="#pair">Add a device</a> and choose a connection.
      Scan the QR code with your camera and open the link in Safari.
      Approve on your computer if all six digits match.</p>
      <p>In Safari, tap <strong>Share</strong>, then <strong>Add to Home Screen</strong>.
      Open the new icon and save a photo. Look for it in the pairing window on your computer.</p>`, 'ios pwa safari phone pairing setup'),
    topic('computer', 'Connect another computer', `
      <p>On the hub, choose <strong>Copy link</strong> in <a href="#pair">Add a device</a>.
      On the second computer, open <strong>Connect Existing Hub</strong>. If you want to copy
      existing saves, select the option to bring local items along before pasting.</p>
      <p>Paste the whole link into <strong>Hub Address</strong> or choose a nearby library.
      Check that the codes match and approve the connection. For browser access,
      open the link in that browser.</p>`, 'mac pc laptop same library share new computer existing hub switch hub nearby'),
    topic('handoff', 'Paste on your computer', `
      <p>On Android, share a photo to wzyrm and turn on <strong>Copy to computer clipboard</strong>
      for that share. Wait for the computer to confirm the copy, then paste.
      To stop receiving clipboard requests, open <strong>General</strong> in the receiving app’s settings
      and turn off clipboard handoffs.</p>`, 'send across devices phone sync'),
    topic('manage-devices', 'Manage access', `
      <p>Open <strong>Devices</strong> in <strong>Settings</strong>.
      Choose <strong>Remove access</strong> for a device you no longer use.
      To keep the hub available when you close its window,
      enable <strong>Keep running in background</strong> and <strong>Launch at login</strong>.</p>`, 'revoke lost phone block disconnect pairing disable')
  ]
};

const finding = {
  id: 'finding', title: 'Organizing & finding', icon: 'search',
  lead: 'Start with whatever you remember. A word from an article, the blue in a photo or the day you dragged it into a project can be enough.',
  topics: [
    topic('channels', 'Channels and pins', `
      <p>Each channel keeps your saves in time order. Start in <code>#general</code>
      or choose <strong>New channel</strong> in the sidebar. Change the channel beside
      <strong>Save</strong> to send one post elsewhere. To file a batch, drop the files
      straight onto a channel name.</p>
      <p>Drag a channel in the sidebar to reorder it across devices.
      If you saved something outside your current view, choose <strong>Show</strong>
      beside the save confirmation to jump there.</p>
      <p>Pin a post you’ll need again. Press ${shortcut('Shift P')} in that channel to
      see its pinned items. To see files across channels, open <strong>Media</strong>,
      <strong>Audio</strong>, <strong>Links</strong> or <strong>Files</strong>.</p>`, 'stream lenses pinned drawer'),
    topic('scratchpad', 'Scratchpad', `
      <p>Use <code>#_</code> for things you need briefly. Saves expire after 14 days by default.
      Choose <strong>Keep</strong> beside the expiry to keep a post in Scratchpad,
      or move it into a permanent channel.</p>`, 'temporary files drops ttl delete expiration'),
    topic('tags', 'Tags and rules', `
      <p>Type <code>#print</code> in a note to tag the post. Use <strong>Edit tags</strong>
      to change tags later. You can also tag an individual attachment.
      Dashed tags are automatic. Dismiss them or adjust auto-tagging in <strong>General</strong>.</p>
      <p>For a repeat task, open <strong>Rules</strong> in <strong>Settings</strong>.
      For example, route WAV files from Scratchpad to a permanent audio channel.</p>`, 'auto routing'),
    topic('quick-find', 'Global Quick Find', `
      <p>On desktop, press ${shortcut('Shift K')} from any app. Inside wzyrm, press
      ${shortcut('K')} to search everywhere or ${shortcut('F')} for this channel.
      Try <code>screenshots from phone</code>. Select a filter to change it or choose
      <strong>Search literally</strong> to keep the words.</p>
      <p>Choose a match with the arrow keys. Press ${enterKey} to open it in context,
      ${shortcut('C')} to copy, ${shortcut('D')} to save or ${shortcut('J')} for more actions.
      If a post has several files, pick one under the preview before dragging it out.</p>
      <p>Choose <strong>Show more results</strong> or press ${shortcut('Enter')}
      to load the next 40 matches without losing your place.</p>`, 'keyboard shortcut recall quickfind find saved files search'),
    topic('search-syntax', 'Search syntax', `
      <p>Mix filters with words, quoted phrases or other filters. For example,
      add <code>after:7d</code> to limit a search to recent saves.</p>
      ${queries([
        ['wav last week', 'WAV files from the past week'],
        ['type:image in:#general', 'Images in one channel'],
        ['"side B" pinned:true', 'Pinned posts with this phrase'],
        ['ext:png tag:print', 'PNG files tagged print'],
        ['domain:bandcamp.com', 'Links from a site'],
        ['color:blue orient:portrait', 'Tall images with blue in them'],
        ['duration:>10m', 'Media longer than ten minutes'],
        ['used:7d action:drag', 'Dragged in the past week']
      ])}`, 'filters examples query used:drag find date file type notes'),
    topic('visual-search', 'Visual and clipboard search', `
      <p>Paste an image in Quick Find to look for copies and similar pictures.
      The hub compares it without creating a post. For something you’ve already saved,
      choose <strong>More like this</strong>. To filter by color, pick a swatch in Inspector.</p>
      <p>Paste a URL to find earlier saves of the same page.
      Quick Find ignores common tracking parameters.</p>`, 'similar images reverse duplicates photos screenshot colour'),
    topic('timeline', 'Find nearby saves', `
      <p>Right-click a file or post and choose <strong>Saved around this time</strong>.
      You’ll see the hour before and after that save across all channels. Widen the range
      to a day or a week if the other file is further away.</p>`, 'history date'),
    topic('saved-views', 'Saved views', `
      <p>Choose <strong>Save view</strong> beside your filters to keep a search in the sidebar.
      It remembers your layout, grouping and sorting. From Quick Find, choose <strong>Pin view</strong>.</p>`, 'save a search pin search layout'),
    topic('shelf', 'Gather files on the Shelf', `
      <p>Right-click a file or note and choose <strong>Add to Shelf</strong>.
      Keep searching in other channels. The Shelf stays with this library on this device.
      Drag tiles to reorder them. After clearing the Shelf, choose <strong>Restore shelf</strong>
      to bring it back.</p>
      <p>On desktop, drag the count into another app to take the whole set.
      Use <strong>Detach shelf</strong> to keep your selection above other windows.</p>
      <p><strong>Save as Reference</strong> makes a post that points to the originals.
      For a separate copy, choose <strong>Export</strong>. Desktop creates a folder and the browser
      downloads a ZIP. Open <code>INDEX.md</code> for notes, links and a list of any missing files.</p>`, 'workspace bundle collect multiple')
  ]
};

const studio = {
  id: 'studio', title: 'Media & audio', icon: 'image', keywords: 'creative studio',
  lead: 'Browse at a glance, compare two takes or cut out just the part you want. On desktop, drag the result straight into your work.',
  topics: [
    topic('drag-out', 'Drag into another app', `
      <p>Drag an attachment into Figma, Ableton Live, REAPER, Finder or Explorer.
      To take several files together, use their selection boxes and drag any selected file.
      To move a post between channels, drag its move handle.</p>
      <p>Right-click a file. <strong>Open original with…</strong> edits a locally linked file in place.
      <strong>Open copy with…</strong> gives you a working copy. Use <strong>Save As</strong>
      to keep your edits outside the app cache.</p>`, 'native drag out drop multi file export select multiple files open with'),
    topic('contact-sheet', 'Contact Sheet and duplicate stacks', `
      <p>Open <strong>Media</strong> in Grid. Choose <strong>Justified</strong> to see whole images
      or <strong>Square</strong> for even rows. Move with the arrow keys, press <kbd>X</kbd> to select
      a photo or hold <kbd>Shift</kbd> and drag across a group.</p>
      <p>Turn on <strong>Stack similar</strong> to group copies on the loaded sheet.
      Turn off <strong>Group by date</strong> to check across days. Open a stack to
      <strong>Compare</strong> versions or <strong>Select all</strong>. Collapse it to keep your picks.
      Every original is still in Stream.</p>`, 'smart duplicates grid view photos browse gallery'),
    topic('lightbox', 'Inspect a photo in Lightbox', `
      <p>Hold <kbd>Space</kbd> over an image for a peek or tap it to keep the preview open.
      Press <kbd>1</kbd> for actual size or <kbd>0</kbd> to fit. Choose <strong>Compare</strong>
      and pick a second image to zoom and pan both together.</p>
      <ul>
        <li>Use the left and right arrows to browse. Press <kbd>X</kbd> to pick files,
        then close the preview to drag them out or keep them on the Shelf.</li>
        <li>Press <kbd>E</kbd> to pick a color. Click a pixel with the eyedropper to copy its hex code.</li>
        <li>Press <kbd>C</kbd> and draw a crop. Copy it or use <strong>Drag Crop</strong>
        to take a PNG into another app. <strong>Save Crop</strong> keeps a new PNG in wzyrm.</li>
        <li>To keep references above other windows, select up to eight images on desktop
        and choose <strong>Float</strong>.</li>
      </ul>`, 'zoom picker colour magnifier compare images photos always on top'),
    topic('video', 'Trim a video', `
      <p>Click the filename below a video and choose <strong>Trim</strong>.
      Drag the ends of the filmstrip or use <kbd>I</kbd> and <kbd>O</kbd> at the playhead.
      Press <kbd>Space</kbd> to loop the cut.</p>
      <p><strong>Drag Clip</strong> exports an MP4. <strong>Save Clip</strong> keeps a reference
      to that range in the original. For a still image, choose <strong>Save Frame</strong>.</p>`, 'movie'),
    topic('audio', 'Audio Browser', `
      <p>Open <strong>Audio</strong> and narrow the list by BPM or key.
      Turn on <strong>Preview</strong> and use the up and down arrows to audition sounds.
      Assign two takes to A and B, enable <strong>Match loudness</strong> and press
      <kbd>A</kbd> or <kbd>B</kbd> to switch between them.</p>`, 'tempo compare files listen find'),
    topic('slice', 'Take a slice', `
      <p>In a channel, hold <kbd>Shift</kbd> and drag across a waveform.
      Loop the selection to check the cut. Use <strong>Drag Slice</strong> to take it into a track,
      or <strong>Save Loop</strong> to remember the range on the original.
      In a browser, choose <strong>Download trimmed slice</strong>.</p>
      <p>Missing a waveform or video preview? As the hub owner, choose <strong>Enable</strong>
      in the player or under <strong>Audio &amp; video tools</strong> in <strong>General</strong>.
      The hub installs <code>ffmpeg</code> and <code>ffprobe</code> for exports and fills in missing previews.</p>`, 'trim loop audio daw sample wav slicing'),
    topic('sample-editor', 'Sample Editor', `
      <p>Choose <strong>Open Sample Editor</strong> on an audio file.
      Move the start and end flags, fade the edges and adjust pitch or volume.
      Shape the attack, decay, sustain and release with the envelope faders.
      Hold <kbd>Z</kbd> to hear the sustain and let go to hear the release.</p>
      <p>Enable <strong>Time stretch</strong> and try doubling the length.
      Compare the repeating cycles of <strong>Akai S950</strong> with the overlapping grains
      of <strong>Grain</strong>. Edit the filename and choose a 16- or 24-bit WAV.
      Use <strong>Drag WAV</strong> or save a new copy in the channel.</p>`, 'adsr s1000 texture timestretch sampler fades audio stretching pitch shift')
  ]
};

const capture = {
  id: 'capture', title: 'Capture from anywhere', icon: 'capture',
  lead: 'Stay in the app you’re using. Send a thought, a set of tabs or a new recording to the same place as your files.',
  topics: [
    topic('quick-capture', 'Quick Capture', `
      <p>Press ${shortcut('Shift Space')} from another desktop app. Paste or type in the floating bar.
      Use ${shortcut('J')} to change channels. Press ${enterKey} to save and dismiss the bar
      or <kbd>Esc</kbd> to cancel. On a Mac, you can also drop files on the wzyrm Dock icon.</p>`, 'global shortcut hotkey notes'),
    topic('double-copy', 'Copy twice on Mac or Windows', `
      <p>In <strong>Settings</strong>, open <strong>General</strong> and turn on
      <strong>Double-Copy Silent Stash</strong>. Press <kbd>⌘ C</kbd> on Mac or
      <kbd>Ctrl C</kbd> on Windows twice quickly. Text, links and images go straight to
      <a href="#scratchpad">Scratchpad</a>, even in other apps.</p>
      <p>This is off by default. On Linux, use <a href="#quick-capture">Quick Capture</a>.</p>`, 'cmd command save clipboard tap'),
    topic('voice-memos', 'Voice memos', `
      <p>From the desktop composer, open <strong>Attach files</strong> and choose
      <strong>Record Voice Memo</strong>. Allow microphone access to record.
      Choose <strong>Send</strong> to post it. With a draft open, choose <strong>Attach</strong>
      to add the recording to your draft. Press <kbd>Esc</kbd> to discard it.</p>`, 'mic audio notes'),
    topic('extension', 'Browser extension', `
      <p>Download and unzip the ${assetLink('extension', 'browser extension')}.
      In Chrome, Arc, Brave or Edge, open the extensions page, enable <strong>Developer mode</strong>
      and choose <strong>Load unpacked</strong>. Select the folder containing <code>manifest.json</code>.
      In Firefox, use <strong>Load Temporary Add-on</strong> in
      <code>about:debugging#/runtime/this-firefox</code> and select that file.</p>
      <p>The extension uses your local hub by default. For another hub, set its address
      in the extension settings. It checks page addresses against your hub.
      A <strong>1</strong> on the toolbar icon means you’ve saved that page before.</p>
      <p>Open the toolbar icon. Choose <strong>Save Page</strong> to keep a link,
      <strong>Images</strong> to pick several images or <strong>Snap</strong> to capture part of a page.</p>`, 'clipper zip install chrome'),
    topic('tabs', 'Save a window of tabs', `
      <p>To save all the tabs in a window, open <strong>Tabs</strong> in the extension.
      Deselect anything you want to leave out.
      Choose <strong>Dump (Keep Open)</strong> to try it first. <strong>Dump &amp; Close Tabs</strong>
      waits for the hub to confirm the save. Pinned tabs stay open by default.</p>
      <p>On a Mac, you can also choose <strong>Dump browser tabs</strong> from
      <strong>More</strong> in a channel. Review the tabs before saving.</p>
      <p>Open the Tab Dump in wzyrm to group tabs by site or tag. Use <strong>Reopen missing</strong>
      on Mac or in the extension to skip tabs you still have open.</p>`, 'tab dump resume session restore'),
    topic('links', 'Articles and media links', `
      <p>Paste an article link and choose <strong>Read</strong> once it’s archived.
      Quick Find can search the saved text. An Are.na channel opens as a collection.
      Use <strong>Auto-download Media Links</strong> in <strong>General</strong> to choose sites.
      Some downloads and captions require <code>yt-dlp</code>, available in the same settings.</p>`, 'reader youtube archive'),
    topic('raycast', 'Raycast', `
      <p>To save and search from Raycast, get a copy of the
      <a href="${repository}">source repository</a> and run this from its root with npm installed.</p>
      ${command('cd extensions/raycast && npm install', 'Raycast setup command')}
      <p>In Raycast, use <strong>Import Extension</strong> to select the <code>extensions/raycast/</code>
      folder. Check the <strong>Hub URL</strong> in its preferences.</p>`),
    topic('watch', 'Watched folders', `
      <p>To collect screenshots automatically, create an <code>#inspo</code> channel.
      Open <code>~/.wzyrm/config.toml</code> on the hub and add this block.
      Adjust the folder and channel, then restart the hub.</p>
      ${command(`[[watch]]
path = "~/Desktop/Screenshots"
channel = "inspo"
tags = ["screenshot"]
mode = "cow"
interval_seconds = 5`, 'watched folder settings')}
      <p>Use <code>cow</code> for a managed copy, which can share disk space on supported drives.
      Use <code>linked</code> to keep the only original at its current path.
      Check the first save in your chosen channel.</p>`, 'watcher automatic import toml monitor directory')
  ]
};

const storage = {
  id: 'storage', title: 'Storage & backups', icon: 'archive', keywords: 'ownership',
  lead: 'Your hub keeps a SQLite database and the original files. A separate backup lets you recover both if you lose the computer.',
  topics: [
    topic('files', 'Where the files live', `
      <p>On a default local hub, <code>~/.wzyrm/wzyrm.db</code> holds notes, channels and the search index.
      The <code>blobs/</code> folder stores originals by SHA‑256 so identical files share one copy.
      Browse by channel in <code>views/</code>. Its readable filenames are symbolic links to the originals.
      Copying just those links won’t back up your files.</p>`, 'sqlite database symlinks disk deduplication local storage location store data'),
    topic('backups', 'Automatic backups', `
      <p>In <strong>Settings</strong>, open <strong>Backups</strong>. Choose a folder on a separate
      drive, a network share or a synced folder the hub can reach. Google Drive, Dropbox
      and OneDrive also work if the hub has direct sign-in configured.</p>
      <p>Review the destination and size. Choose <strong>Include linked originals</strong> to cover files
      you linked from other drives. Unsent drafts and unfinished transfers stay on your device.</p>
      <p>Store the recovery key separately, for example in a password manager.
      <strong>If you lose both the hub and the key, you can’t unlock the backup.</strong>
      Confirm that you saved the key, then choose <strong>Start first backup</strong>.</p>
      <p>By default the hub encrypts backups, runs daily while awake and keeps seven recovery points.
      For a synced folder, check the sync app to confirm the upload finished.</p>
      <p>Still on v0.3.2? Folder backups are under <strong>Storage</strong> and don’t include linked
      originals. <a href="#updates">Update</a> and choose <strong>Upgrade to encrypted backups</strong>.
      Older copies stay unencrypted.</p>`, 'backup files daily snapshots external drive data encrypted password schedule back up automatically'),
    topic('restore', 'Restore a library', `
      <p>On a new computer, choose <strong>Restore from backup</strong>. On an existing hub,
      back up current work first. Open <strong>Backups</strong> in <strong>Settings</strong>
      and choose <strong>Restore</strong>.</p>
      <p>Reconnect the account or choose the <code>wzyrm-backup</code> folder or its parent.
      Paste your recovery key or open the key file. Older unencrypted backups need no key.
      Only restore copies you trust.</p>
      <p>Choose a date. Check the files, exclusions and free space.
      <strong>Verify and restore</strong> replaces this hub’s library and keeps a local
      database safety copy. Included linked originals become managed files.
      Open a familiar post and its attachment, then set up backups and shares again.</p>`, 'restore files recover backup recovery lost computer key'),
    topic('external', 'External drives', `
      <p>To move your files, connect a drive or mount a network share. Under <strong>Storage</strong>,
      choose <strong>Change storage location</strong>. Check the destination and free space,
      then choose <strong>Start moving</strong>. Wait for verification before freeing local space.</p>
      <p>Before you disconnect, right-click a managed file or channel and choose <strong>Keep on</strong>
      followed by the hub’s name. To take a file with you, choose <strong>Download to this device</strong>.
      New saves wait on the hub until the drive returns.</p>`, 'mounted nas cache files keep available offline'),
    topic('docker', 'Docker on a NAS', `
      <p>For an always-on hub, put the project’s <a href="${repository}/blob/main/docker-compose.yml">Compose file</a>
      in its own folder on a NAS with Docker Compose. The included configuration stores data in
      <code>./wzyrm-data</code>. Keep the service on your private network.
      Run this command in the folder with the Compose file.</p>
      ${command('docker compose up -d', 'Docker startup command')}
      <p>To move an existing library, <a href="#backups">make a backup</a> first.
      On your current hub under <strong>Storage</strong>,
      choose <strong>Move wzyrm to another computer or NAS</strong>. Select the NAS or paste its URL.
      Check the destination, then choose <strong>Move my library here</strong>.
      When the move finishes, choose <strong>Switch to new hub</strong>.</p>`, 'self host synology home server setup install'),
    topic('s3', 'Synced folders and S3', `
      <p>Use <a href="#backups">Backups</a> for an encrypted copy in an iCloud Drive or Dropbox folder.
      Keep the hub’s data folder, including the database and private keys, out of sync services.</p>
      <p>For an S3-compatible bucket such as Cloudflare R2, open <code>~/.wzyrm/config.toml</code>
      and set <code>backend = "s3"</code> under <code>[storage]</code>. Follow the
      <a href="${repository}/blob/main/config.example.toml">configuration example</a>
      for <code>[storage.s3]</code>.</p>
      <p>Supply credentials through the <code>WZYRM_S3_ACCESS_KEY_ID</code>
      and <code>WZYRM_S3_SECRET_ACCESS_KEY</code> environment variables.
      The bucket holds the originals. The local folder acts as a cache.</p>`, 'object cloud storage amazon backblaze minio sync backend')
  ]
};

const tools = {
  id: 'tools', title: 'CLI, MCP & plugins', icon: 'shell',
  lead: 'Use the same library from a shell, a script or a tool you trust. The hub works on its own without a model or an AI service key.',
  topics: [
    topic('cli', 'Get the CLI', `
      <p>Download the <code>wzyrm-hub</code> archive for your system from the
      <a href="${latest}">latest release</a>. It contains the hub and the <code>wzyrm</code>
      command. Put the command on your path. If the desktop app already runs your hub,
      use that hub. Run this check to see the connection and any missing media tools.</p>
      ${command('wzyrm doctor', 'health check')}`, 'setup install command line terminal diagnostics standalone health check healthcheck'),
    topic('commands', 'Post and search', `
      <p>To save a note in <code>#general</code>, quote the channel name so the shell
      keeps the number sign. This example adds the tag <code>print</code>.</p>
      ${command('wzyrm post "#general" "Cover for side B" --tag print', 'post command')}
      <p>Request JSON to use the results in a script.</p>
      ${command('wzyrm --json search "in:#general tag:print"', 'search command')}
      <p>Use <code>wzyrm watch --channel general</code> for live events.
      For an integration, see the
      <a href="${repository}/blob/main/docs/ARCHITECTURE.md">REST and WebSocket reference</a>.</p>`, 'automation api cli examples'),
    topic('export', 'Export to Markdown', `
      <p>Choose a new destination folder. The export writes Markdown and attachments.
      Check for missing files in the output. If a download fails, the command continues
      and reports an error at the end.</p>
      ${command('wzyrm export ./wzyrm-export', 'export command')}`, 'obsidian'),
    topic('tokens', 'Limit an integration’s access', `
      <p>In <strong>Settings</strong>, choose <strong>Tokens &amp; Shares</strong>.
      Name the tool and replace the suggested scopes with just the permissions it needs.
      For ordinary searches, <code>search:read</code> allows searching across the library.
      Choose <strong>Mint Token</strong>. Keep the token private and revoke it here when you’re done.</p>`, 'api scoped tokens permissions revoke personal restrict only access control'),
    topic('mcp', 'Connect an agent with MCP', `
      <p>Configure a trusted MCP client to launch the local <code>wzyrm</code> command
      with one argument, <code>mcp</code>, over standard input and output.</p>
      ${command('wzyrm mcp', 'MCP command')}
      <p>Set <code>WZYRM_URL</code> and a <a href="#tokens">scoped</a> <code>WZYRM_TOKEN</code>
      in the client’s private environment. A local connection without a token can have owner access.
      Start with a search. Review what the client sends to any external model before allowing
      it to read, post or tag items.</p>`, 'ai hermes stdio server setup model context protocol support use'),
    topic('plugins', 'Plugins and OCR', `
      <p>The hub reads TOML manifests in <code>~/.wzyrm/plugins/</code> to load plugins.
      Each file can define a command to run on an event or add an action to the app.
      Review the command before enabling it. Plugins run as separate programs on your hub.</p>
      <p>For example, the optional <a href="${repository}/tree/main/plugins/apple-vision-ocr">Apple Vision plugin</a>
      on macOS makes text in screenshots searchable.</p>`, 'optical character recognition search screenshots automation')
  ]
};

const help = {
  id: 'help', title: 'Updates, themes & FAQ', icon: 'help',
  lead: 'Open Settings to check your version, change the way wzyrm looks or adjust a shortcut.',
  topics: [
    topic('updates', 'Signed desktop updates', `
      <p>In <strong>General</strong>, find <strong>Updates</strong>. By default the app checks GitHub
      every 12 hours. You can turn off automatic checks or choose <strong>Check for updates</strong>
      at any time.</p>
      <p>On Mac, Windows and Linux AppImage, save drafts and finish recordings and transfers.
      Choose <strong>Download &amp; Install</strong>, then <strong>Install &amp; Restart</strong>.
      wzyrm verifies the signature and version. This updates the app and its bundled hub.
      On Debian, use your package manager or the new ${assetLink('deb', 'Debian package')}.</p>`, 'in-app upgrade latest version'),
    topic('hub-updates', 'Update a separate hub', `
      <p>A separate server needs its own update. Check the
      <a href="${repository}/blob/main/CHANGELOG.md">release notes</a> and make a
      <a href="#backups">backup</a>. For a NAS using the project’s Compose file, run
      this in its folder, then reconnect and check the hub version in Settings.</p>
      ${command('docker compose pull && docker compose up -d', 'NAS update command')}`, 'docker changelog'),
    topic('themes', 'Themes and CSS', `
      <p>Choose <strong>System</strong> in <strong>General</strong> to follow your computer,
      or pick Light, Paper, Mono, Dark or Charcoal. For a custom theme, choose
      <strong>Copy Starter CSS</strong>, edit the file and choose <strong>Import .css</strong>.
      The hub stores themes in <code>~/.wzyrm/themes/</code>.</p>`, 'appearance color colour mode change switch'),
    topic('shortcuts', 'Can I change a shortcut?', `
      <p>Press <kbd>?</kbd> in wzyrm or open <strong>Hotkeys</strong> in <strong>Settings</strong>.
      This is also where you can change the system-wide Quick Capture and Quick Find shortcuts.
      To hide workspace controls, press ${shortcut('Shift .')} for Quiet Mode.
      Press it again to bring them back.</p>`, 'keyboard shortcuts hotkeys'),
    topic('privacy', 'Who can see my saves?', `
      <p>Your library lives on the hub you choose. Paired devices can reach it.
      You can use wzyrm without an account, an AI service or an API key.
      Optional services like cloud storage and external agents receive the data you give them.
      Archiving a link contacts the source site.</p>
      <p>Choose <strong>Share</strong> to make a read-only link for 24 hours. Check who can
      reach the hub and what they’ll see. A <strong>Snapshot</strong> keeps future edits private.
      Choose a live link only to share later changes. Older links stay live.
      Revoke links in <strong>Tokens &amp; Shares</strong>.</p>`, 'private sharing data share links public required files others'),
    topic('transfers', 'What if a save fails?', `
      <p><strong>Waiting to sync</strong> means your device will retry when you reconnect.
      For a failed save, open <strong>Transfers</strong> in the status strip to retry or
      change the destination. If you see a storage warning, keep the window open until the save succeeds.</p>
      <p>Choose <strong>Restore to composer</strong> to edit the draft. Retries pause until you save
      or discard it. If you switch apps while recording a memo, look for the audio in the original draft.</p>`, 'offline outbox retry failed 25mb storage warning waiting to sync'),
    topic('undo', 'Can I recover a deletion?', `
      <p>Press ${shortcut('Z')} outside a text field to undo. Later, open
      <strong>Recently Deleted</strong> in the sidebar and choose <strong>Restore</strong>.
      Permanently deleted items and emptied trash can’t be recovered there.</p>`, 'trash delete undelete posts files'),
    topic('support', 'Where can I get help?', `
      <p>Ask a question on <a href="${discord}">Discord</a> or report a problem on
      <a href="${repository}/issues">GitHub</a>. Include your system, app version
      and the steps that led to the problem. Leave out private files, pairing links and tokens.</p>`, 'community bug issues join github discord contact support')
  ]
};

export const chapters = [quickStart, devices, finding, studio, capture, storage, tools, help];
