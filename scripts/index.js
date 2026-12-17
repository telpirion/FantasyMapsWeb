"use strict";

window.addEventListener("DOMContentLoaded", async function () {
  const loader = document.getElementById("loader");
  const container = document.getElementById("firebaseui-auth-container");
  const ready = await window.fantasyMapsReady;

  if (!ready || typeof firebaseui === "undefined") {
    if (loader) {
      loader.textContent = "Sign-in is not configured in this environment.";
    }
    return;
  }

  const ui = new firebaseui.auth.AuthUI(firebase.auth());
  ui.start(container, {
    callbacks: {
      signInSuccessWithAuthResult: function () {
        return true;
      },
      uiShown: function () {
        if (loader) {
          loader.hidden = true;
        }
      },
    },
    signInFlow: "popup",
    signInSuccessUrl: "/submit-map",
    signInOptions: [firebase.auth.GoogleAuthProvider.PROVIDER_ID],
    tosUrl: "/terms-of-service",
    privacyPolicyUrl: "/privacy-policy",
  });
});
