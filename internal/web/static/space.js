// The sky is the app's world. Every skill in the graph is a star; the camera
// flies between them as the learner moves through the app, so each page is a
// place in the same space rather than a new screen. Plain canvas, no library.
// The same data is in the page as a list, so nothing is lost without it.
const world = document.querySelector(".sky");
if (world) sky(world);

function sky(fig) {
  const canvas = fig.querySelector("canvas");
  const ctx = canvas.getContext("2d");
  const still = matchMedia("(prefers-reduced-motion: reduce)").matches;
  const stars = [...fig.querySelectorAll(".stars li")].map((li) => ({
    id: li.dataset.id, parent: li.dataset.parent, state: li.dataset.state, base: li.dataset.state,
    step: +li.dataset.step, progress: +li.dataset.progress / 100, name: li.textContent.trim(),
  }));
  const byId = new Map(stars.map((s) => [s.id, s]));
  layout(stars, byId);
  const route = stars.filter((s) => s.step).sort((a, b) => a.step - b.step);
  const next = stars.find((s) => s.state === "next");
  const dust = Array.from({ length: 380 }, (_, i) => { // far, unnamed stars for depth
    const a = i * 2.39996, y = 1 - (2 * (i + 0.5)) / 380, r = Math.sqrt(1 - y * y), d = 2.2 + ((i * 7919) % 100) / 45;
    return { p: [Math.cos(a) * r * d, y * d, Math.sin(a) * r * d], size: 0.6 + ((i * 31) % 10) / 9 };
  });

  // Colours come from the page's tokens; glows are drawn once and reused.
  const probe = fig.appendChild(document.createElement("i"));
  const ink = {}, glow = {};
  for (const name of ["muted", "good", "accent", "ink", "bad"]) {
    probe.style.color = `var(--${name})`;
    ink[name] = getComputedStyle(probe).color;
    const c = glow[name] = document.createElement("canvas"); c.width = c.height = 64;
    const g = c.getContext("2d"), grad = g.createRadialGradient(32, 32, 0, 32, 32, 32);
    grad.addColorStop(0, ink[name]); grad.addColorStop(1, "transparent");
    g.fillStyle = grad; g.globalAlpha = 0.9; g.fillRect(0, 0, 64, 64);
  }
  const haze = document.createElement("canvas"); haze.width = haze.height = 160; // soft clouds, scaled up
  {
    const g = haze.getContext("2d");
    for (const [x, y, r, colour, a] of [[40, 50, 70, "accent", 0.5], [120, 40, 60, "good", 0.22], [100, 120, 80, "accent", 0.35], [30, 130, 50, "bad", 0.14]]) {
      const grad = g.createRadialGradient(x, y, 0, x, y, r);
      grad.addColorStop(0, ink[colour]); grad.addColorStop(1, "transparent");
      g.globalAlpha = a; g.fillStyle = grad; g.fillRect(0, 0, 160, 160);
    }
  }

  // ---- camera ---------------------------------------------------------------
  // A pose is where the camera looks (a point in space), from which side, how
  // close, and where on screen that point sits. Each page has its own pose.
  const view = fig.dataset.view;
  const centre = (list) => list.length ? [0, 1, 2].map((i) => list.reduce((sum, s) => sum + s.p[i], 0) / list.length) : null;
  const facing = (p) => ({ yaw: Math.atan2(p[0], -p[2]), pitch: Math.atan2(-p[1], Math.hypot(p[0], p[2])) * 0.55 + 0.18 });
  const wide = () => innerWidth > 900;
  function pose(at, zoom, sway) {
    const dir = at || centre(route) || centre(stars.filter((s) => s.state)) || [0.4, 0.2, -1];
    return { ...facing(dir), zoom, sway, f: at || [0, 0, 0], ax: wide() ? 0.72 : 0.5, ay: wide() ? 0.5 : 0.24 };
  }
  const rest = () => view === "dashboard" && next ? pose(next.p, 1.7, 0.14)
    : view === "home" || view === "start" ? pose(null, 1.1, 0.4)
    : view === "path" || view === "gaps" ? pose(null, 1.25, 0.22)
    : pose(null, 0.95, 0.35);
  let want = rest(), cam;
  try { cam = JSON.parse(sessionStorage.getItem("sky")); } catch {}
  cam = cam && cam.f ? cam : { ...want, zoom: want.zoom * 0.55, yaw: want.yaw - 0.9 }; // first visit: arrive from afar
  let dragYaw = 0, dragPitch = 0;
  addEventListener("pagehide", () => { try { sessionStorage.setItem("sky", JSON.stringify({ ...cam, yaw: cam.yaw + dragYaw, pitch: cam.pitch + dragPitch })); } catch {} });

  let w = 0, h = 0, hover = null, drag = null, preview = [], clock = 0, last = performance.now();
  new ResizeObserver(() => {
    const dpr = Math.min(devicePixelRatio || 1, 2);
    w = canvas.clientWidth; h = canvas.clientHeight;
    canvas.width = w * dpr; canvas.height = h * dpr;
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    want = { ...want, ax: rest().ax, ay: rest().ay };
    draw(performance.now());
  }).observe(canvas);

  let yaw = 0, pitch = 0;
  function project(s, depth = 1) {
    const x = s.p[0] - cam.f[0] * depth, y = s.p[1] - cam.f[1] * depth, z = s.p[2] - cam.f[2] * depth;
    const cy = Math.cos(yaw), sy = Math.sin(yaw), cp = Math.cos(pitch), sp = Math.sin(pitch);
    const x1 = x * cy + z * sy, z1 = z * cy - x * sy;
    const y1 = y * cp - z1 * sp, z2 = z1 * cp + y * sp;
    const k = 3.4 / Math.max(3.4 + z2, 0.4), R = Math.min(w, h) * 0.4 * cam.zoom;
    s.x = w * cam.ax + x1 * R * k; s.y = h * cam.ay + y1 * R * k; s.k = k * Math.sqrt(cam.zoom); s.z = z2;
    s.near = Math.min(Math.max((1.5 - z2) / 3, 0), 1);
  }

  function draw(now) {
    if (!w) return;
    yaw = cam.yaw + dragYaw + cam.sway * Math.sin(clock * 0.0002);
    pitch = cam.pitch + dragPitch + 0.04 * Math.sin(clock * 0.00013);
    ctx.globalCompositeOperation = "source-over";
    ctx.clearRect(0, 0, w, h);
    ctx.globalAlpha = 0.5; // the haze drifts against the turn, which reads as distance
    const drift = ((yaw * 90) % w + w) % w;
    ctx.drawImage(haze, -drift, -h * 0.2, w * 2, h * 1.4);
    ctx.drawImage(haze, w * 2 - drift, -h * 0.2, w * 2, h * 1.4);

    ctx.fillStyle = ink.ink;
    for (const d of dust) {
      project(d, 0.35);
      if (d.z < -3) continue;
      ctx.globalAlpha = 0.12 + 0.3 * d.near;
      ctx.fillRect(d.x, d.y, d.size, d.size);
    }
    stars.forEach((s) => project(s));

    ctx.lineWidth = 1; ctx.strokeStyle = ink.muted;
    for (const s of stars) { // the graph's own parent links
      const p = byId.get(s.parent);
      if (!p) continue;
      ctx.globalAlpha = 0.05 + 0.15 * Math.min(s.near, p.near);
      line(p, s);
    }
    const mine = stars.filter((s) => s.state === "have" || s.state === "done");
    ctx.strokeStyle = ink.good; // what the learner has, joined up as their own constellation
    for (const s of mine) {
      let best = null, bestD = 1.1;
      for (const o of mine) {
        const d = Math.hypot(s.p[0] - o.p[0], s.p[1] - o.p[1], s.p[2] - o.p[2]);
        if (o !== s && d < bestD) { best = o; bestD = d; }
      }
      if (best) { ctx.globalAlpha = 0.12 + 0.25 * Math.min(s.near, best.near); line(s, best); }
    }

    trail(route, now, false);
    if (preview.length) trail(preview, now, true);
    if (route.length > 1 && !still) { // a light travelling the route
      const u = (now * 0.00009 * (4 / route.length)) % 1 * (route.length - 1);
      const a = route[Math.floor(u)], b = route[Math.floor(u) + 1], f = u % 1;
      ctx.globalAlpha = 0.95; ctx.fillStyle = ink.ink;
      dot(a.x + (b.x - a.x) * f, a.y + (b.y - a.y) * f, 2.6);
    }

    for (const s of [...stars].sort((a, b) => b.z - a.z)) {
      if (s.z < -3) continue;
      const lit = s.state !== "", tease = preview.includes(s);
      const colour = s.state === "have" || s.state === "done" ? "good" : lit || tease ? "accent" : "muted";
      const r = (s.state === "next" ? 6.5 : lit || tease ? 4.2 : 1.7) * s.k * (s === hover ? 1.5 : 1);
      ctx.fillStyle = ctx.strokeStyle = ink[colour];
      if (lit || tease) { // additive glow: overlapping stars brighten each other
        ctx.globalCompositeOperation = "lighter";
        ctx.globalAlpha = 0.25 + 0.5 * s.near;
        ctx.drawImage(glow[colour], s.x - r * 5, s.y - r * 5, r * 10, r * 10);
        ctx.globalCompositeOperation = "source-over";
      }
      ctx.globalAlpha = lit || tease ? 0.55 + 0.45 * s.near : 0.2 + 0.5 * s.near;
      dot(s.x, s.y, r);
      if (s.progress > 0 && s.state !== "done") { // how much of this step is already behind you
        ctx.globalAlpha = 0.9; ctx.lineWidth = 2.5; ctx.strokeStyle = ink.good;
        ctx.beginPath(); ctx.arc(s.x, s.y, r + 5, -Math.PI / 2, -Math.PI / 2 + Math.PI * 2 * Math.min(s.progress, 1)); ctx.stroke();
        ctx.strokeStyle = ink[colour];
      }
      if (s.state === "next") { // the next step breathes
        const beat = still ? 0.5 : (now * 0.0006) % 1;
        ctx.globalAlpha = (1 - beat) * 0.7; ctx.lineWidth = 1.5;
        ring(s.x, s.y, r + 6 + beat * 18);
      }
      for (const [since, span, reach, tone] of [[s.born, 900, 34, colour], [s.ping, 1200, 46, s.bad ? "bad" : "ink"], [s.burst, 1800, 150, "good"]]) {
        const f = (now - since) / span;
        if (!since || f <= 0 || f >= 1) continue;
        ctx.strokeStyle = ink[tone]; ctx.lineWidth = 2;
        ctx.globalAlpha = 1 - f; ring(s.x, s.y, r + f * reach * (reach > 100 ? 0.45 : 1));
        if (reach > 100) for (let i = 0; i < 18; i++) { // a finished step throws light: sparks flying outward
          const a = i * 0.349 + s.step, r0 = r + f * reach * (0.6 + 0.1 * (i % 3)), r1 = r + f * reach;
          ctx.beginPath(); ctx.moveTo(s.x + Math.cos(a) * r0, s.y + Math.sin(a) * r0); ctx.lineTo(s.x + Math.cos(a) * r1, s.y + Math.sin(a) * r1); ctx.stroke();
        }
      }
      const named = s.step || tease ? true : lit ? s.near > 0.3 : cam.zoom > 1.6 && s.near > 0.62; // up close, neighbours get names too
      if (named || s === hover || s.state === "next") {
        ctx.globalAlpha = s === hover || s.state === "next" ? 1 : lit || tease ? 0.4 + 0.6 * s.near : 0.4;
        ctx.fillStyle = ink.ink;
        ctx.font = `${s.state === "next" || s === hover ? 600 : 500} ${s.state === "next" ? 15 : lit || tease ? 12.5 : 11}px ui-sans-serif, system-ui, sans-serif`;
        ctx.fillText(s.name, s.x + r + 7, s.y + 4);
      }
    }
    ctx.globalAlpha = 1;
  }
  function trail(list, now, ghost) { // a route through stars, in order
    for (let i = 1; i < list.length; i++) {
      const a = list[i - 1], b = list[i], walked = a.state === "done" && !ghost;
      ctx.globalAlpha = (ghost ? 0.5 : 0.35) + 0.5 * Math.min(a.near, b.near);
      ctx.strokeStyle = walked ? ink.good : ghost ? ink.ink : ink.accent;
      ctx.lineWidth = ghost ? 1.3 : 1.8;
      ctx.setLineDash(walked ? [] : [5, 7]);
      ctx.lineDashOffset = still ? 0 : -now * 0.02;
      line(a, b);
    }
    ctx.setLineDash([]);
  }
  const line = (a, b) => { ctx.beginPath(); ctx.moveTo(a.x, a.y); ctx.lineTo(b.x, b.y); ctx.stroke(); };
  const dot = (x, y, r) => { ctx.beginPath(); ctx.arc(x, y, r, 0, 7); ctx.fill(); };
  const ring = (x, y, r) => { ctx.beginPath(); ctx.arc(x, y, r, 0, 7); ctx.stroke(); };

  // ---- time -----------------------------------------------------------------
  let running = false;
  function frame(now) {
    running = !document.hidden;
    if (!running) return;
    if (!hover && !drag) clock += now - last; // hold still under the pointer so a star can be clicked
    last = now;
    const ease = still ? 1 : 0.05; // the flight: every pose change is travelled, not cut
    let turn = (want.yaw - cam.yaw) % (Math.PI * 2);
    if (turn > Math.PI) turn -= Math.PI * 2; else if (turn < -Math.PI) turn += Math.PI * 2;
    cam.yaw += turn * ease;
    for (const k of ["pitch", "zoom", "sway", "ax", "ay"]) cam[k] += (want[k] - cam[k]) * ease;
    cam.f = cam.f.map((v, i) => v + (want.f[i] - v) * ease);
    draw(now);
    if (still) running = false; else requestAnimationFrame(frame);
  }
  const wake = () => { if (!running) requestAnimationFrame(frame); };
  document.addEventListener("visibilitychange", wake);
  wake();

  // ---- what the rest of the page can ask of the sky ---------------------------
  const pick = (ids) => (ids || []).map((id) => byId.get(String(id))).filter(Boolean);
  const go = (to) => { want = to; dragYaw = dragPitch = 0; wake(); };
  fig.addEventListener("focus-star", (e) => { // fly to one star, or back to the page's own view
    const s = byId.get(String(e.detail));
    go(s ? pose(s.p, 2.3, 0.1) : rest());
  });
  fig.addEventListener("preview", (e) => { // show a route that is not taken yet
    preview = pick(e.detail);
    const c = centre(preview);
    go(c ? { ...pose(null, 1.35, 0.15), ...facing(c) } : rest());
  });
  fig.addEventListener("light", (e) => { // stars found while the learner is still typing
    const ids = new Set(e.detail.map(String));
    for (const s of stars) {
      const state = ids.has(s.id) && !s.base ? "have" : s.base;
      if (state === s.state) continue;
      s.state = state;
      if (state === "have") { s.born = performance.now(); go({ ...pose(null, 1.25, 0.2), ...facing(s.p) }); }
    }
    wake();
  });
  fig.addEventListener("ping", (e) => { // something looked at these stars
    for (const s of pick(e.detail.ids)) { s.ping = performance.now(); s.bad = e.detail.bad; }
    wake();
  });
  fig.addEventListener("burst", (e) => {
    const s = byId.get(String(e.detail));
    if (s) { s.burst = performance.now(); wake(); }
  });

  // ---- pointer --------------------------------------------------------------
  const card = document.querySelector(".peek");
  canvas.addEventListener("pointerdown", (e) => {
    drag = { x: e.clientX, y: e.clientY, moved: 0 };
    try { canvas.setPointerCapture(e.pointerId); } catch {}
  });
  canvas.addEventListener("pointermove", (e) => {
    if (drag) {
      const dx = e.clientX - drag.x, dy = e.clientY - drag.y;
      dragYaw += dx * 0.005; dragPitch = Math.min(Math.max(dragPitch + dy * 0.005, -1.1), 1.1);
      drag = { x: e.clientX, y: e.clientY, moved: drag.moved + Math.abs(dx) + Math.abs(dy) };
    } else {
      let best = null, bestD = 18;
      for (const s of stars) {
        const d = Math.hypot(s.x - e.clientX, s.y - e.clientY) - (s.state ? 6 : 0); // lit stars are easier to catch
        if (d < bestD) { best = s; bestD = d; }
      }
      hover = best;
      canvas.style.cursor = best && fig.dataset.peek ? "pointer" : "grab";
    }
    wake();
  });
  canvas.addEventListener("pointerup", async () => { // a click on a star asks what that skill would take
    const clicked = drag && drag.moved < 5, picked = clicked ? hover : null;
    drag = null;
    if (!card || !fig.dataset.peek || !clicked) return;
    card.hidden = true;
    if (!picked) return;
    go(pose(picked.p, 2.3, 0.1));
    const res = await fetch(`${fig.dataset.peek}?skill=${picked.id}`);
    if (!res.ok) return;
    card.innerHTML = await res.text(); // our own server-rendered, escaped fragment
    card.hidden = false;
  });
  canvas.addEventListener("pointerleave", () => { hover = null; });
}

// Roots are spread evenly on a sphere; children sit in a ring just outside
// their parent, so each family of skills reads as a cluster.
function layout(stars, byId) {
  const roots = stars.filter((s) => !byId.has(s.parent));
  roots.forEach((s, i) => {
    const y = 1 - (2 * (i + 0.5)) / roots.length, r = Math.sqrt(1 - y * y), a = i * 2.39996; // golden angle
    s.p = [Math.cos(a) * r, y, Math.sin(a) * r]; s.depth = 0;
  });
  const kids = new Map();
  for (const s of stars) if (byId.has(s.parent)) kids.set(s.parent, [...(kids.get(s.parent) || []), s]);
  const queue = [...roots];
  for (let parent; (parent = queue.shift()); ) {
    const group = kids.get(parent.id) || [];
    const len = Math.hypot(...parent.p), n = parent.p.map((v) => v / len);
    let u = [n[1], -n[0], 0]; // any vector at right angles to n
    if (Math.hypot(...u) < 0.1) u = [0, n[2], -n[1]];
    const ul = Math.hypot(...u); u = u.map((v) => v / ul);
    const v = [n[1] * u[2] - n[2] * u[1], n[2] * u[0] - n[0] * u[2], n[0] * u[1] - n[1] * u[0]];
    const spread = parent.depth ? 0.13 : 0.26;
    group.forEach((s, i) => {
      const a = (i / group.length) * Math.PI * 2 + parent.depth;
      s.p = n.map((c, j) => c * (len + 0.2) + (u[j] * Math.cos(a) + v[j] * Math.sin(a)) * spread);
      s.depth = parent.depth + 1;
      queue.push(s);
    });
  }
}
