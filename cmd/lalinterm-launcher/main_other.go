//go:build !linux

package main

import (
	"fmt"
	"os"
)

// 启动器只随 Linux 发布包提供，其它平台的构建目标不会用到它。
func main() {
	fmt.Fprintln(os.Stderr, "lalinterm-launcher 仅支持 Linux")
	os.Exit(1)
}
