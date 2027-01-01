# Il tool è scritto in Go con Wails

Il tool deve essere un unico `.exe`, leggero e senza installazione, con un'interfaccia piacevole. Go produce un solo file e Wails disegna l'interfaccia in HTML e CSS con WebView2, già presente in Windows 11.

## Considered Options

- **Rust con Tauri**: scartato. L'eseguibile sarebbe più piccolo, ma servirebbe più codice. Il tempo di scansione dipende soprattutto dal disco.
- **C# con WPF**: scartato. Per funzionare senza installare .NET dovrebbe includerlo, e il file sarebbe molto più grande.

## Consequences

Il tool dipende da WebView2: senza, l'interfaccia non si apre.
