// Runs before the application's own files (index.html). During an update a page can ask for a file the
// answering server does not hold: when a script or style sheet of the page does not load, reload after
// a delay, at most three times, then say so (client contracts §7 item 6.4). A classic script outside
// the bundle, so it runs whatever else fails.
(() => {
  const KEY = "bronzeward-boot-reloads";
  let failed = false;

  const show = () => {
    const box = document.createElement("p");
    box.setAttribute("role", "alert");
    box.textContent = "Bronzeward did not load. Reload the page to try again.";
    if (document.body) document.body.prepend(box);
    else document.addEventListener("DOMContentLoaded", () => document.body.prepend(box));
  };

  window.addEventListener(
    "error",
    ({ target }) => {
      if (failed || !(target instanceof HTMLScriptElement || target instanceof HTMLLinkElement)) return;
      failed = true;
      try {
        const reloads = Number(sessionStorage.getItem(KEY));
        if (reloads < 3) {
          sessionStorage.setItem(KEY, String(reloads + 1));
          setTimeout(() => location.reload(), 5000);
          return;
        }
      } catch {
        // Without storage the reloads cannot be counted, so there are none.
      }
      show();
    },
    true,
  );

  // Every file arrived: the next failure starts a new count.
  window.addEventListener("load", () => {
    if (failed) return;
    try {
      sessionStorage.removeItem(KEY);
    } catch {
      // Nothing was counted.
    }
  });
})();
