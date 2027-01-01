"use strict";

// Runs inside the page, after main.js. The Go test reads the title at the end.
(async () => {
  const check = (condition, message) => { if (!condition) throw new Error(message); };
  const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
  const byId = (id) => document.getElementById(id);
  const total = () => byId("total-text").textContent;
  const row = (text) => [...document.querySelectorAll(".item")].find((node) =>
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
    check(!/elimina$/im.test([...document.querySelectorAll("button")].map((b) => b.textContent).join("\n")),
      "there is a delete button");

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
    for (const name of ["<img", "sconosciuta", "Python312"]) check(!box(name), `${name} has a checkbox`);

    // Folder names stay text.
    check(row("<img src=x onerror=alert(1)>"), "the hostile name is not shown as text");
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
    check(byId("progress-text").textContent === "Analisi: AppData", "the progress is not shown");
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
    await { "all": allCases, "empty": empty, "load-error": loadError, "scan-error": scanError }[state ?? "all"]();
    document.title = "PASS";
  } catch (error) {
    document.title = `FAIL ${error.message}`;
  }
})();
