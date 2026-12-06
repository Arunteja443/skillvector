// Show a waiting state on forms that call the LLM. Buttons are disabled on
// the next tick so the clicked button's own value is still submitted.
for (const form of document.querySelectorAll("form[data-busy]")) {
  form.addEventListener("submit", (event) => {
    const clicked = event.submitter;
    setTimeout(() => {
      for (const b of form.querySelectorAll("button")) b.disabled = true;
      if (clicked) clicked.textContent = form.dataset.busy;
    }, 0);
  });
}
