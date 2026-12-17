"use strict";

window.addEventListener("DOMContentLoaded", function () {
  const agreeTOS = document.getElementById("chx-tos");
  const submitBtn = document.getElementById("btn-submit");
  const fileUpload = document.getElementById("file-upload");
  const lblFileUpload = document.getElementById("lbl-file-upload");
  const fileNameInput = document.getElementById("file-name");

  if (!agreeTOS || !submitBtn || !fileUpload) {
    return;
  }

  agreeTOS.addEventListener("change", function (e) {
    submitBtn.disabled = !e.target.checked;
  });

  fileUpload.addEventListener("change", function (e) {
    if (e.target.files && e.target.files.length > 0) {
      const fileName = e.target.files[0].name;
      if (lblFileUpload) {
        lblFileUpload.textContent = fileName;
      }
      if (fileNameInput) {
        fileNameInput.value = fileName;
      }
    }
  });
});
