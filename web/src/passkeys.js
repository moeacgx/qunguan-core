function decode(value) {
  const text = value.replace(/-/g, "+").replace(/_/g, "/");
  return Uint8Array.from(atob(text), c => c.charCodeAt(0));
}
function encode(buffer) {
  if (!buffer) return null;
  const bytes = new Uint8Array(buffer);
  return btoa(Array.from(bytes, n => String.fromCharCode(n)).join(""))
    .replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}
export const supportsKeys = !!window.PublicKeyCredential && !!navigator.credentials && window.isSecureContext;

export async function verifyDevice(api, request, register) {
  if (!supportsKeys) throw new Error("请使用支持通行密钥的浏览器并打开安全站点。");
  const options = request.options.publicKey;
  options.challenge = decode(options.challenge);
  if (register) options.user.id = decode(options.user.id);
  for (const key of ["excludeCredentials", "allowCredentials"]) {
    for (const item of options[key] || []) item.id = decode(item.id);
  }
  let credential;
  try {
    credential = register ? await navigator.credentials.create({ publicKey: options })
                          : await navigator.credentials.get({ publicKey: options });
  } catch (error) {
    if (error.name === "InvalidStateError") throw new Error("这台设备已绑定，请换用其他设备。");
    if (error.name === "SecurityError") throw new Error("请使用注册通行密钥时的后台域名。");
    throw new Error("设备验证已取消或超时，请重试。");
  }
  if (!credential) throw new Error("设备未返回验证结果。");
  const result = credential.response;
  const response = { clientDataJSON: encode(result.clientDataJSON) };
  if (register) {
    response.attestationObject = encode(result.attestationObject);
    response.transports = result.getTransports?.() || [];
  } else {
    response.authenticatorData = encode(result.authenticatorData);
    response.signature = encode(result.signature);
    response.userHandle = encode(result.userHandle);
  }
  const path = register ? "/api/owner/register/" : "/api/auth/passkey/finish/";
  return api(path + encodeURIComponent(request.id), {
    method: "POST",
    body: JSON.stringify({ id: credential.id, type: credential.type, rawId: encode(credential.rawId), response,
      clientExtensionResults: credential.getClientExtensionResults() }),
  });
}
