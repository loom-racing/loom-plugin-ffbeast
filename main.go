// Command loom-plugin-ffbeast is a loom plugin that configures and tests
// FFBeast force feedback wheels.
package main

import "github.com/loom-racing/loom/sdk"

// Set at build time by the flake (-X main.version=...).
var version = "dev"

func main() {
	sdk.Serve(sdk.Plugin{
		Name:    "ffbeast",
		Version: version,
		Modules: []sdk.ModuleType{{
			Name:        "ffbeast.wheel",
			Description: "FFBeast wheel settings, presets and test forces",
			New:         newWheel,
		}},
	})
}
