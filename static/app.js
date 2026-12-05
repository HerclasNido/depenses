"use strict";

const themePreference = window.matchMedia("(prefers-color-scheme: dark)");
const themeStorageKey = "depenses-theme";
let chosenTheme;

try {
  const saved = localStorage.getItem(themeStorageKey);
  if (saved === "light" || saved === "dark") chosenTheme = saved;
} catch {
  // The theme still works when browser storage is unavailable.
}

function applyTheme() {
  const theme = chosenTheme ?? (themePreference.matches ? "dark" : "light");
  const dark = theme === "dark";
  document.documentElement.dataset.theme = theme;
  document.querySelector('meta[name="theme-color"]').content = dark ? "#15111e" : "#f6f4fa";

  const toggle = document.querySelector("[data-theme-toggle]");
  if (toggle) {
    toggle.setAttribute("aria-pressed", String(dark));
    toggle.title = dark ? "Activer le mode clair" : "Activer le mode sombre";
  }
}

applyTheme();
themePreference.addEventListener("change", applyTheme);
document.addEventListener("DOMContentLoaded", () => {
  const toggle = document.querySelector("[data-theme-toggle]");
  if (!toggle) return;
  toggle.addEventListener("click", () => {
    chosenTheme = document.documentElement.dataset.theme === "dark" ? "light" : "dark";
    try {
      localStorage.setItem(themeStorageKey, chosenTheme);
    } catch {
      // The selection still applies to the current page.
    }
    applyTheme();
  });
  applyTheme();
  toggle.hidden = false;
});

const desktopImport = window.matchMedia("(hover: hover) and (pointer: fine)");
let previewURL = "";

function setupCapture() {
  const area = document.querySelector("[data-capture]");
  if (!area || area.dataset.ready) return;
  area.dataset.ready = "true";
  const inputs = [...area.querySelectorAll("input[type=file]")];
  const sendArea = area.querySelector("[data-send-area]");
  const button = sendArea.querySelector("button");
  const preview = area.querySelector("[data-preview]");
  const previewImage = area.querySelector("[data-preview-image]");
  const error = area.querySelector("[data-upload-error]");
  sendArea.hidden = true;
  area.setAttribute("data-auto-import", "");
  const filePicker = area.querySelector(".file-picker input");
  area.addEventListener("htmx:configRequest", (event) => {
    if (event.detail.elt === area && desktopImport.matches) {
      event.detail.headers["X-Quick-Entry"] = "1";
    }
  });
  filePicker.addEventListener("click", () => {
    if (desktopImport.matches) filePicker.value = "";
  });

  for (const input of inputs) {
    input.addEventListener("change", () => {
      const file = input.files[0];
      if (file) {
        for (const other of inputs) if (other !== input) other.value = "";
      }
      const selected = inputs.find((picker) => picker.files.length)?.files[0];
      if (previewURL) URL.revokeObjectURL(previewURL);
      previewURL = "";
      previewImage.removeAttribute("src");
      previewImage.hidden = true;
      if (selected?.type.startsWith("image/")) {
        previewURL = URL.createObjectURL(selected);
        previewImage.src = previewURL;
        previewImage.hidden = false;
      }
      area.querySelector("[data-file-name]").textContent = selected?.name || "";
      const oversized = !!selected && selected.size > 12 * 1024 * 1024;
      button.disabled = oversized;
      error.hidden = !oversized;
      error.textContent = oversized ? "La taille maximale est de 12 Mo." : "";
      preview.hidden = !selected;
      sendArea.hidden = !selected;
      if (desktopImport.matches && input === filePicker) {
        document.getElementById("import-error").replaceChildren();
        if (selected && !oversized) area.requestSubmit(button);
      }
    });
  }
}

document.addEventListener("click", (event) => {
  const button = event.target.closest("[data-add-line], [data-remove-line]");
  if (!button) return;
  const editor = button.closest(".line-editor");
  if (button.hasAttribute("data-remove-line")) {
    button.closest(".line-fields").remove();
    return;
  }
  const row = editor.querySelector("[data-line-template]").content.cloneNode(true);
  const field = row.querySelector("input");
  editor.querySelector("[data-lines]").append(row);
  field.focus();
});

document.addEventListener("DOMContentLoaded", setupCapture);
document.addEventListener("htmx:afterSwap", () => {
  if (previewURL) URL.revokeObjectURL(previewURL);
  previewURL = "";
  setupCapture();
});

function showRequestError() {
  const content = document.getElementById("content");
  let notice = content.querySelector("[data-request-error]");
  if (!notice) {
    notice = document.createElement("p");
    notice.className = "notice error";
    notice.setAttribute("role", "alert");
    notice.setAttribute("data-request-error", "");
    content.prepend(notice);
  }
  notice.textContent = "Impossible de terminer la demande. Réessaie.";
}
for (const event of ["htmx:sendError", "htmx:responseError", "htmx:timeout"]) {
  document.addEventListener(event, showRequestError);
}

function moneyCents(value) {
  const match = value.trim().replace(/[ \u00a0\u202f]/g, "").match(/^(\d+)(?:[,.](\d{1,2}))?$/);
  if (!match) return null;
  const cents = Number(match[1]) * 100 + Number((match[2] || "").padEnd(2, "0"));
  return cents <= 9999999999 ? cents : null;
}

const currency = new Intl.NumberFormat("fr-CA", { style: "currency", currency: "CAD" });

function updateSplit(form) {
  if (!form) return;
  const summary = form.querySelector("[data-split-summary]");
  const total = moneyCents(form.elements.amount.value);
  const category = form.elements.category.value || "other";
  let reclassified = 0;
  for (const row of form.querySelectorAll(".line-fields")) {
    const override = row.querySelector("select").value;
    if (override && override !== category) {
      reclassified += moneyCents(row.querySelector("[name=line_amount]").value) || 0;
    }
  }
  summary.hidden = total === null || reclassified <= total;
  summary.textContent = summary.hidden ? "" : "Dépassement de " + currency.format((reclassified - total) / 100) + ".";
}

document.addEventListener("input", (event) => updateSplit(event.target.closest(".review-form")));
document.addEventListener("DOMContentLoaded", () => updateSplit(document.querySelector(".review-form")));
document.addEventListener("htmx:afterSwap", () => updateSplit(document.querySelector(".review-form")));
document.addEventListener("click", (event) => {
  if (event.target.closest("[data-remove-line]")) queueMicrotask(() => updateSplit(document.querySelector(".review-form")));
});
