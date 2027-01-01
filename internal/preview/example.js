"use strict";

// Fake backend with an invented scan that covers every case of the interface.
(() => {
  const state = new URLSearchParams(location.search).get("state");
  const MB = 1024 ** 2;
  const GB = 1024 ** 3;

  const item = (fields) => ({
    area: "appdata",
    distribution: "",
    path: "",
    size: 0,
    purpose: "",
    modifiedAt: "2026-11-20T09:30:00Z",
    reason: "",
    knownCache: false,
    blockReasons: null, // Go writes an empty list as null.
    cleanupCommand: "",
    ignoredFiles: null,
    readState: "complete",
    sharedSize: false,
    keepFolder: false,
    programName: "",
    // The real backend decides this with Item.Action.
    action: !fields.reason || fields.blockReasons ? "" : fields.knownCache ? "clean" : "delete",
    ...fields,
  });

  const exampleScan = () => ({
    date: new Date().toISOString(),
    canAct: state !== "old-scan",
    warnings: ["La distribuzione \"Prova\" non ha risposto in tempo."],
    virtualDisks: [
      { distribution: "Ubuntu", path: "C:\\Users\\persona\\AppData\\Local\\wsl\\ubuntu\\ext4.vhdx", size: 40 * GB },
      { distribution: "docker-desktop", path: "C:\\Users\\persona\\AppData\\Local\\Docker\\wsl\\docker_data.vhdx", size: 12 * GB },
    ],
    items: [
      item({
        path: "C:\\Users\\persona\\AppData\\Local\\npm-cache", size: 3 * GB, knownCache: true,
        purpose: "Cache dei pacchetti scaricati da npm",
        reason: "npm la ricrea da solo quando serve.",
        cleanupCommand: "npm cache clean --force",
      }),
      item({
        path: "C:\\Users\\persona\\AppData\\Local\\cache-condivisa", size: 2 * GB, knownCache: true, sharedSize: true,
        purpose: "Cache di un gestore di pacchetti",
        reason: "Il programma la ricrea da solo.",
      }),
      item({
        path: "C:\\Users\\persona\\AppData\\Roaming\\VecchioProgramma", size: 700 * MB, readState: "partial",
        modifiedAt: "2023-02-01T09:30:00Z",
        purpose: "Dati di VecchioProgramma",
        reason: "VecchioProgramma non risulta più installato.",
      }),
      item({
        path: "C:\\Users\\persona\\AppData\\Local\\Riservata", readState: "unreadable",
        modifiedAt: "0001-01-01T00:00:00Z",
        purpose: "Dati di un programma installato",
      }),
      item({
        area: "agents", path: "C:\\Users\\persona\\.vecchio-agente", size: 450 * MB,
        purpose: "Conversazioni e impostazioni di un agente AI: potresti volerle tenere",
        reason: "L'agente non risulta più installato.",
      }),
      item({
        area: "python", path: "C:\\Users\\persona\\AppData\\Local\\Programs\\Python\\Python312", size: 900 * MB,
        purpose: "Installazione di Python 3.12", programName: "Python 3.12.4 (64-bit)",
      }),
      item({
        area: "repositories", path: "D:\\progetti\\bloccato", size: 5 * GB,
        purpose: "Repository git",
        reason: "È un repository git.",
        blockReasons: ["Contiene modifiche", "Contiene commit non inviati", "Contiene file ignorati"],
        ignoredFiles: [{ path: "build/", size: 4 * GB }, { path: ".env", size: 120 }],
      }),
      item({
        area: "repositories", path: "C:\\Users\\persona\\progetti\\pulito", size: 300 * MB,
        purpose: "Repository git",
        reason: "Il contenuto risulta già sul server remoto, secondo i dati locali.",
      }),
      item({
        area: "repositories", path: "D:\\progetti\\Finito", size: 200 * MB,
        purpose: "Repository git",
        reason: "Il contenuto risulta già sul server remoto, secondo i dati locali.",
      }),
      item({
        area: "repositories", path: "D:\\progetti\\<img src=x onerror=alert(1)>", size: 100 * MB,
        purpose: "Repository git",
        reason: "Il contenuto risulta già sul server remoto, secondo i dati locali.",
      }),
      item({
        area: "repositories", path: "C:\\Users\\persona\\progetti\\cambiato", size: 50 * MB,
        purpose: "Repository git",
        reason: "Il contenuto risulta già sul server remoto, secondo i dati locali.",
      }),
      item({
        path: "C:\\Users\\persona\\AppData\\Local\\Temp", size: 600 * MB, keepFolder: true,
        purpose: "File temporanei",
        reason: "I programmi non li usano più dopo la chiusura.",
      }),
      item({
        path: "C:\\Users\\persona\\AppData\\Local\\in-uso", size: 400 * MB, knownCache: true,
        purpose: "Cache di un programma aperto",
        reason: "Il programma la ricrea da solo.",
      }),
      item({
        path: "C:\\Users\\persona\\AppData\\Local\\cache\\<img src=x onerror=alert(1)>", size: 80 * MB, knownCache: true,
        purpose: "Cache con un nome ostile",
        reason: "Il programma la ricrea da solo.",
      }),
      item({
        area: "wsl", distribution: "Ubuntu", path: "/home/persona/.cache/con spazi\ne a capo", size: 1.5 * GB, knownCache: true,
        purpose: "Cache di un programma Linux",
        reason: "Il programma la ricrea da solo.",
      }),
      item({
        area: "appdata", path: "C:\\Users\\persona\\AppData\\Local\\<img src=x onerror=alert(1)>", size: 6 * GB,
      }),
      item({
        area: "wsl", distribution: "Ubuntu", path: "/opt/sconosciuta", size: 2 * GB,
      }),
    ],
  });

  const onProgress = {};
  let cancelled = false;
  let current = state === "empty" ? null : exampleScan();
  let plan = null;
  window.calls = []; // For the test: what the interface asked to the backend.

  const idOf = ({ area, distribution, path }) => ({ area, distribution, path });
  const same = (a, b) => a.area === b.area && a.distribution === b.distribution && a.path === b.path;
  const planItem = (item) => {
    const sensitive = item.action === "delete" && item.path.startsWith("D:");
    return {
      ...idOf(item),
      action: item.action,
      purpose: item.purpose,
      size: item.size,
      sharedSize: item.sharedSize,
      keepFolder: item.keepFolder,
      command: item.cleanupCommand,
      contents: [{ path: "dati", size: item.size * 0.75 }, { path: "<img src=x onerror=alert(1)>", size: item.size * 0.25 }],
      inner: item.path.endsWith("VecchioProgramma") ? [{ path: `${item.path}\\cache`, size: 10 * MB }] : null,
      warnings: item.path.endsWith("Finito") ? ["Contiene anche un collegamento, che non verrà seguito."] : null,
      skip: null,
      confirmations: ["selection", item.action === "clean" ? "summary" : "contents", ...(sensitive ? ["name"] : [])],
      requiredName: sensitive ? item.path.split("\\").pop() : "",
    };
  };
  const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

  window.runtime = {
    EventsOn: (name, callback) => { onProgress[name] = callback; },
    ClipboardSetText: async (text) => { window.copiedText = text; return true; },
  };

  window.go = { main: { App: {
    LastScan: async () => {
      if (state === "load-error") throw "il file non si può leggere";
      return current;
    },
    StartScan: async () => {
      cancelled = false;
      const steps = ["AppData", "agenti AI", "installazioni Python", "repository git", "WSL"];
      for (const [step, name] of steps.entries()) {
        onProgress["scan:progress"]({ step, steps: steps.length, message: `Analisi: ${name}` });
        await wait(800);
        if (cancelled) return null;
        if (state === "scan-error" && step === 1) throw "il disco non risponde";
      }
      current = exampleScan();
      return current;
    },
    CancelScan: async () => { cancelled = true; },
    DeleteSavedScans: async () => { current = null; },

    PreparePlan: async (ids) => {
      window.calls.push(["PreparePlan", ids]);
      cancelled = false;
      await wait(300);
      if (cancelled) return null;
      if (state === "prepare-error") throw "il disco non risponde";
      const chosen = ids.map((id) => current.items.find((item) => same(item, id)));
      const changed = (item) => item.path.endsWith("cambiato");
      plan = {
        code: `piano-${window.calls.length}`,
        expiresAt: new Date(Date.now() + 5 * 60000).toISOString(),
        items: chosen.filter((item) => !changed(item)).map(planItem),
        refused: chosen.filter(changed).map((item) => ({ ...idOf(item), reason: "Ora contiene modifiche <img src=x onerror=alert(1)>" })),
      };
      return plan;
    },
    ExecutePlan: async (code, names) => {
      window.calls.push(["ExecutePlan", code, names]);
      cancelled = false;
      if (state === "action-error" || code !== plan?.code) throw "il piano è scaduto";
      const { items } = plan;
      plan = null;
      const outcomes = [];
      for (const [step, item] of items.entries()) {
        const outcome = { ...idOf(item), action: item.action, state: "done", freed: item.size, reason: "" };
        outcomes.push(outcome);
        if (cancelled) {
          Object.assign(outcome, { state: "notDone", freed: 0, reason: "Azione annullata." });
          continue;
        }
        onProgress["action:progress"]({ step, steps: items.length, message: item.path });
        await wait(800);
        if (item.path.endsWith("in-uso")) {
          Object.assign(outcome, { state: "partial", freed: item.size / 2, reason: "2 file sono in uso." });
        }
      }
      const outcomeOf = (item) => outcomes.find((outcome) => same(outcome, item));
      const left = (item) => item.action === "clean" || item.keepFolder || outcomeOf(item)?.state !== "done";
      current = {
        ...current,
        items: current.items.filter(left).map((item) => ({ ...item, size: item.size - (outcomeOf(item)?.freed ?? 0) })),
      };
      return { outcomes, freed: outcomes.reduce((sum, { freed }) => sum + freed, 0), warnings: null, scan: current };
    },
    CancelAction: async () => { window.calls.push(["CancelAction"]); cancelled = true; },
    OpenInstalledApps: async () => { window.calls.push(["OpenInstalledApps"]); },
  } } };
})();
