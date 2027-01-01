package cleaner

// Environment keeps the commands from asking, downloading or setting up anything.
var Environment = []string{
	"CI=1",
	"NO_COLOR=1",
	"NPM_CONFIG_UPDATE_NOTIFIER=false",
	"COREPACK_ENABLE_NETWORK=0", // It stands in for yarn and pnpm, and can download them.
	"PIP_NO_INPUT=1",
	"PIP_DISABLE_PIP_VERSION_CHECK=1",
	"PYTHONUTF8=1",
	"UV_LOCK_TIMEOUT=30", // Seconds: uv waits for the other uv processes.
	"GOTOOLCHAIN=local",
	"DOTNET_NOLOGO=1",
	"DOTNET_CLI_TELEMETRY_OPTOUT=1",
	"DOTNET_SKIP_FIRST_TIME_EXPERIENCE=1",
	"DOTNET_GENERATE_ASPNET_CERTIFICATE=false",
	"DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE=1",
}
