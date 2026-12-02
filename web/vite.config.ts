import { fileURLToPath, URL } from 'node:url'
import { defineConfig, type Plugin } from 'vite'
import vue from '@vitejs/plugin-vue'

/**
 * 剔除 @acdc-awa/cloudscape-vue/styles.css 中内联的 8 个 Open Sans Base64 WOFF2（约 183 KB / 136 KB gzip）：
 * 本面板已在 styles/tokens.scss 将全站字体覆写为自托管 HarmonyOS Sans SC，
 * 这 8 段内联字体属于完全死体积，会直接阻塞首屏 CSS 下载与解析。
 */
function stripCloudscapeInlineFonts(): Plugin {
  const reOpenSansDataFont = /@font-face\s*\{[^}]*font-family\s*:\s*['"]?Open Sans['"]?[^}]*data:font\/woff2;base64[^}]*\}/g
  return {
    name: 'xpanel-strip-cloudscape-inline-fonts',
    enforce: 'pre',
    transform(code, id) {
      const normalized = id.replace(/\\/g, '/')
      if (normalized.includes('cloudscape-vue') && normalized.endsWith('styles.css')) {
        return { code: code.replace(reOpenSansDataFont, ''), map: null }
      }
      return null
    },
  }
}

export default defineConfig({
  plugins: [
    stripCloudscapeInlineFonts(),
    vue(),
  ],
  resolve: {
    alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) },
    dedupe: [
      'vue',
      'codemirror',
      '@codemirror/state',
      '@codemirror/view',
      '@codemirror/language',
      '@codemirror/language-data',
      '@codemirror/lint',
      '@codemirror/search',
      '@lezer/highlight',
    ],
  },
  css: {
    preprocessorOptions: {
      scss: {
        api: 'modern',
        // 断点变量集中在 src/styles/breakpoints.scss，注入到每个 scss 文件开头：
        // 组件内直接写 $bp-phone 等，不必逐个 @use
        loadPaths: [fileURLToPath(new URL('./src/styles', import.meta.url))],
        additionalData: "@use 'breakpoints' as *;\n",
      },
    },
  },
  build: {
    rollupOptions: {
      output: {
        // CodeMirror + YAML 解析器（订阅模板/入站 JSON/路由 JSON 三处编辑器共用）体积较大且版本稳定，
        // 单独成 chunk 便于长期缓存，避免改动业务代码就让用户重下整个页面 chunk。
        manualChunks: {
          codemirror: [
            'codemirror',
            '@codemirror/lang-yaml',
            '@codemirror/lang-json',
            '@codemirror/lint',
            '@codemirror/language',
            '@codemirror/view',
            '@codemirror/state',
            '@lezer/highlight',
            'yaml',
          ],
        },
      },
    },
  },
  server: {
    port: 5173,
    host: '0.0.0.0',
    proxy: {
      // 开发期把 /api 转发到主控后端（避免 CORS）；生产由反代同域反代
      // 三端口模型：SPA 与 API 合并监听 APP_PORT（默认 18080），故直接指面板端口
      '/api': {
        target: 'http://127.0.0.1:18080',
        changeOrigin: true,
      },
      '/media': {
        target: 'http://127.0.0.1:18080',
        changeOrigin: true,
      },
      '/site-assets': {
        target: 'http://127.0.0.1:18080',
        changeOrigin: true,
      },
    },
  },
})