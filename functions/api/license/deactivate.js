// Cloudflare Pages Function: POST /api/license/deactivate
// Proxies self-service device slot release to Creem so users can migrate Macs without support tickets.

const CORS_HEADERS = {
  "Access-Control-Allow-Origin": "*",
  "Access-Control-Allow-Methods": "POST, OPTIONS",
  "Access-Control-Allow-Headers": "Content-Type",
  "Content-Type": "application/json; charset=utf-8",
};

function jsonResp(status, obj) {
  return new Response(JSON.stringify(obj), { status, headers: CORS_HEADERS });
}

export async function onRequestOptions() {
  return new Response(null, { status: 204, headers: CORS_HEADERS });
}

export async function onRequestPost(context) {
  const { request, env } = context;
  const creemKey = String(env.CREEM_API_KEY || "").trim();
  if (!creemKey) {
    return jsonResp(503, { ok: false, error: "License gateway missing CREEM_API_KEY." });
  }

  let body;
  try {
    body = await request.json();
  } catch {
    return jsonResp(400, { ok: false, error: "Invalid JSON request body." });
  }

  const licenseKey = String(body.license_key || body.key || "").trim();
  const instanceId = String(body.instance_id || "").trim();
  if (!licenseKey || !instanceId) {
    return jsonResp(400, { ok: false, error: "Both license_key and instance_id are required." });
  }

  const creemBase = String(
    env.CREEM_API_BASE ||
      (creemKey.startsWith("creem_test_") ? "https://test-api.creem.io" : "https://api.creem.io")
  ).replace(/\/+$/, "");

  try {
    const resp = await fetch(`${creemBase}/v1/licenses/deactivate`, {
      method: "POST",
      headers: {
        "x-api-key": creemKey,
        "Content-Type": "application/json",
        "Accept": "application/json",
      },
      body: JSON.stringify({
        key: licenseKey,
        instance_id: instanceId,
      }),
    });
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok && resp.status !== 404) {
      return jsonResp(400, {
        ok: false,
        error: String(data.message || data.error || `Deactivation failed (HTTP ${resp.status})`),
      });
    }
    return jsonResp(200, { ok: true, released: true });
  } catch {
    return jsonResp(502, { ok: false, error: "Upstream Creem license service unreachable." });
  }
}
