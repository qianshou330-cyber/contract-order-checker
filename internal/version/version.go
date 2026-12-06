package version

// Version is injected at build time via:
// -ldflags "-X contract-order-checker/internal/version.Version=2.1.0"
var Version = "2.1.0-dev"
