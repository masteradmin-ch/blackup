import { readFileSync } from 'node:fs';
import { defineConfig, type Plugin } from 'vitest/config';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import { svelteTesting } from '@testing-library/svelte/vite';

// The font's licence must travel with it; nothing imports the text, so Vite would leave it out.
const fontLicence: Plugin = {
  name: 'font-licence',
  apply: 'build',
  generateBundle() {
    const source = readFileSync(new URL('./src/assets/fonts/OFL.txt', import.meta.url), 'utf8');
    this.emitFile({ type: 'asset', fileName: 'assets/hanken-grotesk-OFL.txt', source });
  },
};

// Tauri expects a fixed dev port and no screen clearing (its own output stays visible).
export default defineConfig({
  plugins: [svelte(), svelteTesting(), fontLicence],
  clearScreen: false,
  server: { port: 5173, strictPort: true },
  build: { target: 'es2022', outDir: 'dist', emptyOutDir: true },
  test: {
    environment: 'jsdom',
    setupFiles: ['./src/test/setup.ts'],
    include: ['src/**/*.test.ts', 'e2e/cluster.test.ts'],
    restoreMocks: true,
    css: { include: /Sidebar\.svelte/ }, // its test checks what scrolls
  },
});
