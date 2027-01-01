# Azioni

Data: 1 gennaio 2027. I termini sono definiti in [GLOSSARY.md](../GLOSSARY.md).

L'autore ha deciso di aggiungere le azioni senza attendere i 2 usi spontanei previsti da [validation.md](validation.md).

## Ambito

Sulle Voci già mostrate dalla scansione si può pulire, eliminare o aprire la pagina di Windows per disinstallare. Che cosa si analizza non cambia: vedi [mvp.md](mvp.md). La scansione resta in sola lettura.

## Regole

| Azione | Voci | Conferme |
| --- | --- | --- |
| Pulire | Cache note selezionabili | Selezione, poi una finestra di riepilogo |
| Eliminare | Le altre Proposte selezionabili | Due: selezione; contenuto e avvisi |
| Eliminare nell'area delicata (disco D) | Proposte selezionabili su D | Tre: selezione; contenuto e avvisi; nome della cartella scritto a mano, per ogni Voce |
| Disinstallare | Voci che appartengono a un Programma installato | Nessuna: il tool apre solo la pagina di Windows |

- Una Proposta bloccata, una Voce di scopo sconosciuto o una Voce senza motivo non si pulisce e non si elimina mai. Non esiste uno sblocco.
- L'eliminazione è definitiva, senza cestino: vedi [ADR 0001](adr/0001-eliminazione-definitiva.md).
- Una Voce è su D secondo il percorso reale, dopo aver risolto collegamenti e unità `subst`.
- Alcune cartelle si svuotano ma non si tolgono, come `local/Temp` e `CrashDumps`. È comunque un'eliminazione, con le sue conferme.
- Nel dubbio il tool non agisce: un errore o un dato mancante blocca l'azione, e il motivo è mostrato.
- Una scansione salvata prima delle azioni si apre ancora, ma per agire ne serve una nuova.

## Cartelle usate da altri

- Una Proposta è bloccata se un collegamento simbolico o una junction che sta fuori da essa porta dentro di essa, anche passando per altri collegamenti. Vale anche tra Windows e WSL. Un collegamento rotto blocca solo se punta dentro la Proposta.
- Le cache note non si bloccano per un collegamento, perché si ricreano.
- La scansione conserva i collegamenti che portano dentro una Proposta, per ricontrollarli prima di agire.
- **Limite:** il tool vede solo i collegamenti nelle aree che analizza. Non riconosce quelli che passano per un'unità `subst`, né quelli creati da WSL nelle cartelle di Windows.
- Un repository con worktree collegati è bloccato: senza di esso non funzionano.
- Un worktree collegato si valuta da solo. Se è pulito e la sua cartella sparisce, il repository principale non perde rami né commit. Git però continua a elencarlo, quindi il repository principale resta bloccato finché non si esegue `git worktree prune` al suo interno. Git lo fa anche da solo, di norma dopo tre mesi.

## Ricontrollo

La scansione salvata può avere giorni, quindi decide lo stato di adesso. Il tool ricontrolla ogni Voce quando prepara il piano e di nuovo subito prima di agire. La rifiuta, con il motivo, se:

- non è nell'ultima scansione, non esiste più o si raggiunge tramite un collegamento;
- la regola del catalogo non vale più, per esempio perché il programma è stato reinstallato;
- è o contiene un repository non pulito, anche creato dopo la scansione. Fanno eccezione le cache note;
- un collegamento già noto porta al suo interno. Un collegamento creato dopo la scansione si vede solo con una nuova scansione;
- contiene una Voce che non si può selezionare;
- è da eliminare e non si legge per intero, oppure contiene un'area ignorata o un disco virtuale. Pulire e svuotare invece li lasciano al loro posto;
- è da eliminare e il contenuto è cambiato tra il piano e l'esecuzione. Fanno eccezione le cartelle che si svuotano, perché i programmi ci scrivono di continuo.

Il piano vale una volta sola e per 10 minuti. Una Voce rifiutata non ferma le altre. Se due Voci scelte sono una dentro l'altra, si agisce prima su quella interna e lo spazio si conta una volta.

## Come si pulisce

Se la cache ha un comando ufficiale, il tool esegue quello. Svuota lui stesso la cartella quando:

- la cache non ha un comando, o il suo programma non c'è o sta in un repository;
- il programma non conferma che il comando agisce proprio sulla cartella mostrata;
- il comando chiede qualcosa, scarica altro, tocca dati diversi dalla cache o non è affidabile con tutte le versioni. I casi sono elencati in `internal/catalog/entries.go`.

Se il comando parte e non riesce, il tool lo dice e non svuota la cartella. `pnpm store prune` toglie solo ciò che nessun progetto usa, e anche altre copie di pnpm che si riscaricano da sole.

## Dentro WSL

- Valgono le stesse regole. Il tool agisce come l'utente predefinito, senza `sudo`, e solo su cartelle dentro la sua home.
- Una cartella in uso si può rinominare, quindi il tool guarda prima i processi: se uno usa la cartella, l'eliminazione non parte e una pulizia lascia quei file. Vede solo i processi che l'utente può vedere, e non i programmi di Windows.
- Gli altri file system montati dentro la cartella restano fuori. Una Voce che ne contiene uno non si elimina.
- Il controllo che un programma sia assente legge tutta la distribuzione e vale per un minuto.
- I comandi delle cache si cercano solo nelle cartelle dei programmi di Linux. Se un programma non c'è, per esempio con nvm, il tool svuota la cartella.

## Dopo un'azione

- La scansione salvata si aggiorna senza rifarla: spariscono le Voci eliminate e quelle al loro interno, e diminuisce il peso di quelle pulite, di quelle riuscite in parte e di quelle che le contenevano. La data resta quella della scansione, e un'azione non conta come utilizzo.
- Il peso cala di quanto si è liberato davvero. Di una cache dentro un'altra si sa solo che non pesa più di ciò che resta.
- Un blocco resta fino alla scansione successiva, anche se la sua causa è sparita.
- Se il salvataggio non riesce, l'esito si vede con un avviso.
- Scansione, azioni e "Cancella scansioni salvate" si escludono a vicenda.
- Chiudere la finestra durante un'azione equivale ad annullare: un'eliminazione già iniziata arriva alla fine, una pulizia si può fermare a metà e lo dice. Il tool mostra l'esito, poi si può chiudere.
- **Limite:** se il PC si spegne o il processo viene terminato durante un'eliminazione, ciò che resta è accanto alla cartella originale, con un nome che inizia con `pc-cleaner-delete-`.

## Versione di sviluppo

Una versione compilata senza `--release` agisce solo dentro una cartella di prova creata da lei o dal test. Rifiuta ogni altro percorso, anche se raggiunto tramite un collegamento dentro la cartella di prova.

## Esclusioni

- Lo sblocco dei repository.
- Il cestino.
- La compattazione del disco virtuale di WSL.
- L'elenco completo dei programmi installati.
- Le altre cartelle del disco D: si vedono solo i repository.
- I diritti di amministratore.

## Criteri di accettazione

1. Si puliscono solo cache note e si eliminano solo Proposte selezionabili. Le Proposte bloccate non si toccano, nemmeno chiamando il backend direttamente.
2. Pulire chiede una finestra di conferma, eliminare due conferme, eliminare su D tre, con il nome scritto a mano per ogni cartella. Il backend le verifica.
3. Un repository diventato non pulito dopo la scansione non viene eliminato.
4. Nulla fuori dalle Voci scelte cambia, nemmeno ciò che si raggiunge con un collegamento.
5. File in uso: un'eliminazione non parte, una pulizia salta quei file e lo dice.
6. "Disinstalla da Windows" apre "App installate" e il tool non rimuove nulla.
7. L'esito mostra lo spazio liberato davvero, e le Voci eliminate spariscono senza una nuova scansione.
8. Solo i due pacchetti autorizzati contengono codice che cancella file.
9. La versione di sviluppo non può agire fuori dalle cartelle di prova.
10. La scansione resta in sola lettura, e i criteri dell'MVP ancora validi sono superati.

Le prove che cancellano usano solo cartelle finte. Sul PC dell'autore la prima azione vera la fa solo l'autore.
