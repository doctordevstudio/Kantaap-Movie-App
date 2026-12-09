// Cloudflare Worker for your website domain (domain.com). It serves /privacy_policy, /terms_and_conditions,
// /about_me, /hire_me, /support and /dmca from your backend so you can edit them in the admin panel.
// Set two Worker variables: API_BASE = https://api.domain.com  and (secret) PAGES_KEY = <Settings > Public pages access > key>
const SLUGS = { privacy_policy: 1, terms_and_conditions: 1, about_me: 1, hire_me: 1, support: 1, dmca: 1 };

export default {
  async fetch(request, env, ctx) {
    const slug = new URL(request.url).pathname.replace(/^\/|\/$/g, '');
    if (!SLUGS[slug]) return fetch(request); // let Cloudflare Pages (your landing page) answer everything else
    const cache = caches.default;
    const hit = await cache.match(request);
    if (hit) return hit;
    const r = await fetch(`${env.API_BASE}/public/page/${slug}?format=html`, { headers: { 'X-Pages-Key': env.PAGES_KEY } });
    if (!r.ok) return new Response('Page not found', { status: 404 });
    const res = new Response(await r.text(), { headers: { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'public, max-age=300' } });
    ctx.waitUntil(cache.put(request, res.clone()));
    return res;
  },
};
