.PHONY: server test-server linux-arm64

server:
	mkdir -p bin
	cd server-go && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o ../bin/chlovoid-server ./cmd/server

test-server:
	cd server-go && CGO_ENABLED=0 go test ./...

linux-arm64:
	mkdir -p bin
	cd server-go && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o ../bin/chlovoid-server-linux-arm64 ./cmd/server

.PHONY: web bundle

web:
	cd web-ui && npm run build
	cd web-ui && node pack.mjs

bundle: web
	$(MAKE) server

.PHONY: test-core

test-core: server
	cargo test --locked --manifest-path core-rust/Cargo.toml
	CHLOVOID_SERVER="$(CURDIR)/bin/chlovoid-server" cargo test --locked --manifest-path core-rust/Cargo.toml --test offline_sync -- --ignored

.PHONY: desktop test-desktop smoke

desktop:
	mkdir -p bin
	cargo build --release --locked --manifest-path desktop-rust/Cargo.toml
	cp desktop-rust/target/release/chlovoid-desktop bin/chlovoid-desktop

test-desktop:
	cargo test --locked --manifest-path desktop-rust/Cargo.toml

smoke: bundle
	npm --prefix web-ui run smoke

.PHONY: recovery package
recovery: server
	python3 tests/recovery.py

package: linux-arm64
	cd bin && tar -czf chlovoid-server-linux-arm64.tar.gz chlovoid-server-linux-arm64

.PHONY: bench
bench: server
	python3 -B tests/sizing.py
