# ==============================================================================
# Build Metadata & Linker Flags
# ==============================================================================
DIST_DIR := dist
GO       := go

.PHONY: all clean test test-cover fmt tidy

all: clean tidy fmt test-cover

test:
	$(GO) test -race -v ./...

test-cover:
	@mkdir -p $(DIST_DIR)
	$(GO) test -race -coverprofile=$(DIST_DIR)/coverage.out ./...
	$(GO) tool cover -html=$(DIST_DIR)/coverage.out -o $(DIST_DIR)/coverage.html
	@echo "[COVER] Report generated at $(DIST_DIR)/coverage.html"

fmt:
	$(GO) fmt ./...

tidy:
	$(GO) mod tidy

clean:
	rm -rf $(DIST_DIR)
