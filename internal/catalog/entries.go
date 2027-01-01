package catalog

import (
	"slices"
	"strings"

	"pc-cleaner/internal/inventory"
)

// Entries returns the whole catalog.
func Entries() []Entry {
	return slices.Concat(caches, temporary, programs, agents)
}

// The commands were checked on 1 January 2027 in the documentation and in the
// source of each program. Those that the tool runs by itself are official(...).
// It does not run the others, and empties the folder:
//   - npm --force cache npx rm: npm 10, still in use, does not have it;
//   - yarn cache clean --mirror: Yarn 1 accepts it too and cleans its own cache;
//   - dart pub cache clean: it also removes the programs installed with Dart;
//   - npx playwright uninstall --all: npx can download Playwright first.
var caches = []Entry{
	official("Pacchetti scaricati da npm", "npm cache clean --force",
		Cleanup{Locate: words("config get cache"), Inside: "_cacache"}, "local/npm-cache/_cacache", "~/.npm/_cacache"),
	cache("Pacchetti eseguiti con npx", "npm --force cache npx rm", "local/npm-cache/_npx", "~/.npm/_npx"),
	official("Pacchetti scaricati da pnpm e condivisi tra i progetti. Il comando toglie solo quelli non più usati", "pnpm store prune",
		Cleanup{Locate: words("store path"), Inside: ".."}, "local/pnpm/store", "~/.local/share/pnpm/store"),
	cache("Informazioni sui pacchetti scaricate da pnpm", "", "local/pnpm-cache", "~/.cache/pnpm"),
	official("Pacchetti scaricati da Yarn 1", "yarn cache clean",
		Cleanup{Locate: words("cache dir"), Inside: ".."}, "local/Yarn/Cache", "~/.cache/yarn"),
	cache("Pacchetti scaricati da Yarn 2 e successivi", "yarn cache clean --mirror", "local/Yarn/Berry/cache", "~/.yarn/berry/cache"),
	official("Pacchetti scaricati da Bun", "bun pm cache rm",
		Cleanup{Locate: words("pm cache")}, "~/.bun/install/cache"),
	official("Pacchetti Python scaricati da pip", "pip cache purge",
		Cleanup{Locate: words("cache dir")}, "local/pip/cache", "~/.cache/pip"),
	official("Pacchetti Python scaricati da uv", "uv cache clean",
		Cleanup{Locate: words("cache dir")}, "local/uv/cache", "~/.cache/uv"),
	official("Pacchetti .NET scaricati da NuGet", "dotnet nuget locals global-packages --clear",
		Cleanup{Locate: words("nuget locals global-packages --list"), Label: "global-packages:"}, "~/.nuget/packages"),
	official("Risposte dei server NuGet", "dotnet nuget locals http-cache --clear",
		Cleanup{Locate: words("nuget locals http-cache --list"), Label: "http-cache:"}, "local/NuGet/v3-cache", "~/.local/share/NuGet/http-cache"),
	official("Risultati di compilazione di Go", "go clean -cache",
		Cleanup{Locate: words("env GOCACHE")}, "local/go-build", "~/.cache/go-build"),
	official("Moduli scaricati da Go", "go clean -modcache",
		Cleanup{Locate: words("env GOMODCACHE")}, "~/go/pkg/mod"),
	cache("Pacchetti Rust scaricati da Cargo", "", "~/.cargo/registry", "~/.cargo/git"),
	cache("Pacchetti e risultati di compilazione di Gradle", "", "~/.gradle/caches"),
	cache("Versioni di Gradle scaricate dai progetti", "", "~/.gradle/wrapper/dists"),
	cache("Pacchetti scaricati da Dart e Flutter. Il comando toglie anche i programmi installati con Dart", "dart pub cache clean", "local/Pub/Cache/hosted", "~/.pub-cache/hosted"),
	official("Risultati di compilazione C e C++ di ccache", "ccache --clear",
		Cleanup{Locate: words("--get-config cache_dir")}, "local/ccache", "~/.cache/ccache"),
	cache("Indici di codice C e C++ di Visual Studio Code", "", "local/Microsoft/vscode-cpptools", "~/.cache/vscode-cpptools"),
	cache("File di intestazione di Node.js per compilare moduli nativi", "", "local/node-gyp/Cache", "~/.cache/node-gyp"),
	cache("Browser scaricati da Playwright", "npx playwright uninstall --all", "local/ms-playwright", "~/.cache/ms-playwright"),
	cache("Browser scaricati da Puppeteer", "", "~/.cache/puppeteer"),
	cache("Versioni di Electron scaricate per compilare", "", "local/electron/Cache", "local/electron-builder/Cache", "~/.cache/electron", "~/.cache/electron-builder"),
	cache("Modelli e dati scaricati da Hugging Face", "", "~/.cache/huggingface/hub", "~/.cache/huggingface/xet"),
	cache("Archivi scaricati da Arduino per installare schede e strumenti", "", "local/Arduino15/staging", "~/.arduino15/staging"),
	cache("Programmi di grafica già preparati per la scheda video", "", "local/D3DSCache", "local/NVIDIA/DXCache",
		"local/NVIDIA/GLCache", "locallow/NVIDIA/PerDriverVersion/DXCache", "local/AMD/DxCache"),
	cache("Aggiornamenti già scaricati di un programma", "", "local/*-updater"),
	cache("File temporanei di Visual Studio Code", "", "roaming/Code/Cache", "roaming/Code/CachedData",
		"roaming/Code/CachedExtensionVSIXs", "roaming/Code/Code Cache", "roaming/Code/GPUCache"),
	cache("Pagine web salvate dal browser per aprirle prima", "",
		"local/Google/Chrome/User Data/*/Cache", "local/Google/Chrome/User Data/*/Code Cache",
		"local/Microsoft/Edge/User Data/*/Cache", "local/Microsoft/Edge/User Data/*/Code Cache",
		"local/Mozilla/Firefox/Profiles/*/cache2", "~/.cache/google-chrome", "~/.cache/chromium", "~/.cache/mozilla/firefox"),
}

var temporary = []Entry{
	{Area: inventory.AreaAppData, Kind: Temporary, Purpose: "File temporanei dei programmi", Paths: []string{"local/Temp"}},
	{Area: inventory.AreaAppData, Kind: Temporary, Purpose: "Copie della memoria dei programmi che si sono bloccati, utili solo a chi cerca l'errore",
		Paths: []string{"local/CrashDumps"}},
}

var programs = []Entry{
	// Deleting these breaks something, whatever is installed: no way to
	// recognize their program means that they are never a proposal.
	data("Installatori che Windows usa per riparare, aggiornare e disinstallare i programmi", Program{}, "local/Package Cache"),
	data("Programmi installati con WinGet", Program{}, "local/Microsoft/WinGet/Packages"),
	data("Strumenti installati con uv", Program{}, "roaming/uv/tools", "~/.local/share/uv/tools"),
	data("Programmi installati con npm", Program{}, "roaming/npm"),
	data("Versioni di Node.js installate con nvm, con i loro programmi", Program{}, "~/.nvm"),
	// Only in WSL: the editor is installed on Windows.
	data("Parte di un editor di Windows che lavora dentro WSL", Program{}, "~/.vscode-server", "~/.vscode-server-insiders",
		"~/.cursor-server", "~/.windsurf-server", "~/.antigravity-server"),

	program("Visual Studio Code", []string{"code"}, []string{"Visual Studio Code"}, "roaming/Code", "~/.vscode"),
	program("Google Chrome", nil, []string{"Google Chrome"}, "local/Google/Chrome"),
	program("Microsoft Edge", nil, []string{"Microsoft Edge"}, "local/Microsoft/Edge"),
	program("Mozilla Firefox", nil, []string{"Firefox"}, "local/Mozilla/Firefox", "roaming/Mozilla/Firefox"),
	program("Discord", nil, []string{"Discord"}, "local/Discord", "roaming/discord"),
	program("Slack", nil, []string{"Slack"}, "local/slack", "roaming/Slack"),
	program("Zoom", nil, []string{"Zoom"}, "roaming/Zoom"),
	program("Spotify", nil, []string{"Spotify"}, "local/Spotify", "roaming/Spotify"),
	program("Webex", nil, []string{"Webex"}, "local/CiscoSpark", "local/CiscoSparkLauncher", "local/WebEx", "roaming/Webex"),
	program("Docker Desktop", []string{"docker"}, []string{"Docker"}, "local/Docker", "roaming/Docker", "roaming/Docker Desktop", "~/.docker"),
	program("Postman", nil, []string{"Postman"}, "local/Postman", "roaming/Postman"),
	program("Bruno", nil, []string{"Bruno"}, "roaming/bruno"),
	program("GitButler", []string{"but"}, []string{"GitButler"}, "local/com.gitbutler.app", "roaming/com.gitbutler.app"),
	program("Fork", nil, []string{"Fork"}, "local/Fork", "local/ForkData"),
	program("Sourcetree", nil, []string{"Sourcetree"}, "local/SourceTree", "local/Atlassian/SourceTree"),
	program("Git Extensions", nil, []string{"Git Extensions", "GitExtensions"}, "local/GitExtensions", "roaming/GitExtensions"),
	program("MiKTeX", []string{"miktex", "pdflatex"}, []string{"MiKTeX"}, "local/MiKTeX", "roaming/MiKTeX"),
	program("KiCad", nil, []string{"KiCad"}, "local/KiCad", "roaming/kicad"),
	program("FreeCAD", nil, []string{"FreeCAD"}, "roaming/FreeCAD"),
	program("LibreOffice", nil, []string{"LibreOffice"}, "roaming/LibreOffice"),
	program("GIMP", nil, []string{"GIMP"}, "roaming/GIMP"),
	program("OBS Studio", nil, []string{"OBS Studio"}, "roaming/obs-studio"),
	program("Wireshark", []string{"wireshark"}, []string{"Wireshark"}, "roaming/Wireshark"),
	program("VMware", nil, []string{"VMware"}, "local/VMware", "roaming/VMware"),
	program("PowerToys", nil, []string{"PowerToys"}, "local/PowerToys", "local/Microsoft/PowerToys"),
	data("Schede, strumenti di compilazione e librerie di Arduino",
		Program{Name: "Arduino", Commands: []string{"arduino", "arduino-cli"}, Names: []string{"Arduino"}}, "local/Arduino15", "~/.arduino15"),
	data("Versioni di Rust installate con rustup",
		Program{Name: "Rust", Commands: []string{"rustup", "rustc", "cargo"}, Names: []string{"Rust"}}, "~/.rustup"),
}

var agents = []Entry{
	agent(Program{Name: "Claude Code", Commands: []string{"claude"}, Names: []string{"Claude"}, Extensions: []string{"anthropic.claude-code"}},
		"~/.claude"),
	agentData("Registri di Claude Code e dei suoi server MCP",
		Program{Name: "Claude Code", Commands: []string{"claude"}, Names: []string{"Claude"}, Extensions: []string{"anthropic.claude-code"}},
		"local/claude-cli-nodejs", "~/.cache/claude-cli-nodejs"),
	agentData("Versioni di Claude Code installate",
		Program{Name: "Claude Code", Commands: []string{"claude"}, Names: []string{"Claude"}, Extensions: []string{"anthropic.claude-code"}},
		"~/.local/share/claude"),
	agent(Program{Name: "Claude", Names: []string{"Claude"}}, "roaming/Claude", "local/Claude"),
	agentData("Macchina virtuale in cui Claude esegue attività isolate", Program{Name: "Claude", Names: []string{"Claude"}}, "roaming/Claude/vm_bundles"),
	agent(Program{Name: "Codex", Commands: []string{"codex"}, Names: []string{"Codex", "ChatGPT"}, Extensions: []string{"openai."}}, "~/.codex"),
	// Antigravity and the Google extension keep their data in .gemini too.
	agent(Program{Name: "Gemini CLI", Commands: []string{"gemini", "antigravity", "agy"}, Names: []string{"Gemini", "Antigravity"}, Extensions: []string{"google.gemini"}},
		"~/.gemini"),
	agent(Program{Name: "Antigravity", Commands: []string{"antigravity", "agy"}, Names: []string{"Antigravity"}}, "~/.antigravity", "roaming/Antigravity"),
	agent(Program{Name: "Cursor", Commands: []string{"cursor", "cursor-agent"}, Names: []string{"Cursor"}}, "~/.cursor", "roaming/Cursor"),
	agent(Program{Name: "Windsurf", Commands: []string{"windsurf"}, Names: []string{"Windsurf", "Codeium"}, Extensions: []string{"codeium."}},
		"~/.codeium", "~/.windsurf", "roaming/Windsurf"),
	agent(Program{Name: "Continue", Commands: []string{"cn"}, Names: []string{"continue-intellij"}, Extensions: []string{"continue.continue"}}, "~/.continue"),
	// Visual Studio Code includes Copilot, so it counts as installed with it.
	agent(Program{Name: "GitHub Copilot", Commands: []string{"copilot", "code"}, Names: []string{"Copilot", "Visual Studio"}, Extensions: []string{"github.copilot"}},
		"~/.copilot"),
	agent(Program{Name: "Qwen Code", Commands: []string{"qwen"}, Names: []string{"Qwen"}, Extensions: []string{"qwenlm."}}, "~/.qwen"),
	agent(Program{Name: "Cline", Commands: []string{"cline"}, Names: []string{"Cline"}, Extensions: []string{"saoudrizwan.claude-dev"}}, "~/.cline"),
	agent(Program{Name: "Roo Code", Commands: []string{"roo"}, Extensions: []string{"rooveterinaryinc."}}, "~/.roo"),
	agent(Program{Name: "Kilo Code", Commands: []string{"kilo", "kilocode"}, Names: []string{"Kilo"}, Extensions: []string{"kilocode."}}, "~/.kilocode", "~/.kilo"),
	agent(Program{Name: "Kiro", Commands: []string{"kiro", "kiro-cli"}, Names: []string{"Kiro"}}, "~/.kiro", "roaming/Kiro"),
	agent(Program{Name: "Trae", Commands: []string{"trae", "trae-cn"}, Names: []string{"Trae"}}, "~/.trae", "~/.trae-cn", "roaming/Trae"),
	agent(Program{Name: "Augment", Commands: []string{"auggie"}, Names: []string{"Augment"}, Extensions: []string{"augment."}}, "~/.augment"),
	agent(Program{Name: "OpenCode", Commands: []string{"opencode"}, Names: []string{"OpenCode"}, Extensions: []string{"sst-dev.opencode"}},
		"~/.opencode", "~/.config/opencode", "~/.local/share/opencode"),
	agent(Program{Name: "OpenClaw", Commands: []string{"openclaw"}, Names: []string{"OpenClaw"}}, "~/.openclaw"),
	agent(Program{Name: "Factory Droid", Commands: []string{"droid"}, Names: []string{"Factory"}, Extensions: []string{"factory."}}, "~/.factory"),
	agent(Program{Name: "iFlow", Commands: []string{"iflow"}, Names: []string{"iFlow"}, Extensions: []string{"iflow"}}, "~/.iflow"),
	agent(Program{Name: "Qoder", Commands: []string{"qoder", "qodercli"}, Names: []string{"Qoder"}}, "~/.qoder", "roaming/Qoder"),
	agent(Program{Name: "CodeBuddy", Commands: []string{"codebuddy"}, Names: []string{"CodeBuddy"}, Extensions: []string{"tencent-cloud."}}, "~/.codebuddy"),
	agent(Program{Name: "Aider", Commands: []string{"aider"}, Names: []string{"Aider"}}, "~/.aider"),
	agent(Program{Name: "Tabnine", Commands: []string{"tabnine"}, Names: []string{"Tabnine"}, Extensions: []string{"tabnine."}}, "~/.tabnine", "roaming/TabNine"),
	agent(Program{Name: "Cody", Commands: []string{"cody"}, Names: []string{"Cody", "Sourcegraph"}, Extensions: []string{"sourcegraph."}},
		"local/cody-nodejs", "roaming/cody-nodejs"),
	agentData("Modelli scaricati, conversazioni e impostazioni di LM Studio: potresti volerli tenere",
		Program{Name: "LM Studio", Commands: []string{"lms"}, Names: []string{"LM Studio"}}, "~/.lmstudio", "roaming/LM Studio"),
	agentData("Modelli scaricati e impostazioni di Ollama: potresti volerli tenere",
		Program{Name: "Ollama", Commands: []string{"ollama"}, Names: []string{"Ollama"}}, "~/.ollama", "local/Ollama"),
	agentData("Skill condivise tra più agenti AI: potresti volerle tenere", Program{}, "~/.agents"),
	agentData("Accessi ai server MCP salvati dagli agenti AI", Program{}, "~/.mcp-auth"),

	// It is not known for sure how to recognize these when they are installed.
	agent(Program{Name: "OpenHands"}, "~/.openhands"),
	agent(Program{Name: "Junie"}, "~/.junie"),
	agent(Program{Name: "Embedder"}, "~/.embedder", "local/Embedder"),
	agent(Program{Name: "Goose"}, "roaming/Block/goose"),
	agent(Program{Name: "AiderDesk"}, "~/.aider-desk"),
	agent(Program{Name: "Mistral Vibe"}, "~/.vibe"),
	agent(Program{Name: "Zencoder"}, "~/.zencoder"),
	agent(Program{Name: "Pi"}, "~/.pi"),
	agent(Program{Name: "Rovo Dev"}, "~/.rovodev"),
	agent(Program{Name: "Pochi"}, "~/.pochi"),
	agent(Program{Name: "Kode"}, "~/.kode"),
	agent(Program{Name: "Neovate"}, "~/.neovate"),
	agent(Program{Name: "Mux"}, "~/.mux"),
}

// words splits a text at the spaces. No command here needs quotes.
func words(text string) []string { return strings.Fields(text) }

func official(purpose, command string, cleanup Cleanup, paths ...string) Entry {
	entry := cache(purpose, command, paths...)
	program := words(command)
	cleanup.Program, cleanup.Args = program[0], program[1:]
	entry.Cleanup = cleanup
	return entry
}

func cache(purpose, command string, paths ...string) Entry {
	return Entry{Area: inventory.AreaAppData, Kind: Cache, Purpose: purpose, Command: command, Paths: paths}
}

func data(purpose string, program Program, paths ...string) Entry {
	return Entry{Area: inventory.AreaAppData, Purpose: purpose, Program: program, Paths: paths}
}

func program(name string, commands, names []string, paths ...string) Entry {
	return data("Dati e impostazioni di "+name, Program{Name: name, Commands: commands, Names: names}, paths...)
}

func agent(program Program, paths ...string) Entry {
	return agentData("Conversazioni, memorie e impostazioni di "+program.Name+": potresti volerle tenere", program, paths...)
}

func agentData(purpose string, program Program, paths ...string) Entry {
	return Entry{Area: inventory.AreaAgents, Purpose: purpose, Program: program, Paths: paths}
}
