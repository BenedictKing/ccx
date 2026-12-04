<script setup lang="ts">
import type { ActivityBar } from '../../composables/useChannelActivity'

defineProps<{ bars: ActivityBar[] }>()
</script>

<template>
  <svg
    class="activity-chart-bg"
    aria-hidden="true"
    preserveAspectRatio="none"
    viewBox="0 0 150 100"
  >
    <template v-for="(bar, index) in bars" :key="index">
      <rect
        v-if="bar.v"
        :x="bar.x"
        :y="bar.y"
        :width="bar.width"
        :height="bar.height"
        :fill="`url(#ccx-act-g${bar.g})`"
        :rx="bar.radius"
        :ry="bar.radius"
        class="activity-bar"
      />
    </template>
  </svg>
</template>

<style scoped>
.activity-chart-bg {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  pointer-events: none;
  z-index: 0;
}

/* 数据更新时禁用缩放动画，避免柱形抖动。 */
.activity-bar {
  transition: none;
}
</style>
