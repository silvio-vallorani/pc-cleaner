# Validazione dell'idea

Data: 1 gennaio 2027. I termini sono definiti in [GLOSSARY.md](../GLOSSARY.md).

## Esito

Si prosegue, come strumento personale e come prova del workflow descritto in [GUIDE.md](guide/GUIDE.md).

**Avviso:** il tool è poco utile come prodotto. Le cache si svuotano con pochi comandi, i programmi si rimuovono da Windows e l'inventario serve forse una o due volte l'anno. Conviene tenerlo piccolo.

## Problema

Il PC si riempie di cose servite in passato: cache, SDK, residui di programmi e di agenti AI. La persona non sa più che cosa c'è e a che cosa serve, e se ne accorge quando il disco è pieno.

## Decisioni prese

### Ambito

- Gli utenti sono l'autore e, più avanti, qualche collega. I colleghi sono esclusi dalla prima versione.
- L'inventario è il cuore del tool. L'eliminazione viene dopo: le sue regole sono in [azioni.md](azioni.md).
- L'analisi comprende AppData, WSL in dettaglio, cache e residui di WinGet, installazioni Python con i loro pacchetti, residui di agenti AI.
- File di sistema, OneDrive e SharePoint sono ignorati.
- L'interfaccia è grafica, minimale ma piacevole.
- Nel repository va solo il codice, mai il risultato di una scansione.

### Sicurezza

- Il tool propone, solo la persona seleziona.
- L'eliminazione è definitiva: vedi [ADR 0001](adr/0001-eliminazione-definitiva.md).
- Pulire, eliminare e disinstallare sono azioni distinte.
- Un repository non pulito al 100% è bloccato, con il motivo in chiaro.
- Sul disco D servono tre conferme diverse: selezionare, vedere contenuto e avvisi, scrivere il nome della cartella.
- Prima di proporre una cartella, il tool controlla se qualcos'altro la usa, per esempio tramite collegamenti.

### Programmi installati

- Sono elencati dal meno al più usato, con lo spazio occupato.
- Se l'ultimo avvio non è noto, finiscono nel gruppo "uso sconosciuto".
- Il tool può solo aprire la pagina di Windows per disinstallarli.

### Strumenti esterni

Il tool richiama strumenti già collaudati, se mostrano in anticipo che cosa elimineranno o se toccano solo cache che si ricreano.

## Ipotesi, dalla più rischiosa

| Ipotesi | Test più economico | Soglia | Stato |
| --- | --- | --- | --- |
| Il tool viene usato più di una volta | Usarlo per due mesi | Almeno 2 usi spontanei | Da verificare |
| L'inventario basta per decidere | Inventario preparato a mano | Decisione su 8 voci su 10 | Superato |
| C'è abbastanza spazio da recuperare | Lo stesso inventario | 50 GB | Superato, secondo la stima |
| L'ultimo avvio dei programmi è affidabile | Confronto con i dati di Windows | Dato presente per i programmi principali | Solo in parte |

Se la prima ipotesi fallisce, il tool resta com'è e non si sviluppa oltre. Eccezione: l'autore ha deciso di aggiungere le azioni senza attendere i 2 usi spontanei.

## MVP

Ambito, esclusioni e criteri di accettazione sono in [mvp.md](mvp.md).

## Da decidere dopo l'MVP

- Come si sblocca un repository che ha solo file ignorati, per esempio le build?
