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
  const sky = document.querySelector(".space");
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
