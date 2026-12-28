BIN    := pcwatch
PREFIX ?= $(HOME)/.local
HOST   ?= homepc
GO     := CGO_ENABLED=0 go

.PHONY: build test bench install deploy uninstall clean

build:
	$(GO) build -trimpath -ldflags='-s -w' -o $(BIN) .

test:
	go vet ./...
	go test ./...

bench: ## cost of each kind of reading on this machine
	go test -run '^$$' -bench . -benchtime 0.3s -cpu 1

install: build
	install -Dm755 $(BIN) $(PREFIX)/bin/$(BIN)

deploy: build ## copy the collector to the PC being watched
	ssh $(HOST) 'mkdir -p ~/.local/bin'
	scp -q $(BIN) $(HOST):.local/bin/$(BIN).new
	ssh $(HOST) 'mv ~/.local/bin/$(BIN).new ~/.local/bin/$(BIN)'

uninstall:
	rm -f $(PREFIX)/bin/$(BIN)

clean:
	rm -f $(BIN)
