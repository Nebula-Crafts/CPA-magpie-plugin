//go:build !cgo

package main

import "fmt"

// 无 CGO 的构建（如没有 C 编译器时的 `go test`）会排除 main.go，
// 这里补上被其他文件引用的 hostRPC 桩；单测全部注入 fakeSender，不会走到它。
func hostRPC(method string, payload any, result any) error {
	return fmt.Errorf("host callback %s unavailable without cgo", method)
}

func main() {}
