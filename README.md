# PC Cleaner

Mostra che cosa occupa un PC con Windows 11 e aiuta a decidere che cosa eliminare: cache e residui in AppData, dati di agenti AI, installazioni Python, repository git e distribuzioni WSL.

La scansione è in sola lettura. Pulire ed eliminare sono azioni separate, con le loro conferme: le regole sono in [docs/azioni.md](docs/azioni.md). La decisione è sempre della persona. L'ambito della scansione è in [docs/mvp.md](docs/mvp.md), i termini in [GLOSSARY.md](GLOSSARY.md).

## Usarlo

È un solo file, `pc-cleaner.exe`: si copia dove si vuole e si apre con un doppio clic, senza installazione e senza diritti di amministratore.

- **Avviso di Windows:** l'`.exe` non è firmato, quindi al primo avvio Windows può mostrare "PC protetto da Windows". Per aprirlo scegli "Ulteriori informazioni" e poi "Esegui comunque", ma solo se l'hai compilato tu o sai da dove arriva.
- **Scansione:** parte solo premendo "Scansiona" e può durare alcuni minuti. Avvia le distribuzioni WSL spente, tranne quelle interne di Docker.
- **Repository git:** serve git, su Windows e in WSL. Senza, i repository si vedono ma restano bloccati. Il controllo usa solo i dati locali, senza rete.
- **WSL:** nella distribuzione serve GNU `find`, già presente in Ubuntu e Debian.

## Pulire, eliminare, disinstallare

Si parte dall'ultima scansione: si selezionano le proposte e si preme un pulsante. Le proposte bloccate non si possono selezionare.

- **Pulire** vale per le cache note, che i programmi ricreano. Usa il comando ufficiale della cache oppure svuota la cartella. Chiede una conferma.
- **Eliminare** vale per le altre proposte. **È definitivo: niente cestino.** Dopo la selezione, una finestra mostra contenuto e avvisi e chiede conferma. Sul disco D bisogna anche scrivere a mano il nome di ogni cartella.
- **Disinstalla da Windows** apre la pagina "App installate" e copia il nome del programma. Il tool non rimuove nulla.

Prima di agire il tool ricontrolla ogni voce, e non tocca quelle che non sono più come nella scansione. Alla fine mostra lo spazio liberato davvero. Le regole complete e i limiti sono in [docs/azioni.md](docs/azioni.md).

## Dove salva i dati

Tutto sta in `%LOCALAPPDATA%\pc-cleaner`:

- un file `scan-<data>.json` per ogni scansione, che contiene i percorsi trovati sul PC;
- `usage-dates.txt`, con le sole date in cui è stata fatta una scansione;
- `WebView2`, i dati tecnici della finestra.

"Cancella scansioni salvate" cancella solo i file delle scansioni. Le date di utilizzo restano.

## Compilare

Serve solo Go. Da WSL:

```bash
scripts/build.sh            # build/bin/pc-cleaner-dev.exe
scripts/build.sh --release  # build/bin/pc-cleaner.exe
```

La prima versione salva i dati in `%LOCALAPPDATA%\pc-cleaner-dev`, la seconda in `%LOCALAPPDATA%\pc-cleaner`. Per lo sviluppo usa sempre la prima: può agire solo dentro cartelle di prova, mai sul resto del PC.

Lo script usa la CLI di Wails nella versione scritta in `go.mod`, senza installarla. La prima compilazione scarica le dipendenze.

## Eseguire i test

```bash
go test ./...               # su Linux
GOOS=windows go test ./...  # su Windows, avviato da WSL
```

Il secondo comando serve per il codice che esiste solo su Windows. Alcuni test creano cartelle finte, con un nome che inizia con `pc-cleaner-test-`, nella cartella temporanea e nella home di una distribuzione WSL: cancellano solo quelle.

Il test dell'interfaccia usa Chrome o Chromium e si salta se mancano.

## Vedere l'interfaccia senza compilare

```bash
go run ./internal/preview
```

Apri `http://localhost:8765` nel browser: mostra una scansione inventata, che non entra nell'`.exe`.
