import { ref } from 'vue'

type Handler = (data: unknown, ts: number) => void

class RealtimeClient {
  readonly connected = ref(false)
  readonly lastError = ref<string | null>(null)

  private socket: WebSocket | null = null
  private handlers = new Map<string, Set<Handler>>()
  private retry = 0
  private timer: number | null = null
  private shouldRun = false

  start() {
    this.shouldRun = true
    this.connect()
  }

  stop() {
    this.shouldRun = false
    if (this.timer !== null) {
      window.clearTimeout(this.timer)
      this.timer = null
    }
    this.socket?.close()
    this.socket = null
    this.connected.value = false
  }

  on(topic: string, handler: Handler): () => void {
    let set = this.handlers.get(topic)
    if (!set) {
      set = new Set()
      this.handlers.set(topic, set)
    }
    set.add(handler)
    return () => set?.delete(handler)
  }

  private connect() {
    if (!this.shouldRun) return
    if (this.socket && (this.socket.readyState === WebSocket.OPEN || this.socket.readyState === WebSocket.CONNECTING)) {
      return
    }
    const scheme = window.location.protocol === 'https:' ? 'wss' : 'ws'
    const socket = new WebSocket(`${scheme}://${window.location.host}/api/ws`)
    this.socket = socket

    socket.onopen = () => {
      this.connected.value = true
      this.lastError.value = null
      this.retry = 0
      this.emit('_open', null, Date.now())
    }
    socket.onmessage = (event) => {
      try {
        const message = JSON.parse(event.data as string) as { type: string; data: unknown; ts: number }
        this.emit(message.type, message.data, message.ts)
      } catch {
        // ignore malformed frames
      }
    }
    socket.onerror = () => {
      this.lastError.value = 'websocket_error'
    }
    socket.onclose = () => {
      this.connected.value = false
      this.socket = null
      this.scheduleReconnect()
    }
  }

  private scheduleReconnect() {
    if (!this.shouldRun) return
    const base = Math.min(30000, 1000 * 2 ** this.retry)
    const jitter = Math.floor(Math.random() * 500)
    this.retry = Math.min(this.retry + 1, 6)
    this.timer = window.setTimeout(() => this.connect(), base + jitter)
  }

  private emit(topic: string, data: unknown, ts: number) {
    const set = this.handlers.get(topic)
    if (!set) return
    for (const handler of set) {
      try {
        handler(data, ts)
      } catch (err) {
        console.error('realtime handler failed', err)
      }
    }
    const all = this.handlers.get('*')
    if (all) {
      for (const handler of all) {
        try {
          handler({ topic, data }, ts)
        } catch {
          // ignore
        }
      }
    }
  }
}

export const realtime = new RealtimeClient()
