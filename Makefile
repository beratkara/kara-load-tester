.PHONY: build build-cli build-gui build-all release clean

GO ?= go
LDFLAGS ?= -s -w
DIST_DIR ?= dist

CLI_LINUX := $(DIST_DIR)/kara-load-tester-linux-amd64
CLI_DARWIN := $(DIST_DIR)/kara-load-tester-darwin-arm64
CLI_WINDOWS := $(DIST_DIR)/kara-load-tester-windows-amd64.exe
GUI_LINUX := $(DIST_DIR)/kara-load-tester-gui-linux-amd64
GUI_DARWIN := $(DIST_DIR)/kara-load-tester-gui-darwin-arm64
GUI_WINDOWS := $(DIST_DIR)/kara-load-tester-gui-windows-amd64.exe

build:
	mkdir -p $(DIST_DIR)
	$(GO) build -o $(DIST_DIR)/kara-load-tester .

build-cli:
	mkdir -p $(DIST_DIR)
	GOOS=linux GOARCH=amd64 $(GO) build -ldflags="$(LDFLAGS)" -o $(CLI_LINUX) .
	GOOS=darwin GOARCH=arm64 $(GO) build -ldflags="$(LDFLAGS)" -o $(CLI_DARWIN) .
	GOOS=windows GOARCH=amd64 $(GO) build -ldflags="$(LDFLAGS)" -o $(CLI_WINDOWS) .

build-gui:
	mkdir -p $(DIST_DIR)
	GOOS=linux GOARCH=amd64 $(GO) build -ldflags="$(LDFLAGS)" -o $(GUI_LINUX) ./cmd/gui
	GOOS=darwin GOARCH=arm64 $(GO) build -ldflags="$(LDFLAGS)" -o $(GUI_DARWIN) ./cmd/gui
	GOOS=windows GOARCH=amd64 $(GO) build -ldflags="$(LDFLAGS)" -o $(GUI_WINDOWS) ./cmd/gui

build-all: build-cli build-gui

release: build-all
	tar -czf $(CLI_LINUX).tar.gz -C $(DIST_DIR) $(notdir $(CLI_LINUX))
	tar -czf $(CLI_DARWIN).tar.gz -C $(DIST_DIR) $(notdir $(CLI_DARWIN))
	zip -j $(CLI_WINDOWS).zip $(CLI_WINDOWS)
	tar -czf $(GUI_LINUX).tar.gz -C $(DIST_DIR) $(notdir $(GUI_LINUX))
	tar -czf $(GUI_DARWIN).tar.gz -C $(DIST_DIR) $(notdir $(GUI_DARWIN))
	zip -j $(GUI_WINDOWS).zip $(GUI_WINDOWS)

clean:
	rm -f $(DIST_DIR)/kara-load-tester
	rm -f $(CLI_LINUX)
	rm -f $(CLI_DARWIN)
	rm -f $(CLI_WINDOWS)
	rm -f $(GUI_LINUX)
	rm -f $(GUI_DARWIN)
	rm -f $(GUI_WINDOWS)
	rm -f $(CLI_LINUX).tar.gz
	rm -f $(CLI_DARWIN).tar.gz
	rm -f $(CLI_WINDOWS).zip
	rm -f $(GUI_LINUX).tar.gz
	rm -f $(GUI_DARWIN).tar.gz
	rm -f $(GUI_WINDOWS).zip
