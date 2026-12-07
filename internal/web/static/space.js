// The skill space: every skill in the graph is a star in a slowly turning
// 3D cloud. Skills you have are lit, the learning path is a route through
// them. Plain canvas, no library. The same data is in the page as a list, so
// nothing is lost without JavaScript.
for (const fig of document.querySelectorAll(".space")) space(fig);

function space(fig) {
  const canvas = fig.querySelector("canvas");
  const ctx = canvas.getContext("2d");
  const still = matchMedia("(prefers-reduced-motion: reduce)").matches;
  const stars = [...fig.querySelectorAll(".stars li")].map((li) => ({
    id: li.dataset.id, parent: li.dataset.parent, state: li.dataset.state,
    step: +li.dataset.step, name: li.textContent.trim(), base: li.dataset.state,
  }));
  const byId = new Map(stars.map((s) => [s.id, s]));
  layout(stars, byId);
  const route = stars.filter((s) => s.step).sort((a, b) => a.step - b.step);
  const focus = stars.find((s) => s.state === "next");

  // Colours come from the page's own tokens, so both themes work.
  const probe = fig.appendChild(document.createElement("i"));
  let ink = {};
  const paint = () => {
    for (const name of ["muted", "good", "accent", "ink", "warn"]) {
      probe.style.color = `var(--${name})`;
      ink[name] = getComputedStyle(probe).color;
    }
  };
  paint();
  matchMedia("(prefers-color-scheme: dark)").addEventListener("change", () => { paint(); draw(performance.now()); });

  // Start with the next step facing the viewer, then sway around that view
  // so the route stays readable; dragging turns it freely.
  const facing = (s) => Math.atan2(s.p[0], -s.p[2]);
  let home = focus ? facing(focus) : 0.6, target = home;
  let w = 0, h = 0, yaw = home, turned = 0, pitch = 0.32, hover = null, drag = null;
  const celebrate = document.querySelector(".flash.ok") ? performance.now() : 0;
  const cx = +(fig.dataset.cx || 0.5);

  new ResizeObserver(() => {
    const dpr = Math.min(devicePixelRatio || 1, 2);
    w = canvas.clientWidth; h = canvas.clientHeight;
    canvas.width = w * dpr; canvas.height = h * dpr;
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    draw(performance.now());
  }).observe(canvas);

  function project(s) {
    const [x, y, z] = s.p;
    const cy = Math.cos(yaw), sy = Math.sin(yaw), cp = Math.cos(pitch), sp = Math.sin(pitch);
    const x1 = x * cy + z * sy, z1 = z * cy - x * sy;
    const y1 = y * cp - z1 * sp, z2 = z1 * cp + y * sp;
    const k = 3.2 / (3.2 + z2); // perspective: nearer is bigger
    const ry = Math.min(h * 0.38, w * 0.36), rx = Math.min(w * 0.42, ry * 2);
    s.x = w * cx + x1 * rx * k; s.y = h * 0.5 + y1 * ry * k; s.k = k; s.z = z2;
    s.near = Math.min(Math.max((1.3 - z2) / 2.6, 0), 1);
  }

  function draw(now) {
    if (!w) return;
    ctx.clearRect(0, 0, w, h);
    stars.forEach(project);

    ctx.lineWidth = 1; ctx.strokeStyle = ink.muted;
    for (const s of stars) { // the graph's own parent links
      const p = byId.get(s.parent);
      if (!p) continue;
      ctx.globalAlpha = 0.06 + 0.16 * Math.min(s.near, p.near);
      line(p, s);
    }

    for (let i = 1; i < route.length; i++) { // the learning path, in order
      const a = route[i - 1], b = route[i], walked = a.state === "done";
      ctx.globalAlpha = 0.35 + 0.5 * Math.min(a.near, b.near);
      ctx.strokeStyle = walked ? ink.good : ink.accent;
      ctx.lineWidth = 1.8;
      ctx.setLineDash(walked ? [] : [5, 7]);
      ctx.lineDashOffset = still ? 0 : -now * 0.02;
      line(a, b);
    }
    ctx.setLineDash([]);
    if (route.length > 1 && !still) { // a light travelling the route
      const u = (now * 0.00009 * (4 / route.length)) % 1 * (route.length - 1);
      const a = route[Math.floor(u)], b = route[Math.floor(u) + 1], f = u % 1;
      ctx.globalAlpha = 0.9; ctx.fillStyle = ink.ink;
      dot(a.x + (b.x - a.x) * f, a.y + (b.y - a.y) * f, 2.6);
    }

    for (const s of [...stars].sort((a, b) => b.z - a.z)) {
      const lit = s.state !== "";
      const colour = s.state === "have" || s.state === "done" ? ink.good : lit ? ink.accent : ink.muted;
      const r = (s.state === "next" ? 6 : lit ? 4 : 1.7) * s.k * (s === hover ? 1.5 : 1);
      ctx.fillStyle = ctx.strokeStyle = colour;
      if (lit) { ctx.globalAlpha = 0.16 * s.near + 0.04; dot(s.x, s.y, r * 2.8); } // glow
      ctx.globalAlpha = lit ? 0.45 + 0.55 * s.near : 0.2 + 0.5 * s.near;
      dot(s.x, s.y, r);
      if (s.state === "next") { // the next step breathes
        const beat = still ? 0.5 : (now * 0.0006) % 1;
        ctx.globalAlpha = (1 - beat) * 0.7; ctx.lineWidth = 1.5;
        ring(s.x, s.y, r + 4 + beat * 16);
      }
      if (s.born && now - s.born < 900) { // a star that was just lit
        const f = (now - s.born) / 900;
        ctx.globalAlpha = 1 - f; ctx.lineWidth = 2;
        ring(s.x, s.y, r + f * 34);
      }
      if ((lit && s.near > 0.35) || s === hover || s.state === "next") {
        ctx.globalAlpha = s === hover || s.state === "next" ? 1 : 0.35 + 0.65 * s.near;
        ctx.fillStyle = ink.ink;
        ctx.font = `${s === hover || s.state === "next" ? 600 : 500} ${s.state === "next" ? 14 : 12}px ui-sans-serif, system-ui, sans-serif`;
        ctx.fillText(s.name, s.x + r + 6, s.y + 4);
      }
    }

    const since = now - celebrate; // something just went right: ripple out from the next step
    if (celebrate && focus && since < 2400 && !still) {
      for (const lag of [0, 500, 1000]) {
        const f = (since - lag) / 1400;
        if (f <= 0 || f >= 1) continue;
        ctx.globalAlpha = (1 - f) * 0.8; ctx.strokeStyle = ink.good; ctx.lineWidth = 2;
        ring(focus.x, focus.y, 8 + f * Math.max(w, h) * 0.35);
      }
    }
    ctx.globalAlpha = 1;
  }
  const line = (a, b) => { ctx.beginPath(); ctx.moveTo(a.x, a.y); ctx.lineTo(b.x, b.y); ctx.stroke(); };
  const dot = (x, y, r) => { ctx.beginPath(); ctx.arc(x, y, r, 0, 7); ctx.fill(); };
  const ring = (x, y, r) => { ctx.beginPath(); ctx.arc(x, y, r, 0, 7); ctx.stroke(); };

  // Turn by itself while nobody is holding it; stop when off screen.
  let visible = false, running = false, sway = 0, last = performance.now();
  function frame(now) {
    running = visible && !document.hidden && !still;
    if (!running) return;
    home += (target - home) * 0.04; // glide towards whatever was lit last
    if (!hover && !drag) sway += now - last; // hold still under the pointer so a star can be clicked
    last = now;
    yaw = home + turned + 0.75 * Math.sin(sway * 0.00022);
    draw(now);
    requestAnimationFrame(frame);
  }
  const wake = () => { if (!running && !still) requestAnimationFrame(frame); };
  new IntersectionObserver(([e]) => { visible = e.isIntersecting; wake(); }).observe(canvas);
  document.addEventListener("visibilitychange", wake);

  const at = (e) => { const b = canvas.getBoundingClientRect(); return [e.clientX - b.left, e.clientY - b.top]; };
  canvas.addEventListener("pointerdown", (e) => {
    drag = { x: e.clientX, y: e.clientY, moved: 0 };
    canvas.setPointerCapture(e.pointerId);
  });
  canvas.addEventListener("pointermove", (e) => {
    if (drag) {
      const dx = e.clientX - drag.x, dy = e.clientY - drag.y;
      turned += dx * 0.006; yaw += dx * 0.006; pitch = Math.min(Math.max(pitch + dy * 0.006, -1.2), 1.2);
      drag = { x: e.clientX, y: e.clientY, moved: drag.moved + Math.abs(dx) + Math.abs(dy) };
    } else {
      const [x, y] = at(e);
      let best = null, bestD = 18;
      for (const s of stars) {
        const d = Math.hypot(s.x - x, s.y - y) - (s.state ? 6 : 0); // lit stars are easier to catch
        if (d < bestD) { best = s; bestD = d; }
      }
      hover = best;
      canvas.style.cursor = best && fig.dataset.peek ? "pointer" : "grab";
    }
    if (still) draw(performance.now());
  });
  // A click on a star asks the server what that skill would take.
  const card = fig.parentElement.querySelector(".peek");
  canvas.addEventListener("pointerup", async () => {
    const clicked = drag && drag.moved < 5, picked = clicked ? hover : null;
    drag = null;
    if (!card || !fig.dataset.peek || !clicked) return;
    card.hidden = true;
    if (!picked) return;
    const res = await fetch(`${fig.dataset.peek}?skill=${picked.id}`);
    if (!res.ok) return;
    card.innerHTML = await res.text(); // our own server-rendered, escaped fragment
    card.hidden = false;
  });
  // The start page lights stars while the learner is still typing.
  fig.addEventListener("light", (e) => {
    const ids = new Set(e.detail);
    for (const s of stars) {
      const want = ids.has(s.id) && !s.base ? "have" : s.base;
      if (want === s.state) continue;
      s.state = want;
      if (want === "have") { s.born = performance.now(); target = facing(s); turned = 0; }
    }
    if (still) draw(performance.now());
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
