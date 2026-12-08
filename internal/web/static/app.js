// Progressive enhancement only: every page works without this file.

// Forms that call the LLM say what is happening while they wait. Buttons are
// disabled on the next tick so the clicked button's own value is still submitted.
for (const form of document.querySelectorAll("form[data-busy]")) {
  form.addEventListener("submit", () => {
    setTimeout(() => {
      for (const b of form.querySelectorAll("button")) b.disabled = true;
      const note = document.createElement("p");
      note.className = "busy-note";
      note.setAttribute("role", "status");
      note.textContent = form.dataset.busy;
      form.append(note);
    }, 0);
  });
}

// A link to a step (…/path#s12) opens that step.
function openTarget() {
  const step = location.hash && document.querySelector(location.hash + " > details");
  if (step) step.open = true;
}
addEventListener("hashchange", openTarget);
openTarget();

// Submitting a form reloads the same page; keep the reader where they were.
const KEY = "scroll:" + location.pathname;
try {
  const y = sessionStorage.getItem(KEY);
  sessionStorage.removeItem(KEY);
  if (y && !location.hash) scrollTo(0, +y);
  addEventListener("submit", () => sessionStorage.setItem(KEY, scrollY));
} catch {} // storage blocked: the page simply starts at the top

// The start page: skills are recognised while you type, and their stars light up.
const intake = document.querySelector("[data-intake]");
if (intake) {
  const heard = intake.form.querySelector(".heard");
  const sky = document.querySelector(".sky");
  let timer, latest = 0;
  const listen = async () => {
    const mine = ++latest;
    const res = await fetch(intake.dataset.intake, { method: "POST", body: new URLSearchParams({ text: intake.value }) });
    if (!res.ok || mine !== latest) return; // a newer keystroke already asked
    const found = await res.json();
    heard.replaceChildren(...found.map((f) => {
      const li = document.createElement("li");
      li.textContent = `${f.name} · ${f.level}${f.years >= 1 ? ` · ${Math.round(f.years)} y` : ""}`;
      return li;
    }));
    sky?.dispatchEvent(new CustomEvent("light", { detail: found.map((f) => String(f.id)) }));
  };
  intake.addEventListener("input", () => { clearTimeout(timer); timer = setTimeout(listen, 180); });

  const example = document.querySelector("[data-type-example]");
  if (example) {
    example.hidden = false;
    example.addEventListener("click", () => { // type it out, so the sky fills in as it goes
      const text = intake.dataset.example;
      let i = 0;
      example.disabled = true;
      intake.value = "";
      const tick = setInterval(() => {
        intake.value = text.slice(0, (i += 2));
        intake.dispatchEvent(new Event("input"));
        if (i >= text.length) { clearInterval(tick); example.disabled = false; intake.focus(); }
      }, 28);
    });
  }
}

// ---- the page talks to the sky ------------------------------------------------
const heavens = document.querySelector(".sky");
const tell = (name, detail) => heavens?.dispatchEvent(new CustomEvent(name, { detail }));
if (heavens) {
  // Pointing at anything that stands for a skill flies the camera to its star.
  let back;
  for (const el of document.querySelectorAll("[data-star]")) {
    el.addEventListener("pointerenter", () => { clearTimeout(back); tell("focus-star", el.dataset.star); });
    el.addEventListener("pointerleave", () => { back = setTimeout(() => tell("focus-star", ""), 500); });
  }
  // Pointing at a destination draws the road to it before it is chosen.
  for (const el of document.querySelectorAll("[data-route]")) {
    const show = () => { clearTimeout(back); tell("preview", el.dataset.route.split(",")); };
    el.addEventListener("pointerenter", show);
    el.addEventListener("focusin", show);
    el.addEventListener("pointerleave", () => { back = setTimeout(() => tell("preview", []), 400); });
  }

  // Good news is shown where it happened: a finished step flares, a logged
  // session ripples out from the step you are on.
  const news = document.querySelector(".flash.ok")?.textContent || "";
  const stars = [...heavens.querySelectorAll(".stars li")];
  if (news) {
    const done = stars.find((li) => news.startsWith(li.textContent + ": Completed"));
    const here = stars.find((li) => li.dataset.state === "next");
    setTimeout(() => done ? tell("burst", done.dataset.id) : here && tell("ping", { ids: [here.dataset.id] }), 600);
  }

  // After the strategist answers, replay what it looked at, star by star.
  const calls = [...(document.querySelector(".run")?.querySelectorAll(".calls li") || [])];
  let asked = false;
  try { asked = sessionStorage.getItem("asked"); sessionStorage.removeItem("asked"); } catch {}
  for (const form of document.querySelectorAll('form[action$="/agent"]')) {
    form.addEventListener("submit", () => { try { sessionStorage.setItem("asked", "1"); } catch {} });
  }
  if (asked) calls.forEach((li, i) => setTimeout(() => {
    const named = stars.filter((s) => li.dataset.args.includes(`"${s.textContent}"`));
    const group = li.dataset.tool === "get_profile" ? stars.filter((s) => s.dataset.state === "have")
      : li.dataset.tool === "get_learning_path" || li.dataset.tool === "get_gap_analysis" ? stars.filter((s) => +s.dataset.step)
      : named;
    tell("ping", { ids: group.map((s) => s.dataset.id), bad: li.classList.contains("bad") });
    if (named.length === 1) tell("focus-star", named[0].dataset.id);
  }, 700 + i * 1100));
}

// The start page's button says what happens next, and counts with you.
const reveal = document.querySelector("[data-reveal]");
if (reveal && intake) {
  const plain = reveal.textContent;
  new MutationObserver(() => {
    const n = intake.form.querySelectorAll(".heard li").length;
    reveal.textContent = !n ? plain : reveal.dataset.reveal === "Add" ? `Add ${n} star${n > 1 ? "s" : ""}` : `See where ${n} star${n > 1 ? "s" : ""} can take you`;
  }).observe(intake.form.querySelector(".heard"), { childList: true });
}
