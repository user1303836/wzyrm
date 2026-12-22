import { readFileSync } from 'node:fs';
import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import tailwindcss from '@tailwindcss/vite';

export default defineConfig({
  plugins: [
    svelte(),
    tailwindcss(),
    {
      name: 'wzyrm-offline-shell',
      apply: 'build',
      enforce: 'post',
      generateBundle(_, bundle) {
        const assets = Object.keys(bundle).filter((path) => /\.(js|css)$/.test(path)).map((path) => '/' + path);
        const worker = readFileSync(new URL('./public/sw.js', import.meta.url), 'utf8');
        this.emitFile({
          type: 'asset',
          fileName: 'sw.js',
          source: `self.shellAssets = ${JSON.stringify(assets)};\n${worker}`
        });
      }
    }
  ],
  server: {
    port: 5173,
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:7433',
        changeOrigin: true,
        ws: true
      },
      '/share-target': {
        target: 'http://127.0.0.1:7433',
        changeOrigin: true
      }
    }
  },
  build: {
    target: 'es2022',
    outDir: 'dist',
    emptyOutDir: true,
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (id.includes('/node_modules/svelte/')) return 'svelte';
          if (/\/components\/(Sidebar|MergeChannelsModal|ContextMenu|DragPreview|PointerDropPalette|ChannelDestPicker)\.svelte$/.test(id)) return 'channels';
          if (/\/components\/(ItemCard|MediaGrid|AudioBrowser|FilesListView|Lightbox)\.svelte$/.test(id)) return 'media';
        }
      }
    }
  }
});
