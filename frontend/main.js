"use strict";

// Backend contract, bound by Wails as window.go.main.App:
//   LastScan()          -> Scan, or null when no scan is saved
//   StartScan()         -> Scan when finished, null when cancelled
//   CancelScan()
//   DeleteSavedScans()
//   PreparePlan(ids)    -> Plan, or null when cancelled. Changes nothing.
//   ExecutePlan(code, names) -> Result plus "scan", the updated Scan
//   CancelAction()      stops PreparePlan, or ExecutePlan before the next item
//   OpenInstalledApps() opens the "App installate" page of Windows
// The types are in internal/inventory. ids is a list of ItemID {area, distribution,
// path}. names has one {area, distribution, path, name} for each item that requires
// the name, exactly as the person wrote it: the backend checks it again.
// ExecutePlan rejects only if it has touched nothing. Every later problem, and the
// items skipped by CancelAction, are outcomes with their reason.
//
// A rejected promise is shown as an error. During a scan the backend emits the
// event "scan:progress" with {step, steps, message}: step counts the finished steps.
// PreparePlan and ExecutePlan emit "action:progress" with the same fields.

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

// The keys are the actions of internal/inventory and the ids of the buttons.
const ACTIONS = {
  clean: { verb: "Pulisci", one: "cache", many: "cache", confirmation: "summary" },
  delete: { verb: "Elimina", one: "proposta", many: "proposte", confirmation: "contents" },
};

const OUTCOMES = { done: "Fatta", partial: "Fatta in parte", notDone: "Non eseguita" };

const $ = (id) => document.getElementById(id);
const dateFormat = new Intl.DateTimeFormat("it-IT", { dateStyle: "long" });
const dateTimeFormat = new Intl.DateTimeFormat("it-IT", { dateStyle: "long", timeStyle: "short" });

let scan = null;
let busy = ""; // "scan", "prepare" or "execute" while the backend works.
const selected = new Set(); // Keys of the selected items.

const idOf = ({ area, distribution, path }) => ({ area, distribution, path });
const keyOf = (item) => JSON.stringify([item.area, item.distribution, item.path]);

const isProposal = (item) => item.reason !== "" && item.purpose !== "";
const isBlocked = (item) => (item.blockReasons ?? []).length > 0;
const isSelectable = (item) => Boolean(item.action); // The backend decides.
const selectedItems = () => scan.items.filter((item) => isSelectable(item) && selected.has(keyOf(item)));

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
      checked: selected.has(keyOf(item)),
    });
    checkbox.addEventListener("change", () => {
      if (checkbox.checked && isSelectable(item)) selected.add(keyOf(item));
      else selected.delete(keyOf(item));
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
    item.programName ? renderUninstall(item.programName) : null,
    ignored.length > 0
      ? el("details", {},
        el("summary", {}, `File ignorati da git: ${plural(ignored.length, "voce", "voci")}, ${formatSize(ignored.reduce((sum, file) => sum + file.size, 0))}`),
        el("ul", {}, ...ignored.map((file) =>
          el("li", {}, el("span", { className: "path" }, file.path), ` · ${formatSize(file.size)}`))))
      : null);
}

async function copyText(text) {
  try {
    return await window.runtime.ClipboardSetText(text);
  } catch {
    return false;
  }
}

function renderUninstall(name) {
  const button = el("button", { type: "button", ariaLabel: `Disinstalla ${name} da Windows` }, "Disinstalla da Windows");
  const result = el("span", { role: "status" });
  button.addEventListener("click", async () => {
    result.textContent = "";
    const copied = await copyText(name);
    try {
      await window.go.main.App.OpenInstalledApps();
      result.textContent = `${copied ? "Nome copiato: incollalo" : `Scrivi "${name}"`} nella ricerca di "App installate", poi scegli Disinstalla. Alla fine fai una nuova scansione.`;
    } catch (error) {
      result.textContent = `Pagina non aperta: ${error.message ?? error}`;
    }
  });
  return el("div", { className: "command" }, button, result);
}

function renderCommand(command) {
  const button = el("button", { type: "button", ariaLabel: `Copia il comando ${command}` }, "Copia");
  const result = el("span", { role: "status" });
  button.addEventListener("click", async () => {
    result.textContent = await copyText(command) ? "Copiato" : "Copia non riuscita: seleziona il comando a mano.";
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

// Reports whether one item is a folder inside the other.
function isInside(item, other) {
  if (item.distribution !== other.distribution) return false;
  const fold = (path) => (item.distribution ? path : path.toLowerCase().replaceAll("\\", "/"));
  return fold(item.path).startsWith(`${fold(other.path)}/`);
}

// An item inside another one is already in its size.
function recoverable(items) {
  const outer = items.filter((item) => !items.some((other) => isInside(item, other)));
  const size = formatSize(outer.reduce((sum, item) => sum + item.size, 0));
  return outer.some((item) => item.sharedSize) ? `fino a ${size}` : size;
}

function renderTotal() {
  const items = selectedItems();
  let text = "Nessuna proposta selezionata";
  if (items.length > 0) {
    text = `${plural(items.length, "proposta selezionata", "proposte selezionate")} · Totale recuperabile: ${recoverable(items)}`;
    if (items.some((item) => item.readState === "partial")) text += " (alcuni pesi sono parziali)";
  }
  $("total-text").textContent = text;
  $("old-scan").hidden = scan.canAct;
  for (const [action, { verb, one, many }] of Object.entries(ACTIONS)) {
    const chosen = items.filter((item) => item.action === action);
    $(action).disabled = busy !== "" || !scan.canAct || chosen.length === 0;
    $(action).textContent = chosen.length > 0
      ? `${verb} ${plural(chosen.length, one, many)} (${recoverable(chosen)})`
      : verb;
  }
}

function setScan(next, keepSelection = false) {
  // Go writes an empty list as null.
  scan = next && {
    ...next,
    items: next.items ?? [],
    warnings: next.warnings ?? [],
    virtualDisks: next.virtualDisks ?? [],
  };
  if (!keepSelection) selected.clear();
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

function setBusy(next) {
  busy = next;
  $("progress").hidden = $("cancel").hidden = !busy;
  $("scan").hidden = $("delete-scans").disabled = Boolean(busy);
  $("cancel").disabled = false;
  $("empty").hidden = Boolean(busy) || scan !== null;
  if (scan) renderTotal();
  // The focused button disappears: move the focus to the one that replaces it.
  $(busy ? "cancel" : "scan").focus();
}

function begin(kind, message) {
  $("progress-bar").removeAttribute("value"); // Indeterminate until the first event.
  showProgress({ message });
  setBusy(kind);
}

async function startScan() {
  if (busy) return;
  showError();
  begin("scan", "Scansione in corso…");
  try {
    const result = await window.go.main.App.StartScan();
    if (result) {
      hideReport();
      setScan(result);
    }
  } catch (error) {
    showError("Scansione non riuscita", error);
  } finally {
    setBusy("");
  }
}

async function cancel() {
  $("cancel").disabled = true;
  $("progress-text").textContent = busy === "execute"
    ? "Finisco la voce in corso, poi mi fermo…"
    : "Annullamento in corso…";
  try {
    await (busy === "scan" ? window.go.main.App.CancelScan() : window.go.main.App.CancelAction());
  } catch (error) {
    $("cancel").disabled = false;
    showError("Annullamento non riuscito", error);
  }
}

// ask opens a window and resolves to true only if the person confirms. With
// requiredName, the person must first write exactly that name.
function ask({ title, body, confirmLabel, danger, requiredName }) {
  return new Promise((resolve) => {
    const no = el("button", { type: "button" }, "Annulla");
    const yes = el("button", { type: "button", className: danger ? "danger" : "primary" }, confirmLabel);
    const heading = el("h2", { id: "action-title" }, title);
    const content = el("div", { className: "dialog-body" }, ...body);
    if (requiredName !== undefined) {
      const input = el("input", { type: "text", className: "name-input", autocomplete: "off", spellcheck: false });
      const matches = () => requiredName !== "" && input.value === requiredName;
      yes.disabled = true;
      input.addEventListener("input", () => { yes.disabled = !matches(); });
      content.append(el("label", {}, "Nome della cartella, con le stesse maiuscole", input));
    }
    const dialog = el("dialog", { className: "action" }, heading, content,
      el("div", { className: "actions" }, no, yes));
    dialog.setAttribute("aria-labelledby", heading.id);
    const finish = (confirmed) => {
      dialog.close();
      dialog.remove();
      resolve(confirmed);
    };
    dialog.addEventListener("close", () => finish(false)); // Esc.
    no.addEventListener("click", () => finish(false));
    // The second click of a double click must not confirm the next window.
    let ready = false;
    setTimeout(() => { ready = true; }, 400);
    yes.addEventListener("click", () => {
      if (ready) finish(true);
    });
    document.body.append(dialog);
    dialog.showModal();
    no.focus();
  });
}

const pathOf = (item) => el("span", { className: "path" },
  item.distribution ? `WSL ${item.distribution}: ${item.path}` : item.path);

function renderRefused(refused) {
  return el("ul", { className: "items" }, ...refused.map((item) =>
    el("li", { className: "item" }, pathOf(item),
      el("p", { className: "blocked" }, "Non eseguibile: ", item.reason))));
}

function renderSizes(title, contents) {
  return contents?.length > 0
    ? el("div", {}, el("strong", {}, title), el("ul", {}, ...contents.map(({ path, size }) =>
      el("li", {}, el("span", { className: "path" }, path), ` · ${formatSize(size)}`))))
    : null;
}

function renderPlanItem(item) {
  let how = null;
  if (item.command) how = el("p", {}, "Comando ufficiale che verrà eseguito: ", el("code", {}, item.command));
  else if (item.action === "clean") how = el("p", {}, "La cartella verrà svuotata.");
  else if (item.keepFolder) how = el("p", {}, "Il contenuto verrà eliminato, la cartella vuota resta.");
  return el("li", { className: "item" },
    el("div", { className: "item-head" }, pathOf(item), el("span", { className: "size" }, recoverable([item]))),
    el("p", {}, item.purpose),
    how,
    renderSizes("Contenuto principale:", item.contents),
    renderSizes("Voci contenute:", item.inner),
    item.sharedSize
      ? el("p", { className: "note" }, el("strong", {}, "Peso condiviso: "),
        "una parte dei file è usata anche fuori da questa voce, quindi si può liberare meno spazio.")
      : null,
    ...(item.warnings ?? []).map((text) => el("p", { className: "blocked" }, text)),
    item.skip?.length > 0
      ? el("div", {}, el("strong", {}, "Non verranno toccati:"),
        el("ul", {}, ...item.skip.map((path) => el("li", { className: "path" }, path))))
      : null);
}

// confirmPlan goes through the steps required by each item. It returns the
// written names, or null as soon as the person cancels.
async function confirmPlan(action, { items, refused }) {
  const { verb, one, many } = ACTIONS[action];
  const isDelete = action === "delete";
  const named = items.filter((item) => item.confirmations.includes("name"));
  const confirmed = await ask({
    title: `${verb} ${plural(items.length, one, many)}: ${recoverable(items)}`,
    body: [
      el("p", {}, isDelete
        ? el("strong", {}, "L'eliminazione è definitiva: niente cestino.")
        : "I programmi ricreano queste cache quando servono."),
      el("ul", { className: "items" }, ...items.map(renderPlanItem)),
      ...(refused.length > 0 ? [el("h3", {}, "Escluse dopo il ricontrollo"), renderRefused(refused)] : []),
    ],
    confirmLabel: named.length > 0 ? "Continua" : isDelete ? "Elimina per sempre" : "Pulisci",
    danger: isDelete,
  });
  if (!confirmed) return null;

  const names = [];
  for (const [index, item] of named.entries()) {
    const last = index === named.length - 1;
    const requiredName = item.requiredName ?? "";
    const written = await ask({
      title: `Area delicata: cartella ${index + 1} di ${named.length}`,
      body: [
        el("p", {}, pathOf(item), ` · ${recoverable([item])}`),
        el("p", {}, "Per eliminarla per sempre scrivi il suo nome: ", el("strong", { className: "path" }, requiredName)),
      ],
      confirmLabel: last ? "Elimina per sempre" : "Continua",
      danger: true,
      requiredName,
    });
    if (!written) return null;
    names.push({ ...idOf(item), name: requiredName });
  }
  return names;
}

// In doubt the tool does not act: every item must be one that the person chose,
// with the action and the confirmation of the pressed button.
function checkPlan(action, chosen, plan) {
  const keys = new Set(chosen.map(keyOf));
  const items = (plan.items ?? []).map((item) => ({ ...item, confirmations: item.confirmations ?? [] }));
  if (!items.every((item) => keys.has(keyOf(item)) && item.action === action
    && item.confirmations.includes(ACTIONS[action].confirmation))) {
    throw new Error("il piano ricevuto non corrisponde alla selezione");
  }
  return { code: plan.code, items, refused: plan.refused ?? [] };
}

function hideReport() {
  $("report").hidden = true;
}

function showReport(title, ...body) {
  $("report-title").textContent = title;
  $("report-body").replaceChildren(...body.filter((child) => child != null));
  $("report").hidden = false;
}

function showResult(result, refused) {
  const outcomes = result.outcomes ?? [];
  showReport(`Esito: ${formatSize(result.freed)} liberati`,
    el("ul", { className: "items" }, ...outcomes.map((outcome) =>
      el("li", { className: "item" },
        el("div", { className: "item-head" }, pathOf(outcome),
          el("span", { className: "size" }, `${formatSize(outcome.freed)} liberati`)),
        el("p", { className: outcome.state === "done" ? "" : "blocked" },
          el("strong", {}, OUTCOMES[outcome.state] ?? "Esito sconosciuto"),
          outcome.reason ? `: ${outcome.reason}` : null)))),
    refused.length > 0 ? renderRefused(refused) : null,
    ...(result.warnings ?? []).map((text) => el("p", { className: "blocked" }, text)),
    outcomes.some((outcome) => outcome.distribution && outcome.freed > 0)
      ? el("p", { className: "note" }, "Lo spazio liberato in WSL resta nel disco virtuale, che non si restringe da solo.")
      : null);
}

async function runAction(action) {
  if (busy || !scan?.canAct) return;
  const chosen = selectedItems().filter((item) => item.action === action);
  if (chosen.length === 0) return;
  const { verb } = ACTIONS[action];
  showError();
  hideReport();
  let focusOn = action;
  try {
    begin("prepare", "Ricontrollo delle voci in corso…");
    const answer = await window.go.main.App.PreparePlan(chosen.map(idOf));
    setBusy("");
    if (!answer) return;
    const plan = checkPlan(action, chosen, answer);
    if (plan.refused.length > 0) {
      for (const item of plan.refused) selected.delete(keyOf(item));
      renderGroups();
      renderTotal();
      showReport("Voci tolte dalla selezione", renderRefused(plan.refused));
      focusOn = "report";
    }
    if (plan.items.length === 0) return;
    const names = await confirmPlan(action, plan);
    if (!names) return;

    begin("execute", `${verb}: in corso…`);
    const result = await window.go.main.App.ExecutePlan(plan.code, names);
    for (const item of plan.items) selected.delete(keyOf(item));
    setScan(result.scan ?? scan, true);
    showResult(result, plan.refused);
    focusOn = "report";
  } catch (error) {
    showError(`${verb}: azione non riuscita`, error);
  } finally {
    if (busy) setBusy("");
    $($(focusOn).disabled ? "scan" : focusOn).focus();
  }
}

async function deleteSavedScans() {
  showError();
  try {
    await window.go.main.App.DeleteSavedScans();
    hideReport();
    setScan(null);
    $("status").textContent = "Scansioni salvate cancellate.";
  } catch (error) {
    showError("Cancellazione non riuscita", error);
  }
}

async function start() {
  $("scan").addEventListener("click", startScan);
  $("cancel").addEventListener("click", cancel);
  $("close-report").addEventListener("click", () => {
    hideReport();
    $("scan").focus();
  });
  for (const action of Object.keys(ACTIONS)) $(action).addEventListener("click", () => runAction(action));
  $("sort").addEventListener("change", renderGroups);
  $("delete-scans").addEventListener("click", () => $("confirm-delete").showModal());
  $("confirm-delete").addEventListener("submit", (event) => {
    if (event.submitter.value === "yes") deleteSavedScans();
  });

  try {
    for (const name of ["scan", "action"]) {
      window.runtime.EventsOn(`${name}:progress`, (progress) => {
        // A late event must not hide that the work is being cancelled.
        if (busy && (busy === "scan") === (name === "scan") && !$("cancel").disabled) showProgress(progress);
      });
    }
    const last = await window.go.main.App.LastScan();
    if (!busy && !scan) setScan(last);
  } catch (error) {
    showError("Ultima scansione non disponibile", error);
  }
}

start();
