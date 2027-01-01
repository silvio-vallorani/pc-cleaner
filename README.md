# PC Cleaner

## Compilare

Serve solo Go. Da WSL:

```bash
scripts/build.sh            # build/bin/pc-cleaner-dev.exe
scripts/build.sh --release  # build/bin/pc-cleaner.exe
```

La prima versione salva i dati in `%LOCALAPPDATA%\pc-cleaner-dev`, la seconda in `%LOCALAPPDATA%\pc-cleaner`. Per lo sviluppo usa sempre la prima.

Lo script usa la CLI di Wails nella versione scritta in `go.mod`, senza installarla. La prima compilazione scarica le dipendenze.

## Eseguire i test

```bash
go test ./...               # su Linux
GOOS=windows go test ./...  # su Windows, avviato da WSL
```

Il secondo comando serve per il codice che esiste solo su Windows.

Il test dell'interfaccia usa Chrome o Chromium e si salta se mancano.

## Vedere l'interfaccia senza compilare

```bash
go run ./internal/preview
```

Apri `http://localhost:8765` nel browser: mostra una scansione inventata, che non entra nell'`.exe`.
