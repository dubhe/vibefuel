// Cloudflare Pages Function: POST /api/waitlist
// Captures Early-Bird Pro reservations via optional Cloudflare KV (VIBEFUEL_WAITLIST_KV)
// and/or Webhook (WAITLIST_WEBHOOK_URL: Formspree, Slack, Discord, Feishu, Telegram).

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
  let body;
  try {
    body = await request.json();
  } catch {
    return jsonResp(400, { ok: false, error: "Invalid JSON body." });
  }

  const email = String(body.email || "").trim().toLowerCase();
  const plan = String(body.plan || "pro_solo").trim();
  const stack = String(body.stack || "").trim().slice(0, 160);
  const lang = String(body.lang || "en").trim();

  if (!email || !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email)) {
    return jsonResp(400, { ok: false, error: "Please enter a valid email address." });
  }

  const record = {
    email,
    plan,
    stack,
    lang,
    created_at: new Date().toISOString(),
  };

  let persisted = false;

  if (env.VIBEFUEL_WAITLIST_KV && typeof env.VIBEFUEL_WAITLIST_KV.put === "function") {
    try {
      await env.VIBEFUEL_WAITLIST_KV.put(`lead:${email}`, JSON.stringify(record));
      persisted = true;
    } catch {}
  }

  const webhook = String(env.WAITLIST_WEBHOOK_URL || "").trim();
  if (webhook) {
    try {
      const res = await fetch(webhook, {
        method: "POST",
        headers: { "Content-Type": "application/json", "Accept": "application/json" },
        body: JSON.stringify({
          ...record,
          text: `[VibeFuel Early Bird] ${email} reserved ${plan} (stack: ${stack || "n/a"})`,
        }),
      });
      if (res.ok) persisted = true;
    } catch {}
  }

  return jsonResp(200, {
    ok: true,
    persisted,
    plan,
  });
}
