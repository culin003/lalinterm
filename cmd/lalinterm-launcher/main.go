//go:build linux

// Command lalinterm-launcher 在启动真正的 GUI 程序前检查系统库。
//
// GUI 程序在 ELF 层硬依赖 GTK4 与 WebKitGTK 6.0，缺少时会由动态加载器直接
// 终止进程，Go 代码没有机会给出任何提示。启动器因此改为静态二进制，先预检
// 依赖、弹出可操作的安装提示，再 exec 到 lalinterm.bin。
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	realBinaryName = "lalinterm.bin"
	dialogTitle    = "Lalinterm"
	osReleasePath  = "/etc/os-release"
)

func main() {
	os.Exit(run())
}

func run() int {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "无法定位启动器路径：%v\n", err)
		return 1
	}

	realPath, err := findRealBinary(filepath.Dir(exe))
	if err != nil {
		report("未找到 Lalinterm 主程序（" + realBinaryName + "）。\n\n" +
			"lalinterm 与 " + realBinaryName + " 必须位于同一目录。\n" +
			"请重新完整解压压缩包，或按 INSTALL.md 的说明将两个文件一起安装。")
		return 1
	}

	if missing, broken := detectMissingLibraries(realPath); broken {
		if len(missing) == 0 {
			missing = []string{"GTK 4 / WebKitGTK 6.0"}
		}
		pretty, family := distroHintFromFile(osReleasePath)
		report(dependencyMessage(missing, pretty, family))
		return 1
	}

	argv := append([]string{realPath}, os.Args[1:]...)
	if err := syscall.Exec(realPath, argv, os.Environ()); err != nil { //nolint:gosec // 目标固定为同目录的 lalinterm.bin。
		report(fmt.Sprintf("启动 Lalinterm 失败：%v", err))
		return 1
	}
	return 0
}

func findRealBinary(dir string) (string, error) {
	candidate := filepath.Join(dir, realBinaryName)
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
		return candidate, nil
	}
	if path, err := exec.LookPath(realBinaryName); err == nil {
		return path, nil
	}
	return "", fmt.Errorf("%s 不存在", realBinaryName)
}

// detectMissingLibraries 先用 ldd 解析依赖（不执行程序），ldd 不可用或输出
// 无法判断时退回运行 `--version` 探针。
func detectMissingLibraries(realPath string) (missing []string, broken bool) {
	if ldd, err := exec.LookPath("ldd"); err == nil {
		out, _ := exec.Command(ldd, realPath).CombinedOutput() //nolint:gosec // ldd 来自 PATH，目标为本程序自己的 GUI 二进制。
		text := string(out)
		if libs := parseMissingLibraries(text); len(libs) > 0 {
			return libs, true
		}
		if strings.Contains(text, "=>") || strings.Contains(text, "statically linked") {
			return nil, false
		}
	}
	return probeMissingLibraries(realPath)
}

func probeMissingLibraries(realPath string) (missing []string, broken bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, realPath, "--version").CombinedOutput()
	if err == nil {
		return nil, false
	}
	if libs := parseMissingLibraries(string(out)); len(libs) > 0 {
		return libs, true
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 127 {
		// 127 是动态加载器报告依赖缺失时的退出码，具体库名可能无法解析。
		return nil, true
	}
	return nil, false
}

// parseMissingLibraries 同时识别 ldd 输出与加载器报错信息中的缺失库名。
func parseMissingLibraries(text string) []string {
	var missing []string
	seen := make(map[string]bool)
	add := func(name string) {
		name = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(name), ":"))
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		missing = append(missing, name)
	}

	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		for i := 0; i+3 < len(fields); i++ {
			if fields[i+1] == "=>" && fields[i+2] == "not" && fields[i+3] == "found" {
				add(strings.TrimSuffix(fields[i], ":"))
			}
		}
		if idx := strings.Index(line, "libraries: "); idx >= 0 {
			if name, _, ok := strings.Cut(line[idx+len("libraries: "):], ":"); ok {
				add(name)
			}
		}
		if idx := strings.Index(line, "Error loading shared library "); idx >= 0 {
			if name, _, ok := strings.Cut(line[idx+len("Error loading shared library "):], ":"); ok {
				add(name)
			}
		}
	}
	return missing
}

type distroFamily struct {
	name    string
	command string
	ids     []string
}

// distroFamilies 的顺序决定提示优先级，也用于“其它发行版”列表。
var distroFamilies = []distroFamily{
	{
		name:    "Debian/Ubuntu 24.04+",
		command: "sudo apt install libgtk-4-1 libwebkitgtk-6.0-4",
		ids: []string{
			"debian", "ubuntu", "linuxmint", "pop", "elementary", "kali",
			"raspbian", "zorin", "neon", "deepin", "devuan", "parrot", "mx",
		},
	},
	{
		name:    "Fedora/RHEL/Rocky",
		command: "sudo dnf install gtk4 webkitgtk6.0",
		ids:     []string{"fedora", "rhel", "centos", "rocky", "almalinux", "ol", "amzn", "nobara"},
	},
	{
		name:    "Arch/Manjaro",
		command: "sudo pacman -S gtk4 webkitgtk-6.0",
		ids:     []string{"arch", "endeavouros", "manjaro", "garuda", "artix", "arcolinux", "cachyos"},
	},
}

func parseOSRelease(text string) map[string]string {
	values := make(map[string]string)
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		values[strings.TrimSpace(key)] = strings.Trim(strings.TrimSpace(value), `"'`)
	}
	return values
}

// distroHintFromOSRelease 返回发行版展示名与匹配到的发行版族下标（-1 表示未知）。
func distroHintFromOSRelease(text string) (pretty string, family int) {
	values := parseOSRelease(text)
	pretty = values["PRETTY_NAME"]
	if pretty == "" {
		pretty = values["NAME"]
	}
	ids := strings.Fields(strings.ToLower(values["ID"] + " " + values["ID_LIKE"]))
	for idx, f := range distroFamilies {
		for _, id := range ids {
			for _, want := range f.ids {
				if id == want {
					return pretty, idx
				}
			}
		}
	}
	return pretty, -1
}

func distroHintFromFile(path string) (pretty string, family int) {
	data, err := os.ReadFile(path) //nolint:gosec // 调用方固定传入 /etc/os-release。
	if err != nil {
		return "", -1
	}
	return distroHintFromOSRelease(string(data))
}

func dependencyMessage(missing []string, pretty string, family int) string {
	var b strings.Builder
	b.WriteString("未检测到 Lalinterm 运行所需的系统库，程序无法启动。\n\n缺少的库：\n")
	for _, lib := range missing {
		b.WriteString("  - " + lib + "\n")
	}
	b.WriteString("\n")

	if family >= 0 {
		if pretty != "" {
			b.WriteString("你的系统：" + pretty + "\n")
		}
		b.WriteString("请执行：\n\n  " + distroFamilies[family].command + "\n\n其它发行版：\n")
	} else {
		b.WriteString("请使用系统包管理器安装 GTK 4 与 WebKitGTK 6.0，例如：\n")
	}

	for idx, f := range distroFamilies {
		if idx == family {
			continue
		}
		b.WriteString("  " + f.name + "：" + f.command + "\n")
	}
	b.WriteString("\n安装完成后重新运行 lalinterm，详见压缩包内 INSTALL.md。")
	return b.String()
}

func report(msg string) {
	fmt.Fprintln(os.Stderr, msg)
	showDialog(msg)
}

// showDialog 优先使用 zenity/kdialog/xmessage；都不可用或缺少图形会话时
// 仅保留 stderr 输出（由终端或 journal 记录）。
func showDialog(msg string) {
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return
	}
	for _, candidate := range [][]string{
		{"zenity", "--error", "--no-wrap", "--title=" + dialogTitle, "--text=" + msg},
		{"kdialog", "--title", dialogTitle, "--error", msg},
		{"xmessage", "-center", "-title", dialogTitle, msg},
	} {
		path, err := exec.LookPath(candidate[0])
		if err != nil {
			continue
		}
		if err := exec.Command(path, candidate[1:]...).Run(); err != nil { //nolint:gosec // 候选程序来自 LookPath，参数为固定文本。
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) {
				continue
			}
		}
		return
	}
}
