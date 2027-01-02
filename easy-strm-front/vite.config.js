import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import tailwindcss from '@tailwindcss/vite'
import { precompress } from './vite-plugins/precompress.js'

export default defineConfig({
  plugins: [
    vue(),
    tailwindcss(),
    precompress()
  ],
  build: {
    rollupOptions: {
      output: {
        // 把单个图标、小工具函数等碎 chunk 合并进引用它们的 chunk（HTTP/1.1 下减少请求瀑布）。
        experimentalMinChunkSize: 8 * 1024,
        manualChunks(id) {
          if (/\/node_modules\/(vue|@vue|vue-router)\//.test(id)) return 'vendor-vue'
          return undefined
        }
      }
    }
  },
  server: {
    port: 3001,
    proxy: {
      '/share-strm/': {
        target: 'http://localhost:8082',
        changeOrigin: true
      },
      '/api': {
        target: 'http://localhost:8082',
        changeOrigin: true,
        rewrite: (path) => path.replace(/^\/api/, ''),
        configure: (proxy) => {
          proxy.on('proxyReq', (proxyReq) => {
            if (proxyReq.getHeader('origin')) {
              proxyReq.setHeader('origin', 'http://localhost:8082')
            }
          })
        }
      }
    }
  }
})
