.PHONY: server test-server linux-arm64

server:
	mkdir -p bin
	cd server-go && CGO_ENABLED=0 go build -trimpath -o ../bin/chlovoid-server ./cmd/server

test-server:
	cd server-go && CGO_ENABLED=0 go test ./...

linux-arm64:
	mkdir -p bin
	cd server-go && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o ../bin/chlovoid-server-linux-arm64 ./cmd/server

.PHONY: web bundle

web:
	cd web-ui && npm run build
	rsync -a --delete web-ui/build/ server-go/webdist/

bundle: web
	$(MAKE) server

.PHONY: test-core

test-core: server
	cargo test --locked --manifest-path core-rust/Cargo.toml
	CHLOVOID_SERVER="$(CURDIR)/bin/chlovoid-server" cargo test --locked --manifest-path core-rust/Cargo.toml --test offline_sync -- --ignored
