import { createApp } from "vue";

const path = location.pathname.replace(/\/$/, "");
async function start() {
  document.title = path.endsWith("/manage") ? "NEX · 群组与频道" : path.endsWith("/revive") ? "NEX · 验证复活" : "NEX · 平台管理后台";
  if (path.endsWith("/revive")) return import("./Revival.vue");
  if (path.endsWith("/manage")) return import("./App.vue");
  return import("./Platform.vue");
}
start().then(({ default: App }) => createApp(App).mount("#app"));
