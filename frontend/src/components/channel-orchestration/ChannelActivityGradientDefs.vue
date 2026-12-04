<script setup lang="ts">
// 所有渠道共享 7 档成功率色带，避免逐行重复定义 gradient。
const colors = [
  'rgb(34, 197, 94)',
  'rgb(132, 204, 22)',
  'rgb(250, 204, 21)',
  'rgb(251, 146, 60)',
  'rgb(249, 115, 22)',
  'rgb(239, 68, 68)',
  'rgb(220, 38, 38)',
]
</script>

<template>
  <svg class="activity-gradient-defs" aria-hidden="true" width="0" height="0">
    <defs>
      <linearGradient
        v-for="(color, index) in colors"
        :id="`ccx-act-g${index}`"
        :key="color"
        x1="0%"
        y1="0%"
        x2="0%"
        y2="100%"
      >
        <stop offset="0%" :stop-color="color" stop-opacity="0.8" />
        <stop offset="100%" :stop-color="color" stop-opacity="0.3" />
      </linearGradient>
    </defs>
  </svg>
</template>

<style scoped>
.activity-gradient-defs {
  position: absolute;
}
</style>
