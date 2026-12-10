// Cloudflare Pages Function: POST /api/license/activate
// Zero npm dependencies — uses native WebCrypto Ed25519 to sign offline leases
// after verifying device slot activation against Creem (Merchant of Record).

const CORS_HEADERS = {
  "Access-Control-Allow-Origin": "*",
  "Access-Control-Allow-Methods": "POST, OPTIONS",
  "Access-Control-Allow-Headers": "Content-Type",
  "Content-Type": "application/json; charset=utf-8",
};

// RFC 8410 Section 7 static ASN.1 PKCS#8 DER prefix for a 32-byte Ed25519 private seed
const ED25519_PKCS8_PREFIX = new Uint8Array([
  0x30, 0x2e, 0x02, 0x01, 0x00, 0x30, 0x05, 0x06,
  0x03, 0x2b, 0x65, 0x70, 0x04, 0x22, 0x04, 0x20,
]);

function jsonResp(status, obj) {
  return new Response(JSON.stringify(obj), { status, headers: CORS_HEADERS });
}

function hexToBytes(hex) {
  const clean = String(hex || "").trim().replace(/^0x/i, "");
  if (clean.length < 64 || clean.length % 2 !== 0 || !/^[0-9a-fA-F]+$/.test(clean)) {
    throw new Error("ED25519_PRIVATE_KEY_HEX must be a 64-char (32-byte seed) or 128-char hex string");
  }
  const out = new Uint8Array(clean.length / 2);
  for (let i = 0; i < out.length; i++) {
    out[i] = parseInt(clean.slice(i * 2, i * 2 + 2), 16);
  }
  return out;
}

function toBase64UrlNoPad(bytes) {
  let bin = "";
  for (let i = 0; i < bytes.length; i++) {
    bin += String.fromCharCode(bytes[i]);
  }
  return btoa(bin).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/g, "");
}

function maskLicenseKey(k) {
  const s = String(k || "").trim();
  if (s.length <= 10) return "PRO••••KEY";
  return s.slice(0, 6) + "••••" + s.slice(-4);
}

async function signOfflineLease(leaseObj, privKeyHex) {
  const rawKeyBytes = hexToBytes(privKeyHex);
  const seed32 = rawKeyBytes.slice(0, 32);
  const pkcs8 = new Uint8Array(ED25519_PKCS8_PREFIX.length + 32);
  pkcs8.set(ED25519_PKCS8_PREFIX, 0);
  pkcs8.set(seed32, ED25519_PKCS8_PREFIX.length);

  const signingKey = await crypto.subtle.importKey(
    "pkcs8",
    pkcs8.buffer,
    { name: "Ed25519" },
    false,
    ["sign"]
  );

  const enc = new TextEncoder();
  const payloadBytes = enc.encode(JSON.stringify(leaseObj));
  const payloadB64 = toBase64UrlNoPad(payloadBytes);
  const signingInput = "VF1." + payloadB64;
  const sigBuf = await crypto.subtle.sign("Ed25519", signingKey, enc.encode(signingInput));
  const sigB64 = toBase64UrlNoPad(new Uint8Array(sigBuf));
  return `${signingInput}.${sigB64}`;
}

export async function onRequestOptions() {
  return new Response(null, { status: 204, headers: CORS_HEADERS });
}

export async function onRequestPost(context) {
  const { request, env } = context;
  const creemKey = String(env.CREEM_API_KEY || "").trim();
  const privHex = String(env.ED25519_PRIVATE_KEY_HEX || "").trim();

  if (!creemKey || !privHex) {
    return jsonResp(503, {
      ok: false,
      error: "License gateway is not configured yet (missing CREEM_API_KEY or ED25519_PRIVATE_KEY_HEX).",
    });
  }

  let body;
  try {
    body = await request.json();
  } catch {
    return jsonResp(400, { ok: false, error: "Invalid JSON request body." });
  }

  const licenseKey = String(body.license_key || body.key || "").trim();
  const deviceId = String(body.device_id || "").trim();
  const instanceName = String(body.instance_name || deviceId || "vibefuel-mac").trim().slice(0, 80);

  if (!licenseKey || licenseKey.length < 8) {
    return jsonResp(400, { ok: false, error: "Missing or invalid license_key." });
  }
  if (!/^vfdev_[0-9a-f]{12,32}$/i.test(deviceId)) {
    return jsonResp(400, { ok: false, error: "Invalid anonymized device_id (expected vfdev_<hex>)." });
  }

  const creemBase = String(
    env.CREEM_API_BASE ||
      (creemKey.startsWith("creem_test_") ? "https://test-api.creem.io" : "https://api.creem.io")
  ).replace(/\/+$/, "");

  let creemResp;
  let creemData = {};
  try {
    creemResp = await fetch(`${creemBase}/v1/licenses/activate`, {
      method: "POST",
      headers: {
        "x-api-key": creemKey,
        "Content-Type": "application/json",
        "Accept": "application/json",
      },
      body: JSON.stringify({
        key: licenseKey,
        instance_name: `${instanceName} (${deviceId})`,
      }),
    });
    creemData = await creemResp.json().catch(() => ({}));
  } catch (err) {
    return jsonResp(502, { ok: false, error: "Upstream Creem license service unreachable." });
  }

  if (!creemResp.ok) {
    const upstreamMsg =
      creemData.message ||
      creemData.error ||
      `Creem rejected license activation (HTTP ${creemResp.status}).`;
    return jsonResp(400, { ok: false, error: String(upstreamMsg) });
  }

  const status = String(creemData.status || "active").toLowerCase();
  if (status === "disabled" || status === "revoked" || status === "expired") {
    return jsonResp(403, { ok: false, error: `License status is ${status}.` });
  }

  const instanceId = String(
    (creemData.instance && creemData.instance.id) ||
      creemData.instance_id ||
      creemData.id ||
      deviceId
  );
  const productId = String(
    creemData.product_id || (creemData.product && creemData.product.id) || ""
  );
  const activationLimit = Number(
    creemData.activation_limit || creemData.limit || 0
  );

  const multihostIds = new Set(
    String(env.CREEM_MULTIHOST_PRODUCT_IDS || "")
      .split(",")
      .map((s) => s.trim())
      .filter(Boolean)
  );
  const isMultiHost =
    (productId && multihostIds.has(productId)) || activationLimit >= 6;
  const tier = isMultiHost ? "pro_multihost" : "pro_solo";
  const maxDevices = activationLimit > 0 ? activationLimit : isMultiHost ? 6 : 3;

  let expiresAt = 0;
  if (creemData.expires_at) {
    const parsedTs = Date.parse(creemData.expires_at);
    if (!Number.isNaN(parsedTs) && parsedTs > 0) {
      expiresAt = Math.floor(parsedTs / 1000);
    }
  }

  const leasePayload = {
    v: 1,
    tier,
    device_id: deviceId,
    instance_id: instanceId,
    key_hint: maskLicenseKey(licenseKey),
    max_devices: maxDevices,
    issued_at: Math.floor(Date.now() / 1000),
    expires_at: expiresAt,
  };

  try {
    const leaseToken = await signOfflineLease(leasePayload, privHex);
    return jsonResp(200, {
      ok: true,
      tier,
      max_devices: maxDevices,
      instance_id: instanceId,
      lease_token: leaseToken,
    });
  } catch (err) {
    return jsonResp(500, { ok: false, error: "Failed to sign Ed25519 offline lease." });
  }
}
