VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X github.com/masteradmin-ch/blackup/internal/version.Version=$(VERSION)
PREFIX  ?= $(HOME)/.local
UNITDIR ?= $(HOME)/.config/systemd/user

.PHONY: build test lint integration integration-prev check install uninstall gui-deps gui-dist gui-lint gui-test gui-build gui-e2e gui-desktop-e2e gen-ts check-gen doc-links site site-deps site-dev record

build:
	go build -ldflags "$(LDFLAGS)" -o bin/blackup ./cmd/blackup

test:
	go test -race ./...
	bash scripts/hub/lib_test.sh
	bash scripts/hub/create-service-user_test.sh
	bash scripts/install_test.sh
	bash scripts/check-doc-links_test.sh
	python3 -m unittest discover -s scripts/e2e/desk -p '*_test.py'
	PYTHONPATH=scripts/e2e/desk:test/desk python3 -m unittest discover -s test/desk -p '*_test.py'

lint:
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	go vet ./...
	go vet -tags integration ./test/...
	go tool staticcheck ./...
	go tool staticcheck -tags integration ./test/...
	@if command -v shellcheck >/dev/null; then shellcheck scripts/*.sh scripts/gui/*.sh scripts/e2e/emergency/*.sh scripts/hub/*.sh scripts/e2e/desk/image/*.sh test/desk/*.sh; \
	else echo "shellcheck not installed, skipping shell script lint"; fi
	$(MAKE) doc-links

doc-links:
	bash scripts/check-doc-links.sh README.md README.de.md docs/*.md $(wildcard docs/guide/*.md)

integration:
	@if [ -d test/integration ]; then \
		count=$${COUNT:-1}; \
		timeout=$${TIMEOUT:-$$(( count * 90 ))}; \
		go test -tags integration -race -count=$$count -timeout $${timeout}m ./test/integration/... ; \
	else echo "no integration tests yet"; fi

# The previous release must start on data this version wrote, and work together
# with it as hub and as client (required before a release): PREV_VERSION and PREV_SHA256 are its tag and checksum.
PREV_VERSION := v0.8.0
PREV_SHA256  := 0e504fcb8853835501b980b2f7b414261b0426dbadd16afb1364a233c9d17574
integration-prev:
	mkdir -p bin
	curl -fsSL --proto '=https' --proto-redir '=https' -o bin/blackup-prev https://github.com/masteradmin-ch/blackup/releases/download/$(PREV_VERSION)/blackup-linux-amd64
	echo "$(PREV_SHA256)  bin/blackup-prev" | sha256sum -c --quiet
	chmod 755 bin/blackup-prev
	BLACKUP_PREV_BIN=$(CURDIR)/bin/blackup-prev go test -tags integration -race -count=1 -timeout 20m -run '^(TestPreviousReleaseReadsOurData|TestPauseRollback|TestNewClientOldHub|TestOldClientNewHub|TestDowngradeAndReturn|TestIgnoredFromOlderDevice|TestIgnoredDeletedDuringUpdate|TestIgnoredOnOlderDevice)$$' ./test/integration

# GUI (Phase 4). npm ci only when the lock file changed.
gui/node_modules/.package-lock.json: gui/package-lock.json
	cd gui && npm ci

gui-deps: gui/node_modules/.package-lock.json

# Tauri's generate_context! needs gui/dist at compile time, so every cargo
# target depends on a fresh frontend build.
gui-dist: gui-deps
	cd gui && npm run build

# Short films of the window for the website, into out/record (scripts/record): SCENES="pause …", RECORD_ARGS="--theme light,dark --lang en,de".
# the films show the version, so it is the one of the release and not that of a commit
record: LDFLAGS = -X github.com/masteradmin-ch/blackup/internal/version.Version=v$$(sed -n 's/^  "version": "\(.*\)",/\1/p' gui/package.json)
record: build gui-dist
	cd scripts/record && npm ci --no-audit --no-fund && npm run record -- $(SCENES) $(RECORD_ARGS)

# TypeScript types for the GUI (Phase 4); check-gen fails when they are stale.
gen-ts:
	go tool tygo generate

check-gen: gen-ts
	@git diff --exit-code -- gui/src/lib/gen/model.ts >/dev/null && \
	  test -z "$$(git status --porcelain -- gui/src/lib/gen)" || \
	  { echo "gui/src/lib/gen/model.ts is stale or untracked: run make gen-ts and commit it"; exit 1; }

gui-lint: check-gen gui-dist
	cd gui && npm run check
	cd gui && npx tsc -p e2e --noEmit
	cd gui/src-tauri && cargo fmt --check && cargo clippy --all-targets --locked -- -D warnings

gui-test: gui-dist
	cd gui && npm test
	cd gui/src-tauri && cargo test --locked

# NO_STRIP: linuxdeploy's bundled strip fails on binaries from newer
# toolchains (.relr.dyn sections); the AppImage is fine without stripping.
gui-build: gui-deps
	cd gui && NO_STRIP=true npm run tauri -- build --bundles appimage
	install -Dm755 $$(ls gui/src-tauri/target/release/bundle/appimage/*.AppImage | head -n1) bin/blackup-gui.AppImage

# GUI end-to-end: debug app + two test daemons under xvfb (local only).
gui-e2e: build gui-deps
	cd gui && npm run tauri -- build --debug --no-bundle
	cd gui && dbus-run-session -- xvfb-run -a -s "-screen 0 1280x900x24" npm run e2e

# Desktop end-to-end suite (docs/development.md): APPIMAGE=…, DESK_DISTROS="fedora debian", COUNT=n, K=<pytest -k>.
gui-desktop-e2e:
	LDFLAGS='$(LDFLAGS)' bash test/desk/run.sh

# The documentation website (docs/development.md §9): SITE_FILMS=<folder with en/ and de/>, default site/films.
site/node_modules/.package-lock.json: site/package-lock.json
	cd site && npm ci

site-deps: site/node_modules/.package-lock.json

site: export ASTRO_TELEMETRY_DISABLED = 1
site: site-deps
	cd site && npm test && npm run build

# While writing: follows changes in docs/, and shows what is still missing in place of failing.
site-dev: export ASTRO_TELEMETRY_DISABLED = 1
site-dev: export SITE_ALLOW_MISSING_FILMS = 1
site-dev: export SITE_ALLOW_MISSING_PAGES = 1
site-dev: site-deps
	cd site && npm run dev

# check: alles lokal nacheinander (vor jedem Merge), CI prüft lint + test (+ gui-Job).
check: lint test gui-lint gui-test integration

install: build
	install -Dm755 bin/blackup $(PREFIX)/bin/blackup
	mkdir -p $(UNITDIR)
	sed "s|@BINDIR@|$(PREFIX)/bin|" packaging/systemd/blackup.service.in > $(UNITDIR)/blackup.service
	-systemctl --user daemon-reload
	@echo "Installed. Start with: systemctl --user enable --now blackup"

uninstall:
	-systemctl --user disable --now blackup
	rm -f $(PREFIX)/bin/blackup $(UNITDIR)/blackup.service
	-systemctl --user daemon-reload
