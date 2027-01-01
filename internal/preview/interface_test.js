"use strict";

// Runs inside the page, after main.js. The Go test reads the title at the end.
(async () => {
  const check = (condition, message) => { if (!condition) throw new Error(message); };
  const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
  const byId = (id) => document.getElementById(id);
  const total = () => byId("total-text").textContent;
  const row = (text) => [...document.querySelectorAll("#groups .item")].find((node) =>
    node.querySelector(".item-head").textContent.includes(text));
  const box = (text) => row(text).querySelector("input");
  const visible = (id) => byId(id).checkVisibility();

  const allCases = async () => {
    const page = document.body.innerText;
    for (const text of ["Ultima scansione:", "Cache e residui", "Agenti AI", "Installazioni Python",
      "Repository git", "WSL", "Scopo sconosciuto", "Non leggibile", "Peso parziale", "Peso condiviso",
      "dati locali", "non lo restituisce subito a Windows", "40 GB", "data non nota",
      "già comprese nel disco virtuale", "non ha risposto in tempo"]) {
      check(page.includes(text), `missing: ${text}`);
    }

    // Blocked, unknown and informative items cannot be selected.
    for (const reason of ["modifiche", "commit non inviati", "file ignorati"]) {
      check(row("bloccato").querySelector(".blocked").textContent.includes(reason), `missing reason ${reason}`);
    }
    check(row("bloccato").querySelector("details").textContent.includes("4 GB"), "missing ignored file size");
    check(box("bloccato").disabled, "a blocked item can be selected");
    box("bloccato").focus();
    check(document.activeElement !== box("bloccato"), "a blocked item takes the keyboard focus");
    box("bloccato").click();
    check(total() === "Nessuna proposta selezionata", "a blocked item was selected");
    for (const name of ["Local\\<img", "sconosciuta", "Python312"]) check(!box(name), `${name} has a checkbox`);

    // Folder names stay text.
    check(row("Local\\<img src=x onerror=alert(1)>"), "the hostile name is not shown as text");
    check(!document.querySelector("img"), "the hostile name became HTML");

    // Total and "fino a".
    box("npm-cache").click();
    check(total().endsWith("recuperabile: 3 GB"), total());
    box("cache-condivisa").click();
    check(total().endsWith("recuperabile: fino a 5 GB"), total());
    box("cache-condivisa").click();
    check(total().endsWith("recuperabile: 3 GB"), total());

    // Sorting keeps the selection.
    const paths = () => [...document.querySelector(".group").querySelectorAll(".item-head .path")].map((n) => n.textContent);
    const before = paths();
    check(before[0].endsWith("npm-cache"), "the largest item is not first");
    byId("sort").value = "asc";
    byId("sort").dispatchEvent(new Event("change"));
    check(paths().join() === before.reverse().join(), "the order did not change");
    check(box("npm-cache").checked, "sorting lost the selection");
    box("npm-cache").click();
    check(total() === "Nessuna proposta selezionata", total());

    row("npm-cache").querySelector("button").click();
    await wait(0);
    check(window.copiedText === "npm cache clean --force", "the command was not copied");

    // Cancelling keeps the last scan.
    byId("scan").click();
    check(visible("cancel") && visible("progress") && !visible("scan"), "the scan does not show its state");
    check(byId("progress-text").textContent === "Analisi: AppData", `progress: ${byId("progress-text").textContent}`);
    byId("cancel").click();
    await wait(1000);
    check(visible("scan") && !visible("progress") && visible("inventory"), "cancel did not restore the screen");

    // Deleting needs the confirmation.
    byId("delete-scans").click();
    byId("confirm-delete").querySelector("[value=no]").click();
    await wait(50);
    check(visible("inventory"), "deleted without confirmation");
    byId("delete-scans").click();
    byId("confirm-delete").querySelector("[value=yes]").click();
    await wait(50);
    check(visible("empty") && !visible("inventory") && !visible("total"), "deleting did not update the screen");
  };

  const HOSTILE = "<img src=x onerror=alert(1)>";
  const dialog = () => document.querySelector("dialog.action");
  const dialogButton = (index) => dialog().querySelectorAll(".actions button")[index];
  const calls = (name) => window.calls.filter(([called]) => called === name);
  const select = (...names) => names.forEach((name) => box(name).click());
  const press = (id) => byId(id).click();

  // A new window always starts from "Annulla" and shows names only as text.
  const opened = async (title) => {
    for (let i = 0; i < 100 && !dialog(); i++) await wait(20);
    await wait(500); // The window ignores a click that comes too early.
    check(dialog(), `no window: ${title}`);
    check(dialog().querySelector("h2").textContent.includes(title), `${dialog().querySelector("h2").textContent}, want ${title}`);
    check(document.activeElement === dialogButton(0) && dialogButton(0).textContent === "Annulla", "the focus is not on Annulla");
    check(!document.querySelector("img"), "a hostile name became HTML");
  };
  const confirm = async () => { dialogButton(1).click(); await wait(50); };
  const write = (name) => {
    dialog().querySelector("input").value = name;
    dialog().querySelector("input").dispatchEvent(new Event("input"));
  };
  const finished = async () => {
    for (let i = 0; i < 300 && visible("progress"); i++) await wait(20);
    check(!dialog(), "too many confirmations");
    check(visible("report") && !visible("progress") && visible("scan"), "the outcome is not shown");
    check(document.activeElement === byId("report"), "the focus is not on the outcome");
    return byId("report").innerText;
  };

  const actions = async () => {
    check(byId("clean").disabled && byId("delete").disabled, "there is an action without a selection");

    // A cache: one window. A double click does not start two actions.
    select("npm-cache");
    check(byId("clean").textContent === "Pulisci 1 cache (3 GB)", byId("clean").textContent);
    check(byId("delete").disabled, "a cache can be deleted");
    press("clean");
    press("clean");
    press("scan");
    check(visible("cancel") && byId("clean").disabled && !visible("scan"), "the check does not show its state");
    await opened("Pulisci 1 cache");
    check(calls("PreparePlan").length === 1, "a double click prepares two plans");
    check(dialog().innerText.includes("npm cache clean --force"), "the official command is not shown");
    const yes = dialogButton(1);
    yes.click();
    yes.click();
    await wait(50);
    press("clean");
    check(byId("progress-text").textContent.endsWith("npm-cache"), `progress: ${byId("progress-text").textContent}`);
    check((await finished()).includes("3 GB liberati"), "the freed space is not shown");
    check(calls("ExecutePlan").length === 1 && calls("PreparePlan").length === 1, "a double click starts two actions");
    check(row("npm-cache").innerText.includes("0 byte"), "the size was not updated");
    check(total() === "Nessuna proposta selezionata", total());

    // Cancelling, in any step, never executes. The selection stays.
    select("VecchioProgramma", "Finito");
    press("delete");
    byId("cancel").click();
    await wait(500);
    check(!dialog() && calls("CancelAction").length === 1, "the check was not cancelled");
    press("delete");
    await opened("Elimina 2 proposte");
    for (const text of ["definitiva: niente cestino", "Contenuto principale", "Voci contenute", "non verrà seguito", HOSTILE]) {
      check(dialog().innerText.includes(text), `missing in the window: ${text}`);
    }
    dialogButton(0).click();
    await wait(50);
    check(!dialog() && document.activeElement === byId("delete"), "Annulla does not go back");
    press("delete");
    await opened("Elimina 2 proposte");
    await confirm();
    await opened("Area delicata");
    dialog().dispatchEvent(new Event("close")); // What Esc causes.
    await wait(1000);
    check(calls("ExecutePlan").length === 1, "a cancelled action was executed");
    check(box("VecchioProgramma").checked && box("Finito").checked, "cancelling lost the selection");

    // A residue: one window after the selection.
    select("Finito");
    press("delete");
    await opened("Elimina 1 proposta");
    check(dialogButton(1).textContent === "Elimina per sempre", dialogButton(1).textContent);
    await confirm();
    await finished();
    check(!row("VecchioProgramma"), "a deleted item is still shown");

    // Everything together: each item follows its own confirmations.
    byId("sort").value = "asc";
    byId("sort").dispatchEvent(new Event("change"));
    select("in-uso", `cache\\${HOSTILE}`, "Temp", "cambiato", "Finito", `progetti\\${HOSTILE}`, "con spazi");
    check(byId("clean").textContent.startsWith("Pulisci 3 cache"), byId("clean").textContent);
    check(byId("delete").textContent.startsWith("Elimina 4 proposte"), byId("delete").textContent);
    press("delete");
    while (!dialog()) await wait(20);
    dialogButton(1).click(); // The second click of a double click.
    check(dialog(), "a click too early confirms");
    await opened("Elimina 3 proposte");
    check(dialog().innerText.includes("la cartella vuota resta"), "missing: the folder stays");
    check(dialog().innerText.includes("Ora contiene modifiche"), "the refusal is not in the window");
    check(!box("cambiato").checked, "a refused item is still selected");
    await confirm();
    for (const [index, name] of ["Finito", HOSTILE].entries()) {
      await opened(`cartella ${index + 1} di 2`);
      check(dialog().innerText.includes(name), "the name is not shown");
      for (const wrong of ["", name.toUpperCase(), `${name} `, name.slice(1)]) {
        write(wrong);
        check(dialogButton(1).disabled, `"${wrong}" is enough`);
        await confirm();
        check(dialog() && calls("ExecutePlan").length === 2, "confirmed with a wrong name");
      }
      write(name);
      check(!dialogButton(1).disabled, "the exact name is not enough");
      await confirm();
    }
    const deleted = await finished();
    check(deleted.includes("Ora contiene modifiche") && deleted.includes("Fatta"), deleted);
    const names = calls("ExecutePlan").at(-1)[2];
    check(names.map(({ path, name }) => path === `D:\\progetti\\${name}`).join() === "true,true", JSON.stringify(names));
    check(row("Temp") && row("cambiato") && !row("Finito"), "wrong items after the deletion");
    check(byId("sort").value === "asc", "the order was lost");
    const sizes = [...document.querySelector(".group").querySelectorAll(".path")].map((node) => node.textContent);
    check(sizes.findIndex((path) => path.endsWith("in-uso")) < sizes.findIndex((path) => path.endsWith("cache-condivisa")), "wrong order");

    // The caches stayed selected and need their own window.
    press("clean");
    await opened("Pulisci 3 cache");
    await confirm();
    const cleaned = await finished();
    for (const text of ["Fatta in parte: 2 file sono in uso", "non si restringe da solo", HOSTILE]) {
      check(cleaned.includes(text), `missing in the outcome: ${text}`);
    }

    // Cancelling during the action stops before the next item.
    select("cache-condivisa", "in-uso");
    press("clean");
    await opened("Pulisci 2 cache");
    await confirm();
    byId("cancel").click();
    check(byId("progress-text").textContent.includes("poi mi fermo"), "the stop is not shown");
    check((await finished()).includes("Non eseguita: Azione annullata."), "the skipped item is not shown");
    press("close-report");
    check(!visible("report"), "the outcome stays");

    // An installed program only opens the page of Windows.
    check([...document.querySelectorAll(".item button")].filter((b) => b.textContent === "Disinstalla da Windows").length === 1, "wrong uninstall buttons");
    row("Python312").querySelector("button").click();
    await wait(50);
    check(window.copiedText === "Python 3.12.4 (64-bit)" && calls("OpenInstalledApps").length === 1, "the page was not opened");
    check(row("Python312").innerText.includes("Nome copiato"), "no instructions");
    window.go.main.App.OpenInstalledApps = async () => { throw "aprila a mano"; };
    row("Python312").querySelector("button").click();
    await wait(50);
    check(row("Python312").innerText.includes("aprila a mano"), "the error is not shown");

    // A plan that does not match the selection is refused.
    const { PreparePlan } = window.go.main.App;
    window.go.main.App.PreparePlan = async (ids) => {
      const plan = await PreparePlan(ids);
      return { ...plan, items: plan.items.map((item) => ({ ...item, confirmations: null })) };
    };
    select("Temp");
    press("delete");
    await wait(500);
    check(!dialog() && byId("error").textContent.includes("non corrisponde"), "a wrong plan was accepted");
  };

  const oldScan = async () => {
    select("npm-cache", "Finito");
    check(byId("clean").disabled && byId("delete").disabled && visible("old-scan"), "an old scan allows the actions");
  };

  const prepareError = async () => {
    select("Finito");
    press("delete");
    await wait(500);
    check(!dialog() && visible("error") && byId("error").textContent.includes("il disco non risponde"), "missing error");
    check(visible("scan") && box("Finito").checked, "the error loses the selection");
  };

  const actionError = async () => {
    select("npm-cache");
    press("clean");
    await opened("Pulisci 1 cache");
    await confirm();
    check(visible("error") && byId("error").textContent.includes("il piano è scaduto"), "missing error");
    check(visible("scan") && row("npm-cache").innerText.includes("3 GB"), "the error changes the scan");
  };

  const empty = async () => {
    check(visible("empty") && !visible("inventory") && !visible("error"), "wrong empty state");
    byId("scan").click();
    check(!visible("empty"), "the empty state stays during a scan");
    await wait(5000);
    check(visible("inventory") && !visible("progress"), "the finished scan is not shown");
  };

  const loadError = async () => {
    check(visible("error") && byId("error").textContent.includes("il file non si può leggere"), "missing error");
    check(!visible("empty"), "an error is not an empty state");
    check(visible("scan"), "cannot scan after an error");
  };

  const scanError = async () => {
    byId("scan").click();
    await wait(3000);
    check(visible("error") && byId("error").textContent.includes("il disco non risponde"), "missing error");
    check(visible("inventory") && visible("scan"), "the error hides the last scan");
  };

  try {
    await wait(50);
    const state = new URLSearchParams(location.search).get("state");
    await { "all": allCases, "empty": empty, "load-error": loadError, "scan-error": scanError,
      "actions": actions, "old-scan": oldScan, "prepare-error": prepareError, "action-error": actionError }[state ?? "all"]();
    document.title = "PASS";
  } catch (error) {
    document.title = `FAIL ${error.message}`;
  }
})();
