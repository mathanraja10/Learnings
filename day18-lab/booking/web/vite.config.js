import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'

// No dev proxy any more: the React app (5173) calls Laravel (8000) directly using VITE_API_URL,
// so the browser performs real cross-origin requests and Laravel's CORS config has to allow them.
export default defineConfig({ plugins: [react()] })
