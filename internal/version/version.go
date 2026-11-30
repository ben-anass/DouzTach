package version

// Version is the application version shared by the CLI and API. Release builds
// can override it with:
// go build -ldflags "-X github.com/ben-anass/DouzTach/internal/version.Version=1.2.4"
var Version = "1.2.3"
