import { fileURLToPath } from 'node:url'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'
import { VitePWA } from 'vite-plugin-pwa'

export default defineConfig({
  plugins: [react(), tailwindcss(), VitePWA({
    registerType: 'prompt',
    injectRegister: false,
    manifest: {
      id: '/', name: 'LightBook 轻阅', short_name: 'LightBook', lang: 'zh-CN',
      description: '管理书架、继续阅读并下载离线书籍。',
      start_url: '/', scope: '/', display: 'standalone', theme_color: '#fafaf8', background_color: '#fafaf8',
      categories: ['books', 'lifestyle'],
      shortcuts: [
        { name: '我的书架', short_name: '书架', url: '/#shelf', icons: [{ src: '/icon-lightbook-192.png', sizes: '192x192' }] },
        { name: '离线书库', short_name: '离线书库', url: '/#downloads', icons: [{ src: '/icon-lightbook-192.png', sizes: '192x192' }] },
      ],
      icons: [
        { src: '/icon-lightbook-192.png', sizes: '192x192', type: 'image/png', purpose: 'any' },
        { src: '/icon-lightbook-512.png', sizes: '512x512', type: 'image/png', purpose: 'any' },
        { src: '/icon-lightbook-maskable-512.png', sizes: '512x512', type: 'image/png', purpose: 'maskable' },
      ],
    },
    workbox: {
      globPatterns: ['**/*.{js,css,html,woff2,png,svg,ico}'],
      navigateFallback: '/index.html',
      // Offline navigation is limited to the reader shell. In particular,
      // admin pages and APIs must never fall back to cached app content.
      navigateFallbackAllowlist: [/^\/(?:index\.html|(?:book|read)\/[a-f0-9]{32})?(?:\?.*)?$/],
      cleanupOutdatedCaches: true,
      clientsClaim: true,
    },
  })],
  resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
  server: {
    proxy: { '/api': { target: process.env.LIGHTBOOK_DEV_API ?? 'http://127.0.0.1:28823' } },
  },
  build: {
    assetsInlineLimit: 0,
    rolldownOptions: {
      output: {
        codeSplitting: {
          groups: [
            { name: 'react', test: /[/\\]node_modules[/\\](?:react|react-dom|scheduler)[/\\]/ },
            { name: 'heroui', test: /[/\\]node_modules[/\\]@heroui[/\\]/ },
            { name: 'react-aria', test: /[/\\]node_modules[/\\](?:(?:react-aria(?:-components)?|react-stately)[/\\]|@(?:react-aria|react-stately|internationalized)[/\\])/ },
          ],
        },
      },
    },
  },
})
