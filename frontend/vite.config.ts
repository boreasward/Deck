import { defineConfig } from 'vite'
import { viteSingleFile } from 'vite-plugin-singlefile'

export default defineConfig(({ mode }) =>
  mode === 'preview'
    ? {
        base: './',
        plugins: [viteSingleFile()],
        build: { outDir: 'dist-preview', rollupOptions: { input: 'preview.html' } },
      }
    : { base: './', build: { outDir: 'production' } },
)
