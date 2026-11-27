//go:build !windows

package main

// ensureWebView2Runtime 仅对 Windows 有意义，其它平台直接通过。
func ensureWebView2Runtime() error { return nil }
