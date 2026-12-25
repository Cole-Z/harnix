/** Thin wrappers around Tauri plugins with browser fallbacks. */

export async function pickWorkspaceFolder(): Promise<string | null> {
  try {
    const { invoke } = await import('@tauri-apps/api/core')
    const path = await invoke<string | null>('pick_folder')
    if (path) return path
  } catch {
  }
  try {
    const { open } = await import('@tauri-apps/plugin-dialog')
    const selected = await open({
      directory: true,
      multiple: false,
      title: 'Choose workspace folder',
    })
    if (typeof selected === 'string') return selected
    return null
  } catch {
    const path = window.prompt('Workspace folder path')
    return path && path.trim() ? path.trim() : null
  }
  return null
}

export async function notifyOS(title: string, body: string): Promise<void> {
  try {
    const { invoke } = await import('@tauri-apps/api/core')
    await invoke('notify', { title, body })
    return
  } catch {
  }
  try {
    const { isPermissionGranted, requestPermission, sendNotification } = await import(
      '@tauri-apps/plugin-notification'
    )
    let granted = await isPermissionGranted()
    if (!granted) {
      const perm = await requestPermission()
      granted = perm === 'granted'
    }
    if (granted) {
      sendNotification({ title, body })
    }
  } catch {
    /* browser / no tauri */
  }
}