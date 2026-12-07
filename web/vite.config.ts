import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

export default defineConfig({
  plugins: [react()],
  server: { proxy: Object.fromEntries(['/api', '/v1', '/health', '/free', '/render'].map((p) => [p, 'http://127.0.0.1:8080'])) },
})
