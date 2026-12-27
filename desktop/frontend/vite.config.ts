import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import wails from '@wailsio/runtime/plugins/vite'
import tailwindcss from '@tailwindcss/vite'
import path from 'node:path'

// https://vitejs.dev/config/
export default defineConfig({
  plugins: [vue(), wails(path.resolve(__dirname, './bindings')), tailwindcss()],
  server: {
    host: '127.0.0.1'
  },
  resolve: {
    alias: {
      '@': path.resolve(__dirname, './src'),
      '@bindings': path.resolve(__dirname, './bindings')
    }
  }
  // 不配置 manualChunks：资源由本地二进制提供，拆 vendor 无缓存收益；
  // 为 apexcharts 分组还会把浏览器用不到的 SSR 副本并入启动加载。
})
