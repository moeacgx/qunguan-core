import { createApp } from "vue";

const revival = window.location.pathname.replace(/\/$/, "").endsWith("/revive");
const page = revival ? import("./Revival.vue") : import("./App.vue");
page.then(({ default: App }) => createApp(App).mount("#app"));
