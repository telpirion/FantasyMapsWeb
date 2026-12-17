"use strict";

window.fantasyMapsReady = (async function initFirebase() {
  try {
    const res = await fetch("/config.json", { cache: "no-store" });
    if (!res.ok) {
      return false;
    }
    const cfg = await res.json();
    if (!cfg || !cfg.apiKey || !cfg.projectId) {
      return false;
    }
    if (typeof firebase !== "undefined" && firebase.apps.length === 0) {
      firebase.initializeApp(cfg);
    }
    return typeof firebase !== "undefined";
  } catch (_) {
    return false;
  }
})();
