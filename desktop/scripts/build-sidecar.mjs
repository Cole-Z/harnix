#!/usr/bin/env node
/**
 * Build the harnix CLI/daemon as a Tauri sidecar named
 * binaries/harnix-<target-triple>[.exe]
 */
import { execFileSync, execSync } from 'node:child_process'
import { mkdirSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

const scriptDir = dirname(fileURLToPath(import.meta.url))
const desktopDir = join(scriptDir, '..')
const repoRoot = join(desktopDir, '..')
const tauriDir = join(desktopDir, 'src-tauri')

function hostTriple() {
  try {
    return execFileSync('rustc', ['--print', 'host-tuple'], { encoding: 'utf8' }).trim()
  } catch {
    const verbose = execFileSync('rustc', ['-vV'], { encoding: 'utf8' })
    const line = verbose.split('\n').find((l) => l.startsWith('host: '))
    if (!line) throw new Error('unable to determine rustc host triple')
    return line.slice('host: '.length).trim()
  }
}

function goTarget(triple) {
  const arch = triple.startsWith('aarch64') || triple.startsWith('arm64') ? 'arm64' : 'amd64'
  if (triple.includes('windows')) return { GOOS: 'windows', GOARCH: arch, ext: '.exe' }
  if (triple.includes('apple-darwin') || triple.includes('darwin')) {
    return { GOOS: 'darwin', GOARCH: arch, ext: '' }
  }
  if (triple.includes('linux')) return { GOOS: 'linux', GOARCH: arch, ext: '' }
  throw new Error(`unsupported target triple: ${triple}`)
}

const triple = (process.env.TAURI_TARGET || process.env.CARGO_BUILD_TARGET || hostTriple()).trim()
const { GOOS, GOARCH, ext } = goTarget(triple)
const outDir = join(tauriDir, 'binaries')
mkdirSync(outDir, { recursive: true })
const outFile = join(outDir, `harnix-${triple}${ext}`)

execSync(`go build -o ${JSON.stringify(outFile)} ./cmd/harnix`, {
  cwd: repoRoot,
  stdio: 'inherit',
  env: {
    ...process.env,
    CGO_ENABLED: '0',
    GOOS,
    GOARCH,
  },
})

console.log(`sidecar ready: ${outFile}`)
