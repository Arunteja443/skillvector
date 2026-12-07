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
