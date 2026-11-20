// Command lalinterm starts the Lalinterm desktop application.
package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/wailsapp/wails/v3/pkg/application"

	lalinterm "github.com/cooper/lalinterm"
	"github.com/cooper/lalinterm/internal/app"
)

// version is injected at build time via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(runMain(os.Args[1:]))
}

func runMain(args []string) int {
	flags := flag.NewFlagSet("lalinterm", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)

	showVersion := flags.Bool("version", false, "print version and exit")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		fmt.Println(version)
		return 0
	}
	if err := run(); err != nil {
		slog.Error("application exited", "error", err)
		return 1
	}
	return 0
}

func run() error {
	configDir, err := os.UserConfigDir()
	if err != nil {
		configDir = "."
	}
	service := app.NewServiceWithOptions(app.ServiceOptions{
		Version:   version,
		ConfigDir: filepath.Join(configDir, "lalinterm"),
	})

	wailsApp := application.New(application.Options{
		Name:        "lalinterm",
		Description: "SSH management desktop application",
		Services: []application.Service{
			application.NewService(service),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(lalinterm.Assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	wailsApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "Lalinterm",
		Width:            1280,
		Height:           800,
		MinWidth:         960,
		MinHeight:        600,
		BackgroundColour: application.NewRGB(24, 26, 33),
		URL:              "/",
	})

	return wailsApp.Run()
}
