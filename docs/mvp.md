# MVP

Data: 1 gennaio 2027. I termini sono definiti in [GLOSSARY.md](../GLOSSARY.md), le ragioni in [validation.md](validation.md).

Un unico `.exe` che mostra che cosa occupa il PC e aiuta a decidere che cosa eliminare. L'MVP è in sola lettura. Pulire ed eliminare sono stati aggiunti dopo: regole, esclusioni e criteri sono in [azioni.md](azioni.md).

## Ambito

### Che cosa analizza

- Cache e residui in AppData.
- Residui di agenti AI.
- Installazioni Python: una voce per installazione, con il suo peso.
- Repository git nella cartella utente di Windows, nella home di WSL e sul disco D. Del disco D guarda solo i repository.
- Tutte le distribuzioni WSL, avviandole se sono spente. Di quelle interne di Docker mostra solo il peso del disco virtuale.

Le aree ignorate restano fuori da ogni analisi.

### Che cosa mostra

- Per ogni voce: percorso, spazio occupato, a che cosa serve, data dell'ultima modifica e, se è una proposta, il motivo.
- Per le cache note che hanno un comando ufficiale di pulizia: anche il comando, da copiare.
- Le cartelle non riconosciute sopra 1 GB, nel gruppo "scopo sconosciuto". Non sono proposte.
- Le cartelle che non si possono leggere, come "non leggibili".
- Per un repository non pulito: il motivo del blocco e i file ignorati con il loro peso. Il controllo dei commit non inviati usa solo i dati locali, e il tool lo dichiara.
- Per WSL: il peso delle cartelle e quello del disco virtuale, con l'avviso che liberare spazio dentro WSL di solito non lo restituisce subito a Windows.

### Come si usa

- All'apertura mostra l'ultima scansione salvata, con la data. Una nuova parte solo premendo "Scansiona".
- Le voci sono raggruppate per area e ordinabili per spazio.
- La persona seleziona le proposte e vede il totale recuperabile. Le proposte bloccate non si selezionano.
- "Cancella scansioni salvate" chiede conferma, cancella solo le scansioni create dal tool e conserva un file con le sole date di utilizzo.

### Com'è fatto

- Go con Wails: vedi [ADR 0002](adr/0002-go-con-wails.md).
- Un solo file, senza installazione e senza diritti di amministratore.
- Ogni scansione va in un file datato in `%LOCALAPPDATA%\pc-cleaner`. Le scansioni di sviluppo vanno in una cartella diversa.

## Esclusioni

- Pulire, eliminare e disinstallare: non fanno parte dell'MVP. L'autore ha poi deciso di aggiungerle senza attendere i 2 usi spontanei: vedi [azioni.md](azioni.md).
- Lo sblocco dei repository.
- Il controllo che nessun altro usi una cartella, per esempio tramite collegamenti. Serve prima di eliminare, quindi arriva con le azioni.
- I singoli pacchetti Python, WinGet come voce a parte e i programmi installati ordinati per uso.
- Del disco D, tutto ciò che non è un repository.
- L'uso da parte dei colleghi.

## Criteri di accettazione

1. L'`.exe`, copiato da solo in una cartella qualsiasi, si apre con un doppio clic su Windows 11 senza installazione e senza richiesta di amministratore.
2. La scansione ritrova le voci principali dell'inventario fatto a mano che rientrano nell'ambito, con una differenza di peso entro il 10%.
3. Su cartelle di prova, una scansione non crea, modifica o elimina alcun file nelle aree analizzate.
4. "Cancella scansioni salvate" cancella solo le scansioni. L'altro codice che cancella file è quello delle azioni: vedi [azioni.md](azioni.md). Un test verifica che non tocchi nulla fuori dalla cartella del tool e che conservi le date di utilizzo.
5. Un repository di prova risulta bloccato, con il motivo giusto, in ognuno di questi casi: modifiche, commit non inviati, stash, file ignorati. Un repository pulito non è bloccato.
6. Una cartella senza permesso di lettura compare come "non leggibile" e non ferma la scansione.
7. Una cartella sconosciuta sopra 1 GB compare in "scopo sconosciuto" e non si può selezionare.
8. File di sistema, OneDrive e SharePoint non compaiono mai.
9. Solo una scansione avviata con "Scansiona" aggiunge una data di utilizzo.
10. Nel repository non c'è alcun risultato di scansione.

Le prove sul PC dell'autore sono solo in lettura. Ciò che cancella si verifica su cartelle finte.
