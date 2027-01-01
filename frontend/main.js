"use strict";

// Backend contract, bound by Wails as window.go.main.App:
//   LastScan()          -> Scan, or null when no scan is saved
//   StartScan()         -> Scan when finished, null when cancelled
//   CancelScan()
//   DeleteSavedScans()
// A rejected promise is shown as an error. During a scan the backend emits the
// event "scan:progress" with {step, steps, message}: step counts the finished steps.

const AREAS = {
  appdata: ["Cache e residui"],
  agents: ["Agenti AI"],
  python: ["Installazioni Python"],
  repositories: [
    "Repository git",
    "Il controllo dei commit non inviati usa solo i dati locali: non contatta il server remoto.",
  ],
  wsl: [
    "WSL",
    "Liberare spazio dentro WSL di solito non lo restituisce subito a Windows: il disco virtuale resta grande uguale.",
  ],
  unknown: [
    "Scopo sconosciuto",
    "Cartelle che PC Cleaner non riconosce. Non sono proposte e non si possono selezionare.",
  ],
};

const $ = (id) => document.getElementById(id);
const dateFormat = new Intl.DateTimeFormat("it-IT", { dateStyle: "long" });
const dateTimeFormat = new Intl.DateTimeFormat("it-IT", { dateStyle: "long", timeStyle: "short" });

let scan = null;
let scanning = false;
const selected = new Set();

// Same rule as Item.IsSelectable in internal/inventory.
const isProposal = (item) => item.reason !== "" && item.purpose !== "";
const isBlocked = (item) => (item.blockReasons ?? []).length > 0;
const isSelectable = (item) => isProposal(item) && !isBlocked(item);

// Strings become text nodes, never HTML: folder names are not trusted.
function el(tag, props, ...children) {
  const node = Object.assign(document.createElement(tag), props);
  node.append(...children.filter((child) => child != null));
  return node;
}

function formatSize(bytes) {
  const units = ["byte", "KB", "MB", "GB", "TB"];
  let unit = 0;
  while (bytes >= 1024 && unit < units.length - 1) {
    bytes /= 1024;
    unit++;
  }
  return `${bytes.toLocaleString("it-IT", { maximumFractionDigits: unit < 3 ? 0 : 1 })} ${units[unit]}`;
}

// Go writes an unknown date as year 1.
function formatModified(value) {
  const date = new Date(value);
  return date.getFullYear() > 1 ? dateFormat.format(date) : "data non nota";
}

const plural = (n, one, many) => `${n.toLocaleString("it-IT")} ${n === 1 ? one : many}`;

function sumSizes(items) {
  const size = formatSize(items.reduce((sum, item) => sum + item.size, 0));
  return items.some((item) => item.readState !== "complete") ? `almeno ${size}` : size;
}

function renderItem(item) {
  const path = el("span", { className: "path" }, item.path);
  let title = path;
  if (isProposal(item)) {
    const checkbox = el("input", {
      type: "checkbox",
      disabled: !isSelectable(item),
      checked: selected.has(item),
    });
    checkbox.addEventListener("change", () => {
      if (checkbox.checked && isSelectable(item)) selected.add(item);
      else selected.delete(item);
      renderTotal();
    });
    title = el("label", {}, checkbox, path);
  }

  const ignored = item.ignoredFiles ?? [];
  return el("li", { className: "item" },
    el("div", { className: "item-head" },
      title,
      el("span", { className: "size" },
        item.readState === "unreadable" ? "Non leggibile" : formatSize(item.size))),
    el("p", { className: "muted" },
      item.distribution ? `WSL: ${item.distribution} · ` : null,
      `Ultima modifica: ${formatModified(item.modifiedAt)}`),
    el("p", {}, item.purpose || "Scopo sconosciuto"),
    isProposal(item)
      ? el("p", {}, el("strong", {}, "Motivo della proposta: "), item.reason)
      : null,
    isBlocked(item)
      ? el("div", { className: "blocked" },
        el("strong", {}, "Bloccata, non si può selezionare:"),
        el("ul", {}, ...item.blockReasons.map((reason) => el("li", {}, reason))))
      : null,
    item.readState === "partial"
      ? el("p", { className: "note" }, el("strong", {}, "Peso parziale: "),
        "alcune cartelle non si possono leggere, quindi lo spazio reale può essere maggiore.")
      : null,
    item.readState === "unreadable"
      ? el("p", { className: "note" }, "Non leggibile: manca il permesso di lettura, quindi il peso non è noto.")
      : null,
    item.sharedSize
      ? el("p", { className: "note" }, el("strong", {}, "Peso condiviso: "),
        "una parte dei file è usata anche fuori da questa voce, quindi lo spazio recuperabile può essere minore.")
      : null,
    item.cleanupCommand ? renderCommand(item.cleanupCommand) : null,
    ignored.length > 0
      ? el("details", {},
        el("summary", {}, `File ignorati da git: ${plural(ignored.length, "voce", "voci")}, ${formatSize(ignored.reduce((sum, file) => sum + file.size, 0))}`),
        el("ul", {}, ...ignored.map((file) =>
          el("li", {}, el("span", { className: "path" }, file.path), ` · ${formatSize(file.size)}`))))
      : null);
}

function renderCommand(command) {
  const button = el("button", { type: "button", ariaLabel: `Copia il comando ${command}` }, "Copia");
  const result = el("span", { role: "status" });
  button.addEventListener("click", async () => {
    let copied = false;
    try {
      copied = await window.runtime.ClipboardSetText(command);
    } catch { /* Reported below, like a false result. */ }
    result.textContent = copied ? "Copiato" : "Copia non riuscita: seleziona il comando a mano.";
  });
  return el("div", { className: "command" },
    el("span", {}, "Comando ufficiale di pulizia:"), el("code", {}, command), button, result);
}

// The disk already contains the folders, so the two sizes are never added.
function renderVirtualDisk(disk) {
  const folders = scan.items.filter((item) => item.distribution === disk.distribution);
  return el("li", { className: "item" },
    el("div", { className: "item-head" },
      el("span", {}, `Disco virtuale di ${disk.distribution}`),
      el("span", { className: "size" }, formatSize(disk.size))),
    el("p", { className: "path muted" }, disk.path),
    el("p", {}, folders.length > 0
      ? `Cartelle elencate di questa distribuzione: ${sumSizes(folders)}, già comprese nel disco virtuale.`
      : "Nessuna cartella elencata per questa distribuzione."));
}

function renderGroups() {
  const direction = $("sort").value === "asc" ? 1 : -1;
  const groupOf = (item) => (item.purpose === "" ? "unknown" : item.area);
  const bySize = (a, b) => direction * (a.size - b.size);

  $("groups").replaceChildren(...Object.entries(AREAS).flatMap(([area, [title, note]]) => {
    const items = scan.items.filter((item) => groupOf(item) === area).sort(bySize);
    const disks = area === "wsl" ? [...scan.virtualDisks].sort(bySize) : [];
    if (items.length + disks.length === 0) return [];
    return el("section", { className: "group" },
      el("h2", {}, title, " ",
        items.length > 0
          ? el("span", { className: "muted" }, `${plural(items.length, "voce", "voci")} · ${sumSizes(items)}`)
          : null),
      note ? el("p", { className: "note" }, note) : null,
      el("ul", { className: "items" }, ...disks.map(renderVirtualDisk), ...items.map(renderItem)));
  }));
}

function renderTotal() {
  const items = [...selected];
  let text = "Nessuna proposta selezionata";
  if (items.length > 0) {
    const size = formatSize(items.reduce((sum, item) => sum + item.size, 0));
    const upTo = items.some((item) => item.sharedSize) ? "fino a " : "";
    text = `${plural(items.length, "proposta selezionata", "proposte selezionate")} · Totale recuperabile: ${upTo}${size}`;
    if (items.some((item) => item.readState === "partial")) text += " (alcuni pesi sono parziali)";
  }
  $("total-text").textContent = text;
}

function setScan(next) {
  // Go writes an empty list as null.
  scan = next && {
    ...next,
    items: next.items ?? [],
    warnings: next.warnings ?? [],
    virtualDisks: next.virtualDisks ?? [],
  };
  selected.clear();
  $("empty").hidden = scan !== null;
  $("inventory").hidden = $("total").hidden = scan === null;
  $("status").textContent = scan
    ? `Ultima scansione: ${dateTimeFormat.format(new Date(scan.date))}`
    : "";
  if (!scan) return;
  $("warnings").hidden = scan.warnings.length === 0;
  $("warnings").querySelector("ul").replaceChildren(...scan.warnings.map((text) => el("li", {}, text)));
  renderGroups();
  renderTotal();
}

function showError(title, error) {
  $("error").textContent = error ? `${title}: ${error.message ?? error}` : "";
  $("error").hidden = !error;
}

function showProgress({ step, steps, message }) {
  $("progress-text").textContent = message;
  if (steps > 0) {
    $("progress-bar").max = steps;
    $("progress-bar").value = step;
  }
}

function setScanning(active) {
  scanning = active;
  $("progress").hidden = $("cancel").hidden = !active;
  $("scan").hidden = $("delete-scans").disabled = active;
  $("cancel").disabled = false;
  $("empty").hidden = active || scan !== null;
  // The focused button disappears: move the focus to the one that replaces it.
  $(active ? "cancel" : "scan").focus();
}

async function startScan() {
  if (scanning) return;
  showError();
  $("progress-bar").removeAttribute("value"); // Indeterminate until the first event.
  showProgress({ message: "Scansione in corso…" });
  setScanning(true);
  try {
    const result = await window.go.main.App.StartScan();
    if (result) setScan(result);
  } catch (error) {
    showError("Scansione non riuscita", error);
  } finally {
    setScanning(false);
  }
}

async function cancelScan() {
  $("cancel").disabled = true;
  $("progress-text").textContent = "Annullamento in corso…";
  try {
    await window.go.main.App.CancelScan();
  } catch (error) {
    $("cancel").disabled = false;
    showError("Annullamento non riuscito", error);
  }
}

async function deleteSavedScans() {
  showError();
  try {
    await window.go.main.App.DeleteSavedScans();
    setScan(null);
    $("status").textContent = "Scansioni salvate cancellate.";
  } catch (error) {
    showError("Cancellazione non riuscita", error);
  }
}

async function start() {
  $("scan").addEventListener("click", startScan);
  $("cancel").addEventListener("click", cancelScan);
  $("sort").addEventListener("change", renderGroups);
  $("delete-scans").addEventListener("click", () => $("confirm-delete").showModal());
  $("confirm-delete").addEventListener("submit", (event) => {
    if (event.submitter.value === "yes") deleteSavedScans();
  });

  try {
    window.runtime.EventsOn("scan:progress", (progress) => {
      // A late event must not hide that the scan is being cancelled.
      if (scanning && !$("cancel").disabled) showProgress(progress);
    });
    const last = await window.go.main.App.LastScan();
    if (!scanning && !scan) setScan(last);
  } catch (error) {
    showError("Ultima scansione non disponibile", error);
  }
}

start();
