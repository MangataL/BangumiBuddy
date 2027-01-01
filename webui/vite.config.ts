import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import path from 'path'
import { gzipSync } from 'node:zlib'

// https://vite.dev/config/
export default defineConfig({
  plugins: [
    react(),
    {
      name: "precompress-assets",
      apply: "build",
      generateBundle: {
        // 等 Vite 写完动态导入的依赖映射再压缩。
        order: "post",
        handler(_, bundle) {
          for (const file of Object.values(bundle)) {
            if (!/\.(js|css)$/.test(file.fileName)) continue;
            const source = file.type === "chunk" ? file.code : file.source;
            if (source.length < 1024) continue;
            this.emitFile({
              type: "asset",
              fileName: file.fileName + ".gz",
              source: gzipSync(source, { level: 9 }),
            });
          }
        },
      },
    },
  ],
  resolve: {
    alias: {
      "@": path.resolve(__dirname, "./src"),
    },
  },
  css: {
    postcss: "./postcss.config.cjs",
  },
  server: {
    port: 6936,
    open: true,
    host: true,
    proxy: {
      "/apis": {
        target: "http://localhost:6937",
        changeOrigin: true,
      },
    },
  },
});
