# PC Cleaner

Aiuta una persona a capire che cosa occupa il suo PC Windows 11 e a decidere che cosa eliminare. La decisione è sempre della persona.

## Language

**Voce**:
Una riga qualsiasi dell'inventario, con il suo spazio occupato. Può avere uno scopo sconosciuto.
_Avoid_: Elemento, risultato

**Proposta**:
Una **Voce** che si potrebbe eliminare, presentata con il motivo. Una Voce dallo scopo sconosciuto non è mai una Proposta. Resta tale finché la persona non la seleziona.
_Avoid_: File inutile, spazzatura

**Programma installato**:
Un software registrato in Windows, che si rimuove solo dalle impostazioni di sistema. Non è mai una **Proposta**.
_Avoid_: App, tool

**Area ignorata**:
Una parte del PC che resta fuori da ogni analisi: i file di sistema e le cartelle OneDrive e SharePoint.
_Avoid_: Area protetta

**Area delicata**:
Una parte del PC che si analizza, ma in cui ogni eliminazione richiede tre conferme. Oggi è il disco D.
_Avoid_: Area protetta

**Repository non pulito**:
Un repository git che contiene qualcosa che esiste solo su questo PC: modifiche, commit non inviati, stash o file ignorati. È sempre una **Proposta bloccata**. Fa eccezione un repository dentro una cache che si ricrea da sola: fa parte della cache.
_Avoid_: Repository sporco, lavoro non salvato

**Proposta bloccata**:
Una **Proposta** che non si può selezionare, mostrata con il motivo del blocco. Torna selezionabile quando il motivo non c'è più.
_Avoid_: Errore, elemento protetto

### Azioni

**Pulire**:
Svuotare una cache che il programma ricrea da solo.
_Avoid_: Eliminare, cancellare

**Eliminare**:
Cancellare per sempre una **Proposta**, senza possibilità di recupero.
_Avoid_: Pulire, spostare nel cestino

**Disinstallare**:
Rimuovere un **Programma installato** dalla pagina di Windows. Il tool apre la pagina, ma non rimuove nulla.
_Avoid_: Eliminare
