# Harnix Desktop

Mission Control UI for the Harnix daemon — Vite + React + TypeScript + Tailwind, wrapped with Tauri v2.

## Prerequisites

- Node.js 20+
- npm
- Go 1.26+ (builds the bundled `harnix` sidecar)
- For native builds: Rust toolchain and Tauri system deps (WebKit/GTK on Linux)

## Web development (against a running daemon)

```bash
cd desktop
npm install
```

Set daemon discovery (optional if defaults work):

```bash
export VITE_HARNIX_ADDR=http://127.0.0.1:17432
export VITE_HARNIX_TOKEN=your-token
```

```bash
npm run dev
```

Open the Vite URL (default `http://localhost:5173`).

## Scripts

| Script        | Description                |
|---------------|----------------------------|
| `npm run dev` | Vite dev server            |
| `npm run build` | Production web build     |
| `npm run preview` | Preview production build |
| `npm run typecheck` | `tsc --noEmit`       |
| `npm run test` | Vitest unit tests         |

## Tauri

```bash
npm install
npm run sidecar      # writes src-tauri/binaries/harnix-<target-triple>
npm run tauri dev    # requires @tauri-apps/cli
npm run tauri build
```

The shell window title is **Harnix**. Plugins: dialog, notification. Release installers ship the sidecar beside the app executable so the daemon can start without a separate CLI install.

## API

The client in `src/lib/api.ts` talks to `/v1/*` on the daemon base URL from `VITE_HARNIX_*`, or `localStorage` keys `harnix_daemon_addr` / `harnix_daemon_token`.