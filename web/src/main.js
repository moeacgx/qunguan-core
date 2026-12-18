import { createApp } from "vue";

const path = location.pathname.replace(/\/$/, "");
const isMini = path.endsWith("/manage") || path.endsWith("/revive") || path.endsWith("/verify") || path.endsWith("/verify-game");

// 仅 Telegram 内的小程序加载官方桥接脚本。页面可直接用签名数据登录，避免等待外部脚本。
function signalReady() {
  if (window.Telegram?.WebApp) {
    window.Telegram.WebApp.ready();
    return;
  }
  if (!new URLSearchParams(location.hash.slice(1)).has("tgWebAppPlatform")) return;
  const script = document.createElement("script");
  script.src = "https://telegram.org/js/telegram-web-app.js?62";
  script.referrerPolicy = "no-referrer";
  script.onload = () => window.Telegram?.WebApp?.ready();
  document.head.appendChild(script);
}

async function start() {
  if (path.endsWith("/verify-game")) return import("./VerifyGame.vue");
  if (path.endsWith("/verify")) {
    document.title = "NEX · 入群验证";
    return import("./Turnstile.vue");
  }
  document.title = path.endsWith("/manage") ? "NEX · 群组与频道" : path.endsWith("/revive") ? "NEX · 验证复活" : "NEX · 平台管理后台";
  if (path.endsWith("/revive")) return import("./Revival.vue");
  if (path.endsWith("/manage")) return import("./App.vue");
  return import("./Platform.vue");
}
start().then(({ default: App }) => {
  createApp(App).mount("#app");
  if (isMini) signalReady();
});
