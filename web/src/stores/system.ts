import { defineStore } from 'pinia'
import { api } from '@/lib/api'
import { realtime } from '@/lib/ws'
import type { Notification } from '@/lib/types'

let unsubscribers: Array<() => void> = []

export const useSystem = defineStore('system', {
  state: () => ({
    unread: 0,
    activeJobs: 0,
    queuePaused: false,
    icmpAvailable: false,
    connected: false,
    recent: [] as Notification[],
    started: false,
  }),
  actions: {
    async refreshCounts() {
      try {
        const [unread, jobs] = await Promise.all([
          api<{ unread: number }>('/notifications/unread-count'),
          api<{ total: number }>('/jobs?active=true&per_page=1'),
        ])
        this.unread = unread.unread
        this.activeJobs = jobs.total
      } catch {
        // the page still works without counters
      }
    },
    async loadRecent() {
      try {
        const result = await api<{ items: Notification[] }>('/notifications?per_page=8')
        this.recent = result.items
      } catch {
        this.recent = []
      }
    },
    start() {
      if (this.started) return
      this.started = true
      this.connected = realtime.connected.value
      unsubscribers.push(
        realtime.on('notification', (data) => {
          const item = data as Notification
          this.unread += 1
          this.recent = [item, ...this.recent].slice(0, 8)
        }),
        realtime.on('hello', (data) => {
          const hello = data as { unread?: number; icmp_available?: boolean }
          this.unread = hello.unread ?? this.unread
          this.icmpAvailable = Boolean(hello.icmp_available)
          this.connected = true
          void this.refreshCounts()
        }),
        realtime.on('job', () => {
          void this.refreshCounts()
        }),
        realtime.on('_open', () => {
          this.connected = true
          void this.refreshCounts()
        }),
      )
      this.connected = realtime.connected.value
      void this.refreshCounts()
      const interval = window.setInterval(() => {
        this.connected = realtime.connected.value
        void this.refreshCounts()
      }, 60000)
      unsubscribers.push(() => window.clearInterval(interval))
    },
    stop() {
      for (const unsubscribe of unsubscribers) unsubscribe()
      unsubscribers = []
      this.started = false
    },
    async markRead(id: number) {
      const result = await api<{ unread: number }>(`/notifications/${id}/read`, { method: 'POST' })
      this.unread = result.unread
      const item = this.recent.find((n) => n.id === id)
      if (item) item.read_at = Math.floor(Date.now() / 1000)
    },
    async markAllRead() {
      await api('/notifications/read-all', { method: 'POST' })
      this.unread = 0
      this.recent = this.recent.map((n) => ({ ...n, read_at: Math.floor(Date.now() / 1000) }))
    },
  },
})
