import { ref } from 'vue'
import { ApiError } from '@/lib/api'
import { i18n } from '@/i18n'

export type ToastKind = 'success' | 'error' | 'info' | 'warning'

export interface Toast {
  id: number
  kind: ToastKind
  message: string
}

const toasts = ref<Toast[]>([])
let nextId = 1

export function useToasts() {
  function push(kind: ToastKind, message: string, timeout = 5000) {
    const id = nextId++
    toasts.value.push({ id, kind, message })
    if (timeout > 0) {
      window.setTimeout(() => dismiss(id), timeout)
    }
    return id
  }
  function dismiss(id: number) {
    toasts.value = toasts.value.filter((t) => t.id !== id)
  }
  function success(message: string) {
    return push('success', message)
  }
  function info(message: string) {
    return push('info', message)
  }
  function warning(message: string) {
    return push('warning', message, 7000)
  }
  return { toasts, push, dismiss, success, info, warning }
}

/** Converts an API error into a localised, user-safe message. */
export function errorMessage(err: unknown): string {
  if (err instanceof ApiError) {
    const key = `errors.friendly.${err.code}`
    if (i18n.global.te(key)) {
      return i18n.global.t(key)
    }
    if (err.status === 0 || err.message === 'Failed to fetch') {
      return i18n.global.t('errors.network')
    }
    return err.message || i18n.global.t('errors.generic')
  }
  if (err instanceof Error) {
    if (err.message === 'Failed to fetch') {
      return i18n.global.t('errors.network')
    }
    return err.message
  }
  return i18n.global.t('errors.generic')
}

export function toastError(err: unknown) {
  useToasts().push('error', errorMessage(err), 8000)
}
