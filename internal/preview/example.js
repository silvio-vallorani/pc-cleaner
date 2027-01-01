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
    ...fields,
  });

  const exampleScan = () => ({
    date: new Date().toISOString(),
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
        purpose: "Installazione di Python 3.12",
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

  let onProgress = () => {};
  let cancelled = false;
  const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

  window.runtime = {
    EventsOn: (_name, callback) => { onProgress = callback; },
    ClipboardSetText: async (text) => { window.copiedText = text; return true; },
  };

  window.go = { main: { App: {
    LastScan: async () => {
      if (state === "load-error") throw "il file non si può leggere";
      return state === "empty" ? null : exampleScan();
    },
    StartScan: async () => {
      cancelled = false;
      const steps = ["AppData", "agenti AI", "installazioni Python", "repository git", "WSL"];
      for (const [step, name] of steps.entries()) {
        onProgress({ step, steps: steps.length, message: `Analisi: ${name}` });
        await wait(800);
        if (cancelled) return null;
        if (state === "scan-error" && step === 1) throw "il disco non risponde";
      }
      return exampleScan();
    },
    CancelScan: async () => { cancelled = true; },
    DeleteSavedScans: async () => {},
  } } };
})();
