/** @type {import('tailwindcss').Config} */
export default {
  content: ['./index.html', './src/**/*.{ts,tsx}'],
  theme: {
    extend: {
      colors: {
        ink: '#02070b',
        panel: '#04111a',
        line: '#0b3442',
        cyan: { DEFAULT: '#22e4ff', dim: '#0f7d8f' },
        phosphor: '#39ff88',
        amber: '#ffb020',
        alert: '#ff3b5c',
      },
      fontFamily: {
        mono: ['"JetBrains Mono"', '"SFMono-Regular"', 'Menlo', 'Consolas', '"PingFang SC"', '"Microsoft YaHei"', 'monospace'],
      },
    },
  },
  plugins: [],
}
