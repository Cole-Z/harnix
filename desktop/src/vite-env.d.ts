/// <reference types="vite/client" />

interface ImportMetaEnv {
  readonly VITE_HARNIX_ADDR?: string
  readonly VITE_HARNIX_TOKEN?: string
}

interface ImportMeta {
  readonly env: ImportMetaEnv
}