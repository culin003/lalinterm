//go:build windows

package main

import (
	"fmt"

	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

const (
	webview2DownloadURL = "https://developer.microsoft.com/microsoft-edge/webview2/"
	messageBoxYes       = 6
)

// ensureWebView2Runtime 在创建窗口前检查 Evergreen WebView2 运行时。
// Wails 缺少该运行时时只写 stderr 并退出，GUI 子系统下用户看不到任何提示。
func ensureWebView2Runtime() error {
	version, err := webviewloader.GetAvailableCoreWebView2BrowserVersionString("")
	if err != nil {
		return fmt.Errorf("检查 WebView2 运行时失败: %w", err)
	}
	if version != "" {
		return nil
	}

	text := "未检测到 Microsoft Edge WebView2 运行时，Lalinterm 无法启动。\n\n" +
		"是否打开官方下载页面？\n" +
		"下载 Evergreen Standalone Installer（x64），安装完成后重新运行本程序。"
	textPtr, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return err
	}
	titlePtr, err := windows.UTF16PtrFromString("Lalinterm")
	if err != nil {
		return err
	}
	ret, err := windows.MessageBox(0, textPtr, titlePtr, windows.MB_YESNO|windows.MB_ICONWARNING)
	if err != nil {
		return err
	}
	if ret == messageBoxYes {
		verbPtr, err := windows.UTF16PtrFromString("open")
		if err != nil {
			return err
		}
		urlPtr, err := windows.UTF16PtrFromString(webview2DownloadURL)
		if err != nil {
			return err
		}
		if err := windows.ShellExecute(0, verbPtr, urlPtr, nil, nil, windows.SW_SHOWNORMAL); err != nil {
			return fmt.Errorf("未安装 WebView2 运行时，且无法打开下载页面，请手动访问 %s: %w", webview2DownloadURL, err)
		}
	}
	return fmt.Errorf("未安装 Microsoft Edge WebView2 运行时，请从 %s 安装后重试", webview2DownloadURL)
}
