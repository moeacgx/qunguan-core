<script setup>
defineProps({ name: { type: String, required: true } });

const shapes = {
  menu: "M4 6h16M4 12h16M4 18h16",
  message: "M5 4h14a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H9l-6 4V6a2 2 0 0 1 2-2Z M7 11h.1m5 0h.1m5 0h.1",
  ban: "M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0Z M6 6l12 12",
  moon: "M21 13a9 9 0 1 1-10-10 7 7 0 0 0 10 10Z",
  chart: "M3 20h18 M6 16v-5 M12 16V4 M18 16V8",
  key: "M14 10a5 5 0 1 1 2 3L9 20H4v-5l5-5h5Z M17 7h.1",
  security: "M6 10V7a6 6 0 0 1 12 0v3M4 10h16v11H4zM12 14v3",
  audit: "M4 7a9 9 0 1 1-1 8M3 3v5h5M12 7v5l4 2",
  brand: "M3 11.5 21 4l-4.5 16-5.3-5.4L8 17l.8-5.1L18 7l-10 6z",
  dashboard: "M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h7v7h-7z",
  system: "M4 7h16M4 17h16 M8 5v4m8 6v4",
  defaults: "M12 22s7-3 7-9V6l-7-4-7 4v7c0 6 7 9 7 9Z M9 12l2 2 4-4",
  groups: "M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2 M22 21v-2a4 4 0 0 0-3-3.9 M13 7a4 4 0 1 1-8 0 4 4 0 0 1 8 0Z M16 3.1a4 4 0 0 1 0 7.8",
  bot: "M12 6V3H9 M5 6h14a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2Z M8 11v1m8-1v1 M9 16h6",
  pulse: "M2 12h5l3-7 4 14 3-7h5",
  spark: "M12 2l2.2 7.8L22 12l-7.8 2.2L12 22l-2.2-7.8L2 12l7.8-2.2L12 2Z",
  clock: "M22 12a10 10 0 1 1-20 0 10 10 0 0 1 20 0Z M12 7v5l3 2",
  refresh: "M20 7v5h-5 M4 17v-5h5 M5.6 8a7 7 0 0 1 11.7-2.4L20 9 M4 15l2.7 3.4A7 7 0 0 0 18.4 16",
  arrow: "M9 6l6 6-6 6",
  back: "m14 6-6 6 6 6 M8 12h12",
  check: "m5 12 4 4L19 6",
  logout: "M11 4H5v16h6 M10 12h11m-4-4 4 4-4 4",
  external: "M14 4h6v6m0-6-9 9 M20 13v7H4V4h7",
  info: "M22 12a10 10 0 1 1-20 0 10 10 0 0 1 20 0Z M12 11v5m0-8h.01",
  welcome: "M4 4h16v13H9l-5 4V4Z M8 9h8m-8 4h5",
  filter: "M3 5h18l-7 8v5l-4 2v-7L3 5Z",
  plus: "M12 5v14 M5 12h14",
  close: "m6 6 12 12 M18 6 6 18",
};
</script>

<template>
  <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.65" stroke-linecap="round" stroke-linejoin="round" class="ow-icon">
    <path :d="shapes[name]" />
  </svg>
</template>
