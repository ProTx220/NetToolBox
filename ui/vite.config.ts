import { writeFileSync } from 'node:fs'
import { svelte } from '@sveltejs/vite-plugin-svelte'
import { defineConfig, type Plugin } from 'vite'

// Notes which npm packages the build took, for packaging/licenses.
function bundled(): Plugin {
  return {
    name: 'bundled-packages',
    apply: 'build',
    generateBundle() {
      const names = new Set<string>()
      for (const id of this.getModuleIds()) {
        const m = /.*[\\/]node_modules[\\/]((?:@[^\\/]+[\\/])?[^\\/]+)[\\/]/.exec(id)
        if (m) names.add(m[1].replace('\\', '/'))
      }
      writeFileSync('node_modules/.bundled.json', JSON.stringify([...names].sort()))
    },
  }
}

// The build goes straight into the Go embed folder, so `go build` picks it up.
// `npm run dev` proxies the API to a backend started with `nettoolbox serve` (port 8080).
export default defineConfig({
  plugins: [svelte(), bundled()],
  build: {
    outDir: '../internal/webui/dist',
    emptyOutDir: true,
    chunkSizeWarningLimit: 1024,
  },
  server: {
    proxy: {
      '/api': { target: 'http://127.0.0.1:8080', ws: true },
      '/auth': 'http://127.0.0.1:8080',
      '/metrics': 'http://127.0.0.1:8080',
    },
  },
})
