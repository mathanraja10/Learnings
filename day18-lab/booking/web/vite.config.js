import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

export default defineConfig({
  plugins: [react()],
  // forward /api to Laravel so the browser sees one origin (no CORS setup needed)
  server: { proxy: { '/api': process.env.API_URL || 'http://localhost:8000' } },
})
