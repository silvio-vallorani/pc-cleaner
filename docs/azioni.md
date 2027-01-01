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
