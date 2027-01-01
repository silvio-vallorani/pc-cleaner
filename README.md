# Iniziare un nuovo progetto con cicoria e Claude Code

Aggiornata al 31 dicembre 2026.

## Il percorso in breve

Prima si mette alla prova l'idea, poi si verifica con persone vere, e solo dopo si costruisce con più agenti.

1. Installa gli strumenti, poi crea un repository dedicato al progetto e aprilo in cicoria.
2. Fatti interrogare sull'idea con `/grill-with-docs`, rispondendo anche a voce.
3. Salva decisioni e ipotesi in `docs/validation.md`.
4. Verifica fuori da Claude l'ipotesi più rischiosa.
5. Se l'idea regge, definisci l'MVP con una seconda sessione di `/grill-with-docs`.
6. Dividi l'MVP in ticket con shortribs e falli eseguire agli agenti.

| Strumento | A cosa serve | Quando |
| --- | --- | --- |
| [git](https://git-scm.com) | Registra la storia del progetto | Sempre, obbligatorio |
| [gh](https://cli.github.com) | Crea il repository e le pull request su GitHub | Sempre, obbligatorio |
| [GitButler](https://gitbutler.com) (`but`) | Gestisce branch e commit di più agenti | Sempre, obbligatorio |
| [cicoria](https://simonevellei.com/cicoria/docs.html) | Tiene più sessioni di agenti in un solo terminale | Sempre |
| [grill-with-docs](https://github.com/mattpocock/skills) | Ti intervista su un piano e scrive glossario e decisioni | Idea e MVP |
| [tinyasr-mic](https://simonevellei.com/tinyasr-mic) | Trascrive la voce in locale | Risposte lunghe |
| [shortribs](https://simonevellei.com/shortribs/docs.html) | Bacheca di ticket condivisa tra agenti | Costruzione, con due o più agenti |
| [ponytail](https://github.com/DietrichGebert/ponytail) | Fa scrivere a Claude solo il codice necessario | Sempre |
| [caveman](https://github.com/JuliusBrussee/caveman) | Accorcia le risposte di Claude | Sempre |
| [mcpocus](https://github.com/henomis/mcpocus) | Riduce i dati MCP che entrano nella conversazione | Server MCP con molti dati |

## Preparazione, una volta sola

Nessuno script copre questa sezione: esegui i comandi a mano. Si parte da zero. Segui i passaggi nell'ordine. mcpocus è facoltativo e ha una [sezione a parte](#ridurre-il-contesto-mcp-con-mcpocus).

Ti servono:

- Ubuntu 22.04 o successivo, su Linux oppure in Windows con WSL2;
- un account [GitHub](https://github.com/signup);
- un account Claude con accesso a Claude Code;
- un microfono, solo se vuoi dettare.

Se usi Windows e non hai WSL, apri PowerShell come amministratore, esegui `wsl --install` e riavvia il PC. Poi apri Ubuntu: tutti i comandi della guida vanno eseguiti lì.

### Installare gli strumenti

Inizia dai pacchetti di sistema, da GitButler e da Claude Code:

```bash
sudo apt update
sudo apt install git gh curl jq libasound2-plugins
curl -fsSL https://gitbutler.com/install.sh | sh
curl -fsSL https://claude.ai/install.sh | bash
```

Aggiungi `~/.local/bin` al `PATH`, perché molti di questi strumenti si installano lì:

```bash
echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.bashrc
source ~/.bashrc
```

Imposta la tua identità in git e accedi a GitHub e a Claude:

```bash
git config --global user.name "Nome Cognome"
git config --global user.email "nome@example.com"
gh auth login
claude
```

Completa l'accesso a Claude Code nel browser, poi esci con `/exit`. Controlla l'installazione con `git --version`, `gh auth status`, `but --version` e `claude --version`.

Infine installa gli altri strumenti:

```bash
curl -fsSL https://simonevellei.com/cicoria/install.sh | sh
curl -fsSL https://simonevellei.com/shortribs/install.sh | sh
curl -fsSL https://raw.githubusercontent.com/henomis/tinyasr-mic/main/install.sh | sh
tinyasr-mic setup it en
```

`grill-with-docs` ha bisogno anche di `grilling` e `domain-modeling`: da sola non funziona.

```bash
git clone --depth 1 https://github.com/mattpocock/skills /tmp/mp-skills
mkdir -p ~/.claude/skills
cp -r /tmp/mp-skills/skills/engineering/{grill-with-docs,domain-modeling} /tmp/mp-skills/skills/productivity/grilling ~/.claude/skills/
```

### Microfono in WSL

Salta questo passaggio se usi Linux senza WSL. WSL2 non vede il microfono come hardware, ma WSLg lo espone tramite PulseAudio: il pacchetto `libasound2-plugins`, già installato, collega a quel server ALSA, usato da tinyasr-mic.

```bash
cat > ~/.asoundrc <<'EOF'
pcm.!default {
    type pulse
    server "unix:/mnt/wslg/PulseServer"
}
ctl.!default {
    type pulse
    server "unix:/mnt/wslg/PulseServer"
}
EOF
tinyasr-mic --max-seconds 10 it
```

Il comando sovrascrive un eventuale `~/.asoundrc` esistente e cambia l'audio predefinito di tutti i programmi ALSA in WSL.

### Avviso sonoro per iniziare a parlare

tinyasr-mic non segnala quando inizia ad ascoltare. Il comando `listen` avvia l'ascolto e un secondo dopo fa suonare un bip: parla dopo il bip. In WSL il suono passa da Windows, altrove dal terminale.

```bash
mkdir -p ~/.local/bin
cat > ~/.local/bin/listen <<'EOF'
#!/usr/bin/env bash
# Usage: listen [seconds] [language...]
seconds=${1:-15}
shift
[ $# -gt 0 ] || set -- it
# 4 extra seconds: the beep plays after listening starts
tinyasr-mic --max-seconds $((seconds + 4)) "$@" &
pid=$!
sleep 1
/mnt/c/Windows/System32/WindowsPowerShell/v1.0/powershell.exe -NoProfile -Command '[console]::beep(880,300)' </dev/null >/dev/null 2>&1 || printf '\a' >&2
wait "$pid"
EOF
chmod +x ~/.local/bin/listen
listen 5
```

Per far capire "ascoltami" a Claude Code in ogni sessione, aggiungi la regola alle istruzioni globali:

```bash
cat >> ~/.claude/CLAUDE.md <<'EOF'

## Dictation

When I write "ascoltami N secondi" or "listen for N seconds", run `listen N` with a timeout of at least N + 30 seconds. Treat the transcript as a message from me. If it is empty, tell me.
EOF
```

La regola vale dalle sessioni aperte dopo la modifica. Se non senti il bip, controlla volume e uscita audio di Windows, o l'avviso sonoro del terminale su Linux.

### git, gh e GitButler in Claude Code

Collega GitButler a Claude Code:

```bash
but agent setup
```

La procedura guidata installa la skill `gitbutler` e scrive le regole di lavoro per gli agenti. Scegli Claude Code e l'installazione globale, così valgono in ogni progetto. Poi riavvia le sessioni aperte.

| Strumento | Cosa usa Claude Code |
| --- | --- |
| GitButler | Skill `gitbutler` e regole globali: Claude usa `but` per branch, commit e push |
| git | Nessuna aggiunta: Claude lo esegue dal terminale quando `but` non basta |
| gh | Nessuna aggiunta: Claude lo esegue dal terminale con il tuo accesso, per issue, pull request e CI |

Due plugin ufficiali sembrano adatti, ma qui non servono:

- **`commit-commands`:** i suoi comandi usano `git commit` e `git push`, in contrasto con le regole di GitButler.
- **`github`:** collega il server MCP di GitHub, che per l'uso normale ripete ciò che fa `gh`. Se ti serve per letture in serie, segui l'[esempio in doppia versione](#esempio-github-in-doppia-versione).

### Collegare shortribs

```bash
claude mcp add --scope user shortribs -- shortribs mcp
```

Con `--scope user` vale per tutti i progetti e i worktree. Le sessioni di Claude Code già aperte vanno riavviate.

### Ponytail e caveman in ogni progetto

Sono due plugin di Claude Code con compiti diversi: [ponytail](https://github.com/DietrichGebert/ponytail) riduce il codice scritto, [caveman](https://github.com/JuliusBrussee/caveman) accorcia le risposte. Installali così:

```bash
claude plugin marketplace add DietrichGebert/ponytail
claude plugin install ponytail@ponytail --scope user
claude plugin marketplace add JuliusBrussee/caveman
claude plugin install caveman@caveman --scope user
```

Con `--scope user` partono da soli in ogni nuovo progetto e passano le loro regole anche ai subagenti. Non devi richiamarli.

| Quando | Comando |
| --- | --- |
| Prima di unire un branch | `/ponytail-review` |
| Vuoi meno o più rigore sul codice | `/ponytail lite`, `/ponytail full`, `/ponytail ultra` |
| Durante l'intervista vuoi spiegazioni complete | `stop caveman`, poi `/caveman` per riattivarlo |

### Scrittura chiara per Claude e i suoi agenti

La regola si ispira ai quattro principi della [ISO 24495-1:2023](https://www.iso.org/standard/78907.html): il lettore trova ciò che gli serve, lo individua subito, lo capisce e lo può usare. Vale per l'italiano e per l'inglese.

Primo passo: scrivi la regola. Claude Code carica i file in `~/.claude/rules/` in ogni progetto.

```bash
mkdir -p ~/.claude/rules
cat > ~/.claude/rules/plain-writing.md <<'EOF'
## Plain writing (ISO 24495-1:2023 principles)

Applies to all text meant for people, in Italian and in English: replies,
documents, comments, commits, tickets, error messages and subagent reports.
Do not change code, commands, logs or quotations.

1. Relevant: identify who reads and what they must do. Remove the rest.
2. Findable: put the conclusion first. Use descriptive headings, and lists
   for parallel items.
3. Understandable: one idea per sentence, normally 20 words or fewer. Use
   common words, active verbs and one term per concept. Explain acronyms and
   technical terms the reader may not know.
4. Usable: state actions, conditions, risks and the next step. Reread the
   text as if you were the reader.

In English: use plain verbs, active voice and "you". Avoid noun strings,
idioms and Latinate wording. "Use", not "utilise"; "to", not "in order to".

In Italian:
- Evita burocratese, nominalizzazioni e anglicismi inutili.
- Scrivi "verifica il file", non "procedere alla verifica del file".

Write in the reader's language. Accuracy comes before brevity.
If caveman is active, cut the filler but write complete sentences.
Never claim that a text conforms to ISO or is ISO certified.
EOF
```

Secondo passo: passa la regola ai subagenti. Serve perché alcuni, come Explore e Plan, partono senza le istruzioni globali. Esegui questo blocco una volta sola: ogni esecuzione aggiunge un hook.

```bash
[ -f ~/.claude/settings.json ] || echo '{}' > ~/.claude/settings.json
cp ~/.claude/settings.json ~/.claude/settings.json.bak
jq '.hooks.SubagentStart += [{"hooks": [{"type": "command", "command":
  "jq -Rs \"{hookSpecificOutput: {hookEventName: \\\"SubagentStart\\\", additionalContext: .}}\" ~/.claude/rules/plain-writing.md"}]}]' \
  ~/.claude/settings.json.bak > ~/.claude/settings.json
```

Riavvia le sessioni aperte. L'unica eccezione è il subagente `web-fetch`, che ignora gli hook personali: il suo rapporto arriva comunque a Claude, che applica la regola quando ti risponde.

## Coperto dagli script

Qui trovi tutto ciò che `bootstrap.sh` fa al posto tuo. Il resto della guida va fatto a mano.

### Creare il progetto

Ogni progetto ha bisogno di un **repository dedicato**, in locale e su GitHub. Non metterlo in una sottocartella di un altro repository: bacheca, branch e pull request si mescolerebbero.

Il repository deve avere almeno un commit e un remoto. shortribs salva la bacheca nella cartella git, i worktree partono da un commit e GitButler usa il branch principale del remoto come base.

Il modo più rapido è lo script [`bootstrap.sh`](bootstrap.sh). Dalla cartella di questa guida esegui:

```bash
./bootstrap.sh
```

Lo script chiede link del repository, cartella locale, nome ed e-mail del committer. Se il repository non esiste o è vuoto, chiede anche il titolo; se deve crearlo, chiede la visibilità. Prima di modificare qualcosa mostra un riepilogo e aspetta la tua conferma. Nome ed e-mail valgono solo per quel progetto.

Dopo la conferma, lo script:

1. crea il repository su GitHub, se non esiste;
2. lo clona nella cartella scelta;
3. imposta nome ed e-mail del committer;
4. fa il primo commit e il push su `main`, se il repository è vuoto;
5. imposta il branch di base di GitButler.

Si ferma se la cartella non è vuota o si trova dentro un altro repository.

### Gli stessi passaggi a mano

Ti servono solo se non usi lo script. L'identità del committer qui è quella globale di git.

```bash
mkdir -p ~/projects/nome-progetto && cd ~/projects/nome-progetto
git init -b main
echo "# Nome progetto" > README.md
git add README.md && git commit -m "Initial commit"
gh repo create nome-progetto --private --source . --push
but status
cicoria
```

`gh repo create` crea il repository privato su GitHub e carica il primo commit. Se `but status` risponde "No target branch is configured", esegui `but config target origin/main`.

In WSL tieni il progetto nel file system di Linux, non sotto `/mnt/c`, dove git è lento.

## Pratiche di lavoro da adottare

Nessuno script applica queste pratiche: dipendono da te e dai messaggi che mandi agli agenti.

### Lavorare in cicoria

Apri cicoria dalla cartella del progetto con `cicoria`. cicoria apre una sessione con l'agente predefinito, Claude Code: quello che scrivi va a lui.

Per parlare a cicoria premi `ctrl+a`, poi un tasto:

| Tasto | Azione |
| --- | --- |
| `c` | Nuova sessione |
| `a` | Vai alla prossima sessione che ti aspetta |
| `1`-`9` | Vai a una sessione |
| `d` | Apri il diff del file selezionato |
| `m` | Metti in coda un messaggio per l'agente |
| `o` | Elenca i worktree |
| `?` | Tutti i tasti |

### Validare l'idea

`/grill-with-docs` mette alla prova il ragionamento, non la domanda di mercato. Serve a scoprire quali ipotesi verificare con utenti o dati reali.

#### 1. Avvia l'intervista

```text
/grill-with-docs Voglio validare un'idea prima di costruire qualsiasi cosa.
Idea: <una frase>
Per chi: <chi ha il problema>
Oggi usano: <alternativa attuale>
So già che: <prove, oppure "ancora niente">
Vincoli: <tempo, budget, competenze>
Interrogami su problema, utenti, alternative, disponibilità a pagare e
ipotesi più rischiose. Niente architettura né tecnologie per ora.
Sfidami, e consigliami di abbandonare l'idea se è debole.
```

#### 2. Rispondi per numero

Esempio: `Q1 sì, Q2 no perché..., Q3 non lo so`. Un "sì" accetta la risposta consigliata. Meglio "non lo so" che tirare a indovinare: ogni dubbio è un'ipotesi da verificare.

#### 3. Usa la voce per le risposte lunghe

- **Tramite Claude:** scrivi `ascoltami 30 secondi` e parla dopo il bip.
- **Da solo:** scrivi `! listen 30` nel prompt di Claude Code e parla dopo il bip. La trascrizione entra nella conversazione.

Di' il numero della domanda a parole: "domanda uno sì, domanda due no perché...". Ricontrolla nomi di file, comandi e termini inglesi, che possono uscire sbagliati.

#### 4. Salva il risultato prima di chiudere

La skill scrive solo i termini in `GLOSSARY.md` e le decisioni importanti in `docs/adr/`. Il resto rimane nella chat, quindi chiedi:

```text
Scrivi docs/validation.md: decisioni prese, ipotesi ordinate per rischio,
il test più economico per ciascuna e la soglia per proseguire o abbandonare.
```

#### 5. Fai il test più rischioso

Fallo fuori da Claude: interviste, una landing page, una prevendita o il servizio svolto a mano. Se il risultato non raggiunge la soglia, fermati o cambia idea.

#### 6. Definisci l'MVP

Se l'idea regge, apri una nuova sessione:

```text
/grill-with-docs Leggi docs/validation.md. Risultati dei test: <risultati>.
Ora interrogami su cosa includere nell'MVP.
```

Alla fine chiedi: `Scrivi docs/mvp.md con ambito, esclusioni e criteri di accettazione.` Poi fai il commit di questi file: un worktree nuovo contiene solo ciò che git traccia.

### Costruire con shortribs

shortribs conviene da due agenti in su. Con uno solo basta chiedere a Claude di realizzare `docs/mvp.md`.

1. **Pianifica.** In una sessione scrivi: `Leggi docs/mvp.md. Crea la bacheca shortribs "mvp" e dividi il lavoro in ticket, con blocchi dove conta l'ordine. Non iniziare a lavorare.`
2. **Controlla il piano.** Esegui `! shortribs ticket list --board mvp` e correggi i ticket prima di partire.
3. **Apri una sessione per agente.** Premi `ctrl+a c`. Se un'altra sessione lavora già in quella cartella, cicoria propone un worktree: rispondi `y`.
4. **Assegna un nome diverso a ogni agente** e mandagli il messaggio qui sotto.
5. **Segui il lavoro.** Con `ctrl+a a` vai da chi ti aspetta, con `ctrl+a d` leggi i diff.
6. **Rivedi e unisci i branch.** Il lavoro è finito quando ready, blocked e claimed sono tutti a 0. shortribs non controlla la qualità e cicoria non unisce i branch: tocca a te, o a un agente a cui lo chiedi.

Messaggio per ogni agente, cambiando il nome:

```text
Sei impl-1. Lavora su un branch tuo. Prendi il prossimo ticket della bacheca
shortribs mvp. Se dipende da altri ticket, integra prima i loro commit.
Completa il ticket, esegui i test, fai il commit e chiudilo indicando branch
e commit nella resolution. Dopo ogni chiusura libera SEMPRE la memoria
temporanea usata per quel ticket: ferma i processi che hai avviato ed elimina
i file temporanei che hai creato, in /tmp e nella tua cartella scratchpad.
Non toccare file o processi di altri agenti. Solo dopo passa al ticket
successivo. Ripeti finché non ci sono ticket pronti.
```

Un agente si ferma anche quando i ticket rimasti sono bloccati. Quando si sbloccano, digli di riprendere.

#### Regola: ticket chiuso, memoria temporanea liberata

Vale sempre, anche per l'ultimo ticket. Spesso `/tmp` sta in RAM ed è condivisa tra gli agenti: se si riempie, i comandi di tutti falliscono con "No space left on device". Controlla lo spazio con `df -h /tmp`. Prima di chiudere il ticket, sposta nel repository i file da conservare.

## Ridurre il contesto MCP con mcpocus

[mcpocus](https://github.com/henomis/mcpocus) sta davanti a uno o più server MCP e li espone con due soli tool:

- `search` trova i tool e ne restituisce i tipi TypeScript.
- `execute` esegue uno script JavaScript che li chiama. A Claude tornano solo il valore finale e i log.

Il vantaggio principale sono i **risultati intermedi**, che restano fuori dalla conversazione. Le definizioni dei tool contano meno, perché Claude Code all'avvio carica già solo i nomi e legge il resto quando serve.

### I dati

Misure del 31 dicembre 2026 con mcpocus v0.0.8. Come stima grezza, 4 byte valgono circa un token.

| Misura | Diretto | Con mcpocus |
| --- | --- | --- |
| Definizioni di GitHub in sola lettura | 28 tool, 74.071 byte | 2 tool, 1.598 byte |
| Definizioni di shortribs | 10 tool, 11.344 byte | 2 tool, 1.598 byte |
| Contare i file "open" tra 40 JSON da 2 KB | 40 risultati, circa 167.000 byte | circa 2.500 byte, più lo script |
| Una `search` generica su GitHub ("list issues") | non serve | 17.372 byte |
| Una `search` con il nome esatto ("list_issues") | non serve | 2.917 byte |

Le ultime due righe sono il costo da recuperare: per una chiamata sola, mcpocus può consumare più del server diretto.

### Quali server metterci dietro

| Server | Scelta | Perché |
| --- | --- | --- |
| GitHub, Sentry, Jira e altre API con molti dati | **Doppia versione** | Letture in serie e filtri con mcpocus, azioni singole e scritture dirette |
| API di sola lettura con risposte JSON lunghe | **Solo mcpocus** | Quasi sempre serve una parte piccola dei dati |
| shortribs | **Solo diretto** | Poche chiamate per volta, che cambiano lo stato della bacheca |
| Context7 e altra documentazione | **Solo diretto** | Ha due tool e Claude deve leggere il testo restituito |
| Playwright e altri browser | **Solo diretto** | Ogni passo dipende dal precedente, mcpocus scarta le immagini e due versioni aprirebbero due browser |
| Connettori claude.ai (Gmail, Drive, Notion) | **Solo diretto** | L'accesso passa da claude.ai, mentre mcpocus accetta solo header fissi |
| Filesystem | **Nessuno dei due** | Claude Code legge già i file e può usare script |

La doppia versione conviene per tre motivi:

- **Permessi:** con il server diretto approvi ogni tool per nome. Con mcpocus approvi solo `execute`, che può chiamarli tutti.
- **Costo:** le chiamate singole evitano `search`, quelle in serie evitano i risultati intermedi.
- **Contenuti:** immagini, audio e risorse arrivano solo dal server diretto.

La versione dietro mcpocus deve essere in **sola lettura**. Se uno script fallisce a metà, le chiamate già fatte non vengono annullate.

Evita la doppia versione per i server che tengono uno stato in memoria: ogni versione avvia un processo separato, quindi non lo condividono.

### Installare mcpocus

```bash
GOBIN=~/.local/bin go install github.com/henomis/mcpocus/cmd/mcpocus@v0.1.0
mcpocus -version
```

Serve Go 1.26 o successivo. Senza Go, scarica il programma dalle [release](https://github.com/henomis/mcpocus/releases).

### Esempio: GitHub in doppia versione

Se per GitHub ti basta il comando `gh`, non aggiungere nessun server. Altrimenti installa [Docker](https://docs.docker.com/engine/install/) e crea un comando che avvia il server ufficiale. Il token viene letto da `gh` a ogni avvio, quindi non finisce nella configurazione.

```bash
cat > ~/.local/bin/github-mcp <<'EOF'
#!/usr/bin/env bash
# Usage: github-mcp [server options, for example --read-only]
GITHUB_PERSONAL_ACCESS_TOKEN=$(gh auth token) || exit 1
export GITHUB_PERSONAL_ACCESS_TOKEN
exec docker run -i --rm -e GITHUB_PERSONAL_ACCESS_TOKEN \
  ghcr.io/github/github-mcp-server stdio "$@"
EOF
chmod +x ~/.local/bin/github-mcp
docker pull ghcr.io/github/github-mcp-server

claude mcp add --scope user github -- github-mcp
claude mcp add --scope user github-ocus -- mcpocus \
  -instructions "Read-only. Use it for bulk reads or to filter and aggregate data. For a single call or a write, use the github server." \
  github-mcp --read-only
```

Il server ha gli stessi permessi del tuo accesso `gh`. Ogni sessione di Claude Code avvia due container: se non usi GitHub in un progetto, disattivali da `/mcp`.

Per unire dati di più server nello stesso script, mettili dietro un solo mcpocus con `-upstream 'prefisso_=comando'`. Attenzione ai token: `-header` invia lo stesso header a **tutti** i server HTTP collegati. Usa un mcpocus separato per ogni server che richiede un token.

### La skill che sceglie

La skill applica soglie esplicite, nell'ordine. Le soglie sono un punto di partenza ricavato dalle misure qui sopra: correggile con i tuoi dati.

```bash
mkdir -p ~/.claude/skills/choose-mcp
cat > ~/.claude/skills/choose-mcp/SKILL.md <<'EOF'
---
name: choose-mcp
description: Chooses between the direct version of an MCP server and the one behind mcpocus (name-ocus). Use before calling an MCP server that has both versions, such as github and github-ocus, especially for bulk reads, filters, counts and comparisons.
---

# Choose between the direct server and mcpocus

## Available servers

| Direct | With mcpocus | Notes |
| --- | --- | --- |
| github | github-ocus | ocus is read-only |

If a server is not in the table, use the version you find.

## Decision

Apply the first rule that is true:

1. The operation writes, changes or deletes: **direct**.
2. You need images, audio or resources: **direct**.
3. You must read all the returned text, or decide after each result: **direct**.
4. You expect at least 5 calls whose results can be filtered, counted or joined: **ocus**.
5. You expect more than 20 KB of results and need less than a quarter of them: **ocus**.
6. In all other cases: **direct**.

If you do not know the size of the results, make one direct call with the
lowest limit and multiply by the number of items.

## How to use ocus

1. Call `search` with `detail: "names"`, then with the exact tool name.
   Generic searches return up to 10 long declarations.
2. Write a single `execute` script that filters and returns only useful fields.
3. Stay within the limits of each run: 30 seconds, 100 calls, 64 KB of
   output. Calls run in sequence: split larger jobs.
4. If the script fails twice, switch to the direct server.

Before calling, state in one line the version you chose and the rule you applied.
EOF
```

Claude la carica da solo quando la richiesta corrisponde alla descrizione. Per forzarla, scrivi `/choose-mcp` seguito dalla richiesta. Aggiungi una riga alla tabella della skill per ogni nuovo server in doppia versione.

### Misurare un nuovo server

Questo comando conta i tool e il peso delle loro definizioni:

```bash
cat > ~/.local/bin/mcp-measure <<'EOF'
#!/usr/bin/env bash
# Usage: mcp-measure command [arguments...]
{
  echo '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"measure","version":"1"}}}'
  echo '{"jsonrpc":"2.0","method":"notifications/initialized"}'
  echo '{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}'
  sleep 10
} | "$@" 2>/dev/null | jq -c 'select(.id == 2) | {tools: (.result.tools | length), bytes: (.result.tools | tojson | utf8bytelength)}'
EOF
chmod +x ~/.local/bin/mcp-measure
mcp-measure shortribs mcp
mcp-measure mcpocus shortribs mcp
```

Le definizioni da sole non bastano per decidere. Esegui la stessa richiesta reale in due sessioni nuove, una per versione, e confronta `/context` alla fine. Tieni la doppia versione solo se mcpocus vince su un lavoro che fai spesso, e aggiorna le soglie della skill.

### L'alternativa integrata

Claude Code ha un proprio [Code Mode](https://code.claude.com/docs/en/code-mode) sperimentale, spento di norma. Si attiva avviando `CLAUDE_CODE_EXPERIMENTAL_CODE_MODE=1 claude` e fa un lavoro simile, senza server aggiuntivi. Se lo adotti, verifica se mcpocus ti serve ancora. mcpocus resta utile con altri agenti o se non vuoi dipendere da una funzione che può cambiare.

## Problemi comuni e limiti

| Problema | Cosa fare |
| --- | --- |
| La trascrizione è vuota | Parla dopo il bip e controlla il microfono predefinito del sistema. In WSL, se resta vuota, esegui `wsl --shutdown` da PowerShell: chiude tutte le sessioni WSL |
| L'intervista fa tutte le domande insieme, senza consigli | Chiedi a Claude se ha caricato `grilling` e `domain-modeling` |
| shortribs risponde "no default database" | Sei fuori da un repository git |
| shortribs risponde "already holds ticket" | Due agenti hanno lo stesso nome, o uno non ha chiuso il suo ticket |
| Un agente si è chiuso con un ticket in mano | `shortribs ticket release <id>`: le prenotazioni non scadono |
| mcpocus non trova un tool aggiunto da poco | Riavvia la sessione: l'elenco dei tool viene letto solo all'avvio |
| mcpocus non si collega | Avvia a mano il comando dopo `--`: mcpocus si chiude se anche un solo server collegato non risponde |

- **shortribs:** un ticket chiuso non si riapre e la bacheca non finisce nei commit. Le decisioni durature vanno nei file del progetto.
- **Privacy:** la voce resta sul tuo computer, ma il testo trascritto nella chat arriva ad Anthropic come ogni messaggio.
- **Dettatura in cicoria:** il sito di tinyasr-mic cita l'opzione `dictate_command`, ma cicoria v0.8.0 non la contiene. Per ora usa `listen`.
