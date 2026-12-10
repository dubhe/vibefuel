package version

const (
	AppName  = "VibeFuel"
	CLIName  = "vibefuel"
	BundleID = "app.vibefuel.desktop"
)

var (
	SemVer    = "0.1.0"
	Commit    = "dev"
	BuildTime = "unknown"
)

func Tag() string {
	if SemVer == "" {
		return "v0.1.0"
	}
	if SemVer[0] == 'v' {
		return SemVer
	}
	return "v" + SemVer
}
