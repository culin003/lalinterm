// Command lalinterm starts the Lalinterm desktop application.
package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"

	lalinterm "github.com/cooper/lalinterm"
	"github.com/cooper/lalinterm/internal/app"
	"github.com/cooper/lalinterm/internal/logging"
)

// version is injected at build time via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(runMain(os.Args[1:]))
}

func runMain(args []string) int {
	if len(args) > 0 && args[0] == "mcp" {
		configDir, err := os.UserConfigDir()
		if err != nil {
			configDir = "."
		}
		if err := app.RunMCPClient(filepath.Join(configDir, "lalinterm")); err != nil {
			slog.Error("mcp bridge exited", "error", err)
			return 1
		}
		return 0
	}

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
	logging.Setup()
	if err := ensureWebView2Runtime(); err != nil {
		return err
	}
	setDefaultBackend()

	configDir, err := os.UserConfigDir()
	if err != nil {
		configDir = "."
	}
	service := app.NewServiceWithOptions(app.ServiceOptions{
		Version:   version,
		ConfigDir: filepath.Join(configDir, "lalinterm"),
		EnableMCP: true,
	})

	wailsApp := application.New(application.Options{
		Name:        "lalinterm",
		Description: "SSH management desktop application",
		Icon:        lalinterm.AppIcon,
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

// setDefaultBackend keeps Linux on XWayland unless the user chose a backend.
// Under KDE Wayland, GTK fails to initialize GL, falls back to its Vulkan
// renderer, and KWin disconnects the app when an IME popup is resized.
func setDefaultBackend() {
	if runtime.GOOS == "linux" && os.Getenv("GDK_BACKEND") == "" {
		_ = os.Setenv("GDK_BACKEND", "x11")
	}
}
