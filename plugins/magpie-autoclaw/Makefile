# AutoClaw CPA 插件（从 Magpie 移植，Oh-My-CPA 风格页面）
#
# 常用命令：
#   make test                                   # go test（无 C 编译器时走 !cgo 桩）
#   make build                                  # 为当前平台构建 c-shared 动态库到 build/
#   make build GOOS=linux GOARCH=amd64          # 交叉构建（需要对应平台 C 编译器）
#   make package VERSION=0.1.0                  # 构建并打成商店可安装的 zip
#
# Windows 本机没有 gcc 时，可借助 Zig 作为 C 编译器：
#   make build CC="zig cc -target x86_64-windows-gnu"

PLUGIN_ID ?= magpie-autoclaw
VERSION ?= 0.1.0
GOOS ?= $(shell go env GOOS)
GOARCH ?= $(shell go env GOARCH)
EXT = $(if $(filter windows,$(GOOS)),dll,$(if $(filter darwin,$(GOOS)),dylib,so))
LIB = $(PLUGIN_ID).$(EXT)
LDFLAGS ?= -s -w -X main.pluginVersion=$(VERSION)
BUILD_DIR ?= build
ZIP = $(PLUGIN_ID)_$(VERSION)_$(GOOS)_$(GOARCH).zip

.PHONY: test vet build package clean

test:
	cd go && go test ./...

vet:
	cd go && go vet ./...

build:
	mkdir -p $(BUILD_DIR)
	cd go && CGO_ENABLED=1 GOOS=$(GOOS) GOARCH=$(GOARCH) go build -trimpath -buildmode=c-shared -ldflags "$(LDFLAGS)" -o ../$(BUILD_DIR)/$(LIB) .
	rm -f $(BUILD_DIR)/$(PLUGIN_ID).h

package: build
	cd $(BUILD_DIR) && rm -f $(ZIP) && zip -q $(ZIP) $(LIB)

clean:
	rm -rf $(BUILD_DIR)
