<script setup>
import { computed, onMounted, ref } from "vue";
import { supportsKeys, verifyDevice } from "./passkeys.js";
const props = defineProps({api: {type:Function, required:true}});
const emit = defineEmits(["busy", "changed"]);
const info=ref(null), operation=ref(""), target=ref(""), label=ref("");
const pass=ref(""), code=ref(""), setup=ref(null), codes=ref([]);
const error=ref(""), note=ref(""), busy=ref(false);
const localURL=location.hostname==="127.0.0.1" ? `${location.protocol}//localhost:${location.port}/#security` : "";
const titles={"totp-begin":"绑定身份验证器","totp-confirm":"确认动态码","totp-off":"关闭身份验证器","codes":"更新一次性恢复码","key-begin":"添加通行密钥","key-remove":"移除通行密钥","logout-others":"退出其他设备"};
const title=computed(()=>titles[operation.value]);
const methods={totp:"密码和验证器",passkey:"通行密钥",recovery:"密码和恢复码"};
async function load() {
  error.value = "";
  try {info.value=await props.api("/api/owner/security");}
  catch(e){error.value=e.message;}
}
function begin(action="",id=""){
  operation.value=action;target.value=id;setup.value=null;
  codes.value=[];pass.value=code.value=label.value=error.value=note.value="";
  emit("busy",Boolean(action));
}
async function save(){
  if(busy.value)return;
  busy.value=true;error.value="";
  try {
    const data=await props.api("/api/owner/security",{method:"POST",body:JSON.stringify({action:operation.value,id:target.value,pass:pass.value,code:code.value.trim(),label:label.value.trim()})});
    if(operation.value==="totp-begin"){
      operation.value="totp-confirm";setup.value=data;target.value=data.id;code.value="";return;
    }
    if(operation.value==="key-begin")await verifyDevice(props.api,data,true);
    const completed=title.value;
    begin();
    codes.value=data.codes || [];
    emit("busy",codes.value.length>0);
    note.value=completed+"已完成。其他设备需要重新登录。";
    await load();emit("changed");
  } catch(e){
    if(operation.value==="totp-confirm")begin("totp-begin");
    error.value=e.message;code.value="";
  } finally {busy.value=false; if(operation.value!=="totp-confirm")pass.value="";}
}
onMounted(load);
</script>
<template>
  <div class="nx-scope">
    <p v-if="error" class="nx-error" role="alert">{{error}}</p>
    <p v-if="note" class="nx-note" role="status">{{note}}</p>
    <section v-if="codes.length" class="nx-panel nx-narrow">
      <h2>保存一次性恢复码</h2><p>每枚可使用一次。请单独保存，离开此页后无法再次查看。</p>
      <div class="nx-codes"><code v-for="item in codes" :key="item">{{item}}</code></div>
      <button class="nx-primary" @click="begin()">已保存，返回账号安全</button>
    </section>
    <form v-else-if="operation" class="nx-panel nx-narrow" @submit.prevent="save">
      <h2>{{title}}</h2>
      <template v-if="setup">
        <p>请用身份验证器扫描二维码，输入刚生成的动态码。</p>
        <img class="nx-qr" :src="setup.image" alt="验证器绑定二维码" />
        <details><summary>手动输入密钥</summary><code>{{setup.secret}}</code></details>
      </template>
      <template v-else>
        <p v-if="operation==='totp-off'">关闭后，现有恢复码一并失效。</p>
        <p v-else-if="operation==='codes'">生成新码后，旧恢复码立即失效。</p>
        <p v-else>请重新验证平台所有者身份。</p>
        <label v-if="operation==='key-begin'">设备名称<input v-model.trim="label" required maxlength="40" placeholder="例如，工作电脑" /></label>
        <label>所有者密码<input required v-model="pass" type="password" autocomplete="current-password" /></label>
      </template>
      <label v-if="setup || info?.totp">{{setup?'6 位动态码':'动态码或恢复码'}}<input v-model.trim="code" required :maxlength="setup?6:19" autocomplete="one-time-code" :inputmode="setup?'numeric':'text'" /></label>
      <div class="nx-actions"><button class="nx-ghost" type="button" :disabled="busy" @click="begin()">取消</button><button class="nx-primary" :disabled="busy">{{busy?'正在验证…':'确认继续'}}</button></div>
    </form>
    <template v-else-if="info">
      <section class="nx-panel"><h2>登录保护</h2>
        <div class="nx-line"><div><strong>身份验证器 · TOTP</strong><small>{{info.totp?'密码登录需要 6 位动态码':'绑定后开启两步验证'}}</small></div><button class="nx-ghost" @click="begin(info.totp?'totp-off':'totp-begin')">{{info.totp?'关闭':'绑定'}}</button></div>
        <div class="nx-line" v-if="info.totp"><div><strong>一次性恢复码</strong><small>剩余 {{info.remaining}} 枚</small></div><button class="nx-ghost" @click="begin('codes')">重新生成</button></div>
      </section>
      <section class="nx-panel"><div class="nx-line"><div><h2>通行密钥</h2><small>使用设备锁、面容或指纹登录</small></div>
        <a v-if="localURL" :href="localURL" class="nx-ghost">在 localhost 添加</a>
        <button v-else class="nx-ghost" :disabled="!supportsKeys" @click="begin('key-begin')">＋ 添加</button></div>
        <p v-if="!supportsKeys && !localURL">请在支持通行密钥的安全浏览器中打开。</p>
        <div class="nx-line" v-for="key in info.keys" :key="key.id"><div><strong>{{key.label}}</strong><small>{{new Date(key.created).toLocaleDateString('zh-CN')}} 添加</small></div><button class="nx-link" @click="begin('key-remove',key.id)">移除</button></div>
      </section>
      <section class="nx-panel"><div class="nx-line"><h2>登录会话</h2><button class="nx-link" v-if="info.devices?.length>1" @click="begin('logout-others')">退出其他设备</button></div>
        <div v-for="(item,index) in info.devices" :key="index" class="nx-line"><div><strong>{{methods[item.method] || '所有者密码'}}</strong><small>{{new Date(item.expires).toLocaleString('zh-CN')}} 到期</small></div><span v-if="item.current" class="nx-pill">本机</span></div>
      </section>
    </template>
    <button v-else-if="error" class="nx-ghost" @click="load">重试</button>
  </div>
</template>
