APP := packforge
CMD := ./cmd/packforge
BIN_DIR := dist
RUN_DIR := run
DATA_DIR ?= ./data
LISTEN ?= 0.0.0.0:8005

.PHONY: build build-amd64 build-arm64 build-native start stop status logs clean test vet

# Build Linux binaries for the two supported Job target architectures.
build: build-amd64 build-arm64

build-amd64:
	mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o $(BIN_DIR)/$(APP)-linux-amd64 $(CMD)

build-arm64:
	mkdir -p $(BIN_DIR)
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o $(BIN_DIR)/$(APP)-linux-arm64 $(CMD)

# Build a binary for the machine on which make is running.
build-native:
	mkdir -p $(BIN_DIR)
	go build -trimpath -o $(BIN_DIR)/$(APP) $(CMD)

# Start one local instance in the background. The binary enforces its Debian/root
# prerequisites unless PACKFORGE_SKIP_PREREQ_CHECK=1 is explicitly supplied.
start: build-native
	mkdir -p $(RUN_DIR) $(DATA_DIR)
	@if test -f $(RUN_DIR)/$(APP).pid && kill -0 $$(cat $(RUN_DIR)/$(APP).pid) 2>/dev/null; then echo "$(APP) is already running (pid $$(cat $(RUN_DIR)/$(APP).pid))"; exit 1; fi
	@nohup env PACKFORGE_DATA_DIR="$(DATA_DIR)" PACKFORGE_LISTEN="$(LISTEN)" ./$(BIN_DIR)/$(APP) >$(RUN_DIR)/$(APP).log 2>&1 & echo $$! > $(RUN_DIR)/$(APP).pid
	@echo "$(APP) started (pid $$(cat $(RUN_DIR)/$(APP).pid), listening on $(LISTEN)"

stop:
	@if test ! -f $(RUN_DIR)/$(APP).pid; then echo "$(APP) is not running"; exit 0; fi
	@if kill -0 $$(cat $(RUN_DIR)/$(APP).pid) 2>/dev/null; then kill $$(cat $(RUN_DIR)/$(APP).pid); fi
	@rm -f $(RUN_DIR)/$(APP).pid
	@echo "$(APP) stopped"

status:
	@if test -f $(RUN_DIR)/$(APP).pid && kill -0 $$(cat $(RUN_DIR)/$(APP).pid) 2>/dev/null; then echo "$(APP) is running (pid $$(cat $(RUN_DIR)/$(APP).pid))"; else echo "$(APP) is not running"; fi

logs:
	tail -n 100 -f $(RUN_DIR)/$(APP).log

test:
	go test ./...

vet:
	go vet ./...

clean:
	rm -rf $(BIN_DIR) $(RUN_DIR)
