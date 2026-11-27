<script setup lang="ts">
import { ref, useId } from 'vue'
import { MoreVertical } from '@lucide/vue'
import { useI18n } from 'vue-i18n'
const { t } = useI18n()
const id = useId()
const trigger = ref<HTMLButtonElement>()
const panel = ref<HTMLElement>()
const position = ref({ left: '0px', top: '0px' })
function place() {
  const rect = trigger.value?.getBoundingClientRect()
  const el = panel.value
  if (!rect || !el?.matches(':popover-open')) return
  position.value = {
    left: Math.max(4, rect.right - el.offsetWidth) + 'px',
    top: Math.max(4, Math.min(rect.bottom, window.innerHeight - el.offsetHeight - 4)) + 'px',
  }
}
</script>
<template>
  <button class="icon-btn" :title="t('common.actions')" type="button" ref="trigger" :popovertarget="id" @click.stop><MoreVertical :size="16" /></button>
  <div ref="panel" :id="id" popover="auto" @toggle="place" class="action-menu" :style="position" @click.stop="panel?.hidePopover()"><slot /></div>
</template>
<style scoped>
.action-menu { position: fixed; inset: auto; margin: 0; padding: 4px; border: 1px solid var(--border); border-radius: 6px; background: var(--panel); color: var(--text); box-shadow: 0 4px 16px #0003; }
.action-menu:popover-open { display: grid; gap: 2px; }
.action-menu :deep(button) { justify-content: start; }
</style>
