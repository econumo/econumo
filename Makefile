.PHONY: desktop-windows desktop-windows-exe help web-install web-run web-test web-bundle web-lint go-build go-run go-test test-cover go-lint test test-engines test-repo-pgsql test-upgrade pg-ensure docker-up docker-down publish-dev swagger swagger-check ai-eval release-binaries ship-dist ship-publish desktop-run desktop-mac desktop-mac-dmg desktop-mac-dist desktop-mac-sandbox desktop-mac-store desktop-mac-build-number

# Default target
.DEFAULT_GOAL := help

# Show available targets
help:
	@echo "Backend (Go):"
	@echo "  make go-build     - Compile the binary to ./econumo (CGO off)"
	@echo "  make go-run       - Run the server locally (go run ./cmd/econumo serve, reads .env)"
	@echo "  make go-test      - Go SMOKE suite: unit + sqlite + lint + coverage gate (no deps)"
	@echo "  make go-lint      - build + vet + gofmt + OpenAPI-docs-fresh check"
	@echo "  make swagger      - Regenerate the OpenAPI docs (internal/web/apidoc/docs)"
	@echo ""
	@echo "Frontend (web/):"
	@echo "  make web-install      - Install web dependencies"
	@echo "  make web-run          - Start web development server"
	@echo "  make web-test         - Run web tests"
	@echo "  make web-lint         - Run web linter"
	@echo "  make web-bundle       - Bundle web for production"
	@echo ""
	@echo "Releases:"
	@echo "  make release-binaries - Cross-compile the downloadable release binaries (SPA embedded)"
	@echo "  make ship-dist        - Build the binaries and stage dist/ship/ (binaries + unit template + env example)"
	@echo "  make ship-publish VERSION=vX.Y.Z CHANNELS=latest - Publish dist/ship/ to R2 with ship (CHANNELS=dev alone for a dev publish)"
	@echo ""
	@echo "Desktop:"
	@echo "  make desktop-run      - Build the SPA and run the desktop app unbundled (cgo, Mac only)"
	@echo "  make desktop-mac      - Build the universal, ad-hoc signed dist/desktop/Econumo.app (DESKTOP_CHANNEL=mas: the Mac App Store flavour)"
	@echo "  make desktop-mac-sandbox - Re-sign the mas flavour ad hoc with the sandbox entitlements (for the smoke test)"
	@echo "  make desktop-mac-store   - Sign the mas flavour for the Mac App Store and write dist/desktop/Econumo-<version>.pkg"
	@echo "                         Needs MAS_APP_IDENTITY, MAS_INSTALLER_IDENTITY, MAS_PROFILE_PATH and the DESKTOP_BUILD the bundle was built with"
	@echo "  make desktop-mac-dmg  - Sign (Developer ID), notarize, staple dist/desktop/Econumo-<version>.dmg (desktop-mac-dist is an alias)"
	@echo "                         Needs SIGN_IDENTITY plus NOTARY_PROFILE, or ASC_KEY_ID + ASC_ISSUER_ID, or APPLE_ID + APP_SPECIFIC_PASSWORD + TEAM_ID (docs/desktop.md)"
	@echo "  make desktop-windows  - Build dist/desktop/windows/Econumo.exe and dist/desktop/Econumo-Setup-<version>.exe (pure Go + makensis, any OS)"
	@echo "  make desktop-windows-exe - Build dist/desktop/windows/Econumo.exe only (DESKTOP_CHANNEL=msstore: the Store flavour plus msix-assets/)"
	@echo ""
	@echo "Suite & stack:"
	@echo "  make test         - ALL tests: Go smoke + sqlite-vs-pgsql regression + release upgrades + frontend"
	@echo "  make test-upgrade - upgrade databases written by published releases (linux, network, git tags)"
	@echo "  make docker-up    - Start the stack (compose, builds from source)"
	@echo "  make docker-down  - Stop the stack"
	@echo "  make publish-dev  - Build the linux binaries and publish the dev channel to R2 (ship)"

# --- Frontend (web/) ---

web-install:
	@echo "Installing web dependencies..."
	cd web && pnpm install

web-run:
	@echo "Starting web development server..."
	cd web && pnpm dev

web-test:
	@echo "Running web tests..."
	cd web && pnpm test

web-lint:
	@echo "Running web linter..."
	cd web && pnpm lint

web-bundle:
	@echo "Bundling web for production..."
	cd web && pnpm build

# --- Backend (Go) ---

# Compile the self-contained binary to ./econumo (gitignored). CGO off so the
# pure-Go sqlite/pgx drivers are linked in, matching the production build.
# Depends on `swagger` so the embedded OpenAPI docs are always regenerated from
# the current handler annotations before the binary is built.
# Note: this does NOT build the frontend; the binary embeds whatever is in
# web/dist (go:embed) — the committed placeholder on a fresh checkout. For live
# frontend work use the Vite dev server (`make web-run`), which serves the SPA
# itself and proxies /api here; run `make release-binaries` to embed a freshly
# built SPA into standalone binaries.
go-build: swagger
	CGO_ENABLED=0 go build -o econumo ./cmd/econumo

# Cross-compile the downloadable release binaries exactly as the release
# workflow does: build the SPA with the version label (embedded via
# web/embed.go), then linux/amd64 + linux/arm64 binaries (CGO off, version
# stamped through ldflags) and SHA256SUMS into release-out/. VERSION
# defaults to dev for local verification of the artifact shape.
VERSION ?= dev
COMMIT ?= $(shell git rev-parse HEAD 2>/dev/null)
# The product-analytics stamp (internal/version): only ship-dist sets it, so
# a plain release-binaries build sends no analytics. A plain assignment, so an
# exported ANALYTICS_STAMP in the shell does not switch it on.
ANALYTICS_STAMP =
RELEASE_LDFLAGS = -s -w -X github.com/econumo/econumo/internal/version.Version=$(VERSION) -X github.com/econumo/econumo/internal/version.Commit=$(COMMIT) -X github.com/econumo/econumo/internal/version.Analytics=$(ANALYTICS_STAMP)

release-binaries: swagger
	cd web && pnpm install --frozen-lockfile && ECONUMO_VERSION=$(VERSION) ECONUMO_COMMIT=$(COMMIT) pnpm run build
	rm -rf release-out && mkdir -p release-out
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(RELEASE_LDFLAGS)" -o release-out/econumo-linux-amd64 ./cmd/econumo
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$(RELEASE_LDFLAGS)" -o release-out/econumo-linux-arm64 ./cmd/econumo
	cd release-out && sha256sum econumo-linux-amd64 econumo-linux-arm64 > SHA256SUMS

# The desktop app (cmd/desktop, docs/desktop.md): the macOS build needs cgo for
# its Cocoa/WebKit shell, so it builds only on a Mac with the Xcode command line
# tools; the Windows build is pure Go plus makensis and builds anywhere. Nothing
# here publishes: the desktop-*.yml workflows keep run artifacts. Its version is stamped like an edge build:
# the highest published release (needs gh), the commit as VERSION_REF. gh is
# asked once, and only when a desktop target is a goal (macOS ships make 3.81).
ifneq ($(filter desktop-%,$(MAKECMDGOALS)),)
DESKTOP_VERSION ?= $(shell GITHUB_REPOSITORY=econumo/econumo sh .github/scripts/latest-release.sh 2>/dev/null || echo dev)
DESKTOP_VERSION := $(DESKTOP_VERSION)
# The mas flavour's CFBundleVersion: days since 2026-01-01 plus 1, then the UTC
# hour and minute, all from one clock reading, so App Store Connect sees a new,
# higher build for every upload of one short version.
DESKTOP_BUILD ?= $(shell s=$$(date -u +%s); echo $$(( (s - 1767225600) / 86400 + 1 )).$$(( s % 86400 / 3600 )).$$(( s % 3600 / 60 )))
DESKTOP_BUILD := $(DESKTOP_BUILD)
endif
# The desktop-mac.yml workflow passes DESKTOP_ANALYTICS_STAMP=on (and
# desktop-windows.yml for the Store exe only): official builds send product
# analytics. desktop-run and a dmg built by
# hand stay silent; a plain assignment, so the environment cannot set it.
DESKTOP_ANALYTICS_STAMP =
DESKTOP_CHANNEL =
DESKTOP_LDFLAGS = -s -w -X github.com/econumo/econumo/internal/version.Version=$(DESKTOP_VERSION) -X github.com/econumo/econumo/internal/version.Commit=$(COMMIT) -X github.com/econumo/econumo/internal/version.Analytics=$(DESKTOP_ANALYTICS_STAMP) -X github.com/econumo/econumo/internal/version.Channel=$(DESKTOP_CHANNEL)
# CFBundleVersion must be numeric: vX.Y.Z loses its v, a dev build is 0.0.0.
DESKTOP_BUNDLE_VERSION = $(if $(filter v%,$(DESKTOP_VERSION)),$(patsubst v%,%,$(DESKTOP_VERSION)),0.0.0)
# The iPhone/iPad app's id (econumo/mobile): one App Store record holds both, so
# they can share the name Econumo. It cannot change once a build is uploaded.
DESKTOP_MAS_ID  := com.econumo.app
DESKTOP_BUNDLE_ID = $(if $(filter mas,$(DESKTOP_CHANNEL)),$(DESKTOP_MAS_ID),com.econumo.desktop)
DESKTOP_PLIST_BUILD = $(if $(filter mas,$(DESKTOP_CHANNEL)),$(DESKTOP_BUILD),$(DESKTOP_BUNDLE_VERSION))
DESKTOP_MAS_ENTITLEMENTS := deploy/desktop/macos/Econumo.mas.entitlements
DESKTOP_APP     := dist/desktop/Econumo.app
DESKTOP_ICONSET := dist/desktop/Econumo.iconset
DESKTOP_ICON    := web/public/icons/android-chrome-512x512.png
DESKTOP_MAC_ICON := deploy/desktop/icon-1024.png
# 13.0 is the Go toolchain's own macOS floor (cmd/link/internal/ld/macho.go).
DESKTOP_CGO     := CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=13.0
DESKTOP_DMG      = dist/desktop/Econumo-$(DESKTOP_VERSION).dmg
DESKTOP_PKG      = dist/desktop/Econumo-$(DESKTOP_VERSION).pkg
# Signing and notarization read only the environment (the maintainer's shell, or
# CI secrets with the same names): SIGN_IDENTITY, then the first notarization
# route that is set: NOTARY_PROFILE (a notarytool keychain profile), an App Store
# Connect API key (ASC_KEY_ID + ASC_ISSUER_ID; the .p8 at ASC_KEY_PATH, default
# ~/.appstoreconnect/private_keys/AuthKey_<id>.p8), or APPLE_ID +
# APP_SPECIFIC_PASSWORD + TEAM_ID. All stay shell variables ($$), so neither
# make's echo nor make -n prints their values.
DESKTOP_SIGN_READY = @if [ -z "$$SIGN_IDENTITY" ]; then echo "$@: export SIGN_IDENTITY (the full name shown by: security find-identity -v -p codesigning); see docs/desktop.md"; exit 1; fi
DESKTOP_SIGN_APP = codesign --force --options runtime --timestamp --entitlements deploy/desktop/macos/Econumo.entitlements --sign "$$SIGN_IDENTITY" "$(DESKTOP_APP)"
DESKTOP_ASC_KEY = $${ASC_KEY_PATH:-$$HOME/.appstoreconnect/private_keys/AuthKey_$$ASC_KEY_ID.p8}
DESKTOP_NOTARY_READY = @if [ -n "$$NOTARY_PROFILE" ]; then :; \
	elif [ -n "$$ASC_KEY_ID" ] && [ -n "$$ASC_ISSUER_ID" ]; then test -f "$(DESKTOP_ASC_KEY)" || { echo "$@: App Store Connect key file not found; set ASC_KEY_PATH to the AuthKey_*.p8"; exit 1; }; \
	elif [ -n "$$APPLE_ID" ] && [ -n "$$APP_SPECIFIC_PASSWORD" ] && [ -n "$$TEAM_ID" ]; then :; \
	else echo "$@: export NOTARY_PROFILE, or ASC_KEY_ID + ASC_ISSUER_ID (+ ASC_KEY_PATH), or APPLE_ID + APP_SPECIFIC_PASSWORD + TEAM_ID; see docs/desktop.md"; exit 1; fi
DESKTOP_NOTARIZE = if [ -n "$$NOTARY_PROFILE" ]; then xcrun notarytool submit "$(1)" --wait --keychain-profile "$$NOTARY_PROFILE"; \
	elif [ -n "$$ASC_KEY_ID" ] && [ -n "$$ASC_ISSUER_ID" ]; then xcrun notarytool submit "$(1)" --wait --key "$(DESKTOP_ASC_KEY)" --key-id "$$ASC_KEY_ID" --issuer "$$ASC_ISSUER_ID"; \
	else xcrun notarytool submit "$(1)" --wait --apple-id "$$APPLE_ID" --password "$$APP_SPECIFIC_PASSWORD" --team-id "$$TEAM_ID"; fi
DESKTOP_ON_MAC   = @test "$$(uname -s)" = Darwin || { echo "$@: macOS only (cgo with Cocoa/WebKit, lipo, codesign); see docs/desktop.md"; exit 1; }
DESKTOP_MAC_CHANNEL_OK = @case "$(DESKTOP_CHANNEL)" in ""|direct) ;; mas) echo "$(DESKTOP_BUILD)" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$$' || { echo "$@: DESKTOP_BUILD must be three integers (like 342.7.5), got '$(DESKTOP_BUILD)'"; exit 1; } ;; *) echo "$@: DESKTOP_CHANNEL must be empty, direct or mas on macOS"; exit 1 ;; esac
DESKTOP_IS_MAS = @test "$$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIdentifier' "$(DESKTOP_APP)/Contents/Info.plist" 2>/dev/null)" = "$(DESKTOP_MAS_ID)" || { echo "$@: $(DESKTOP_APP) is not the mas flavour; run make desktop-mac DESKTOP_CHANNEL=mas first"; exit 1; }
# Both slices, each with the 13.0 floor; lipo's order is not part of the check.
DESKTOP_CHECK_SLICES = @bin="$(DESKTOP_APP)/Contents/MacOS/Econumo"; \
	archs="$$(lipo -archs "$$bin")" || exit 1; echo "lipo -archs: $$archs"; \
	test "$$(printf '%s\n' $$archs | sort | tr '\n' ' ')" = "arm64 x86_64 " || { echo "$@: want the slices x86_64 arm64, got: $$archs"; exit 1; }; \
	for a in x86_64 arm64; do \
		build="$$(vtool -arch $$a -show-build "$$bin")" || exit 1; echo "$$build"; \
		test "$$(printf '%s\n' "$$build" | awk '$$1 == "minos" { print $$2 }')" = "13.0" || { echo "$@: the $$a slice's minos is not 13.0"; exit 1; }; \
	done
DESKTOP_WEB      = cd web && pnpm install --frozen-lockfile && ECONUMO_VERSION=$(DESKTOP_VERSION) ECONUMO_COMMIT=$(COMMIT) pnpm run build && pnpm run build:desktop

desktop-run:
	$(DESKTOP_ON_MAC)
	$(DESKTOP_WEB)
	@# Web Inspector may attach only to this dev run, never to a built app.
	$(DESKTOP_CGO) CGO_CFLAGS="-O2 -g -DECONUMO_DESKTOP_INSPECTABLE" go run -ldflags "$(DESKTOP_LDFLAGS)" ./cmd/desktop

desktop-mac:
	$(DESKTOP_ON_MAC)
	$(DESKTOP_MAC_CHANNEL_OK)
	$(DESKTOP_WEB)
	@# Only the bundle: a dmg built earlier stays next to it.
	rm -rf "$(DESKTOP_APP)" "$(DESKTOP_ICONSET)"
	mkdir -p "$(DESKTOP_APP)/Contents/MacOS" "$(DESKTOP_APP)/Contents/Resources" "$(DESKTOP_ICONSET)"
	$(DESKTOP_CGO) GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "$(DESKTOP_LDFLAGS)" -o dist/desktop/econumo-darwin-arm64 ./cmd/desktop
	$(DESKTOP_CGO) GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags "$(DESKTOP_LDFLAGS)" -o dist/desktop/econumo-darwin-amd64 ./cmd/desktop
	lipo -create -output "$(DESKTOP_APP)/Contents/MacOS/Econumo" dist/desktop/econumo-darwin-arm64 dist/desktop/econumo-darwin-amd64
	rm -f dist/desktop/econumo-darwin-arm64 dist/desktop/econumo-darwin-amd64
	sed -e 's/__BUNDLE_ID__/$(DESKTOP_BUNDLE_ID)/g' -e 's/__BUILD__/$(DESKTOP_PLIST_BUILD)/g' -e 's/__VERSION__/$(DESKTOP_BUNDLE_VERSION)/g' deploy/desktop/macos/Info.plist > "$(DESKTOP_APP)/Contents/Info.plist"
	@for s in 16 32 128 256 512; do \
		sips -s format png -z $$s $$s "$(DESKTOP_MAC_ICON)" --out "$(DESKTOP_ICONSET)/icon_$${s}x$${s}.png" >/dev/null || exit 1; \
		sips -s format png -z $$((s * 2)) $$((s * 2)) "$(DESKTOP_MAC_ICON)" --out "$(DESKTOP_ICONSET)/icon_$${s}x$${s}@2x.png" >/dev/null || exit 1; \
	done
	iconutil -c icns -o "$(DESKTOP_APP)/Contents/Resources/Econumo.icns" "$(DESKTOP_ICONSET)"
	rm -r dist/desktop/Econumo.iconset
	codesign --force --sign - "$(DESKTOP_APP)"
	@echo "Built $(DESKTOP_APP) ($(DESKTOP_VERSION), $(DESKTOP_BUNDLE_ID) build $(DESKTOP_PLIST_BUILD), ad-hoc signed)"

desktop-mac-dmg:
	$(DESKTOP_ON_MAC)
	@case "$(DESKTOP_CHANNEL)" in ""|direct) ;; *) echo "$@: the dmg is the direct download; DESKTOP_CHANNEL must be empty or direct"; exit 1 ;; esac
	$(DESKTOP_SIGN_READY)
	$(DESKTOP_NOTARY_READY)
	$(MAKE) desktop-mac DESKTOP_VERSION=$(DESKTOP_VERSION) DESKTOP_CHANNEL=$(DESKTOP_CHANNEL) DESKTOP_ANALYTICS_STAMP=$(DESKTOP_ANALYTICS_STAMP) DESKTOP_BUILD=$(DESKTOP_BUILD)
	$(DESKTOP_SIGN_APP)
	rm -f "$(DESKTOP_DMG)" dist/desktop/Econumo.dmg
	@# create-dmg is the npm one (npm install -g create-dmg); Homebrew's tool of
	@# the same name takes other arguments, so its help text picks it, and the
	@# file it should have written (not its exit status, non-zero also when only
	@# its own signing failed) decides whether hdiutil builds the dmg instead.
	if command -v create-dmg >/dev/null 2>&1 && create-dmg --help 2>&1 | grep -q -- --no-version-in-filename; then \
		create-dmg "$(DESKTOP_APP)" dist/desktop --overwrite --no-version-in-filename --identity="$$SIGN_IDENTITY" || true; \
	fi; \
	if [ -f dist/desktop/Econumo.dmg ]; then \
		mv dist/desktop/Econumo.dmg "$(DESKTOP_DMG)"; \
	else \
		rm -rf dist/desktop/dmg && mkdir -p dist/desktop/dmg && \
		ditto "$(DESKTOP_APP)" dist/desktop/dmg/Econumo.app && \
		ln -s /Applications dist/desktop/dmg/Applications && \
		hdiutil create -volname Econumo -srcfolder dist/desktop/dmg -format UDZO -ov "$(DESKTOP_DMG)" && \
		rm -r dist/desktop/dmg; \
	fi
	codesign --force --timestamp --sign "$$SIGN_IDENTITY" "$(DESKTOP_DMG)"
	$(call DESKTOP_NOTARIZE,$(DESKTOP_DMG))
	xcrun stapler staple "$(DESKTOP_DMG)"
	xcrun stapler staple "$(DESKTOP_APP)"
	spctl --assess --type open --context context:primary-signature --verbose "$(DESKTOP_DMG)"
	@echo "Built $(DESKTOP_DMG) (signed, notarized, stapled)"

desktop-mac-dist: desktop-mac-dmg

# CI reads DESKTOP_BUILD once here and passes that value to every later step.
desktop-mac-build-number:
	@echo $(DESKTOP_BUILD)

# The smoke test's build: the App Sandbox entitlements without the profile's
# two, which an ad-hoc signature cannot carry.
desktop-mac-sandbox:
	$(DESKTOP_ON_MAC)
	$(DESKTOP_IS_MAS)
	codesign --force --sign - --entitlements $(DESKTOP_MAS_ENTITLEMENTS) "$(DESKTOP_APP)"
	codesign --verify --deep --strict --verbose=2 "$(DESKTOP_APP)"
	$(DESKTOP_CHECK_SLICES)
	@echo "Re-signed $(DESKTOP_APP) ad hoc with the sandbox entitlements"

# Signs the bundle desktop-mac DESKTOP_CHANNEL=mas built (it never builds, so
# the pkg holds exactly what the smoke ran) and packages it for App Store
# Connect. Reads only the environment: MAS_APP_IDENTITY ("Apple Distribution:
# ..."), MAS_INSTALLER_IDENTITY ("3rd Party Mac Developer Installer: ..."),
# MAS_PROFILE_PATH (the Mac App Store provisioning profile). Extended
# attributes are cleared before signing: a profile downloaded in a browser
# carries com.apple.quarantine, and App Store Connect rejects a package with it
# (ITMS-91109).
desktop-mac-store:
	$(DESKTOP_ON_MAC)
	@if [ -z "$$MAS_APP_IDENTITY" ] || [ -z "$$MAS_INSTALLER_IDENTITY" ] || [ -z "$$MAS_PROFILE_PATH" ]; then echo "$@: export MAS_APP_IDENTITY, MAS_INSTALLER_IDENTITY and MAS_PROFILE_PATH; see docs/desktop.md"; exit 1; fi
	@test -f "$$MAS_PROFILE_PATH" || { echo "$@: MAS_PROFILE_PATH is not a file"; exit 1; }
	$(DESKTOP_IS_MAS)
	@got="$$(/usr/libexec/PlistBuddy -c 'Print :CFBundleVersion' "$(DESKTOP_APP)/Contents/Info.plist")"; test "$$got" = "$(DESKTOP_BUILD)" || { echo "$@: the bundle's build is $$got, not DESKTOP_BUILD=$(DESKTOP_BUILD); pass the value it was built with"; exit 1; }
	@got="$$(/usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' "$(DESKTOP_APP)/Contents/Info.plist")"; test "$$got" = "$(DESKTOP_BUNDLE_VERSION)" || { echo "$@: the bundle's version is $$got, not $(DESKTOP_BUNDLE_VERSION) (DESKTOP_VERSION=$(DESKTOP_VERSION))"; exit 1; }
	@set -e; \
	profile="$$(mktemp)"; ent="$$(mktemp)"; \
	trap 'rm -f "$$profile" "$$ent"' EXIT; \
	security cms -D -i "$$MAS_PROFILE_PATH" > "$$profile"; \
	app_id="$$(/usr/libexec/PlistBuddy -c 'Print :Entitlements:com.apple.application-identifier' "$$profile")"; \
	team_id="$$(/usr/libexec/PlistBuddy -c 'Print :Entitlements:com.apple.developer.team-identifier' "$$profile")"; \
	case "$$app_id" in *.$(DESKTOP_MAS_ID)) ;; *) echo "$@: the profile's application identifier $$app_id does not end in .$(DESKTOP_MAS_ID)"; exit 1 ;; esac; \
	test -n "$$team_id" || { echo "$@: the profile has no team identifier"; exit 1; }; \
	cp $(DESKTOP_MAS_ENTITLEMENTS) "$$ent"; \
	/usr/libexec/PlistBuddy -c "Add :com.apple.application-identifier string $$app_id" -c "Add :com.apple.developer.team-identifier string $$team_id" "$$ent"; \
	cp "$$MAS_PROFILE_PATH" "$(DESKTOP_APP)/Contents/embedded.provisionprofile"; \
	xattr -cr "$(DESKTOP_APP)"; \
	codesign --force --options runtime --timestamp --entitlements "$$ent" --sign "$$MAS_APP_IDENTITY" "$(DESKTOP_APP)"
	codesign --verify --deep --strict --verbose=2 "$(DESKTOP_APP)"
	@! xattr -r "$(DESKTOP_APP)" | grep -q com.apple.quarantine || { echo "$@: a file in $(DESKTOP_APP) carries com.apple.quarantine, which App Store Connect rejects (ITMS-91109)"; exit 1; }
	$(DESKTOP_CHECK_SLICES)
	rm -f "$(DESKTOP_PKG)"
	productbuild --sign "$$MAS_INSTALLER_IDENTITY" --component "$(DESKTOP_APP)" /Applications "$(DESKTOP_PKG)"
	pkgutil --check-signature "$(DESKTOP_PKG)"
	@echo "Built $(DESKTOP_PKG) ($(DESKTOP_MAS_ID) $(DESKTOP_BUNDLE_VERSION) build $(DESKTOP_BUILD))"

# Windows: Econumo.exe (GUI subsystem, icon, DPI manifest and version info from
# a go-winres .syso generated here, never committed), then the per-user NSIS
# installer. WINDOWS_SIGN_CMD, when set, signs both: it is run with the file
# path appended and read only as a shell variable, so make never prints it.
# desktop-windows-exe DESKTOP_CHANNEL=msstore also writes the MSIX logos, which
# deploy/desktop/windows/msix.ps1 packs on Windows; it never signs, because the
# Store signs the package.
DESKTOP_WIN_DIR      := dist/desktop/windows
DESKTOP_WIN_EXE      := $(DESKTOP_WIN_DIR)/Econumo.exe
DESKTOP_WIN_ASSETS   := $(DESKTOP_WIN_DIR)/msix-assets
DESKTOP_WIN_SYSO     := cmd/desktop/rsrc_windows_amd64.syso
DESKTOP_WIN_SETUP     = dist/desktop/Econumo-Setup-$(DESKTOP_VERSION).exe
DESKTOP_WIN_VERSION4  = $(DESKTOP_BUNDLE_VERSION).0
GO_WINRES_VERSION    := v0.3.3
DESKTOP_WIN_SIGN      = if [ -n "$$WINDOWS_SIGN_CMD" ]; then sh -c "$$WINDOWS_SIGN_CMD \"\$$1\"" sign "$(1)" || exit 1; fi

desktop-windows-exe:
	@case "$(DESKTOP_CHANNEL)" in ""|direct|msstore) ;; *) echo "$@: DESKTOP_CHANNEL must be empty, direct or msstore on Windows"; exit 1 ;; esac
	$(DESKTOP_WEB)
	rm -rf "$(DESKTOP_WIN_DIR)" && mkdir -p "$(DESKTOP_WIN_DIR)"
	go run github.com/tc-hib/go-winres@$(GO_WINRES_VERSION) make --in deploy/desktop/windows/winres.json --out cmd/desktop/rsrc --arch amd64 \
		--product-version $(DESKTOP_WIN_VERSION4) --file-version $(DESKTOP_WIN_VERSION4)
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(DESKTOP_LDFLAGS) -H windowsgui" -o "$(DESKTOP_WIN_EXE)" ./cmd/desktop; \
		status=$$?; rm -f "$(DESKTOP_WIN_SYSO)"; exit $$status
	@if [ "$(DESKTOP_CHANNEL)" = msstore ]; then go run ./deploy/desktop/windows/mkico -logos "$(DESKTOP_ICON)" "$(DESKTOP_WIN_ASSETS)" || exit 1; fi
	@echo "Built $(DESKTOP_WIN_EXE) ($(DESKTOP_VERSION), channel $(or $(DESKTOP_CHANNEL),direct))"

desktop-windows:
	@case "$(DESKTOP_CHANNEL)" in ""|direct) ;; *) echo "$@: the installer is the direct download; DESKTOP_CHANNEL must be empty or direct"; exit 1 ;; esac
	@command -v makensis >/dev/null || { echo "$@: needs makensis (apt install nsis, or brew install makensis); see docs/desktop.md"; exit 1; }
	$(MAKE) desktop-windows-exe DESKTOP_VERSION=$(DESKTOP_VERSION) DESKTOP_CHANNEL=$(DESKTOP_CHANNEL) DESKTOP_ANALYTICS_STAMP=$(DESKTOP_ANALYTICS_STAMP)
	@$(call DESKTOP_WIN_SIGN,$(DESKTOP_WIN_EXE))
	go run ./deploy/desktop/windows/mkico "$(DESKTOP_ICON)" "$(DESKTOP_WIN_DIR)/Econumo.ico" "$(DESKTOP_WIN_DIR)/sidebar.bmp"
	makensis -V2 -DVERSION="$(DESKTOP_VERSION)" -DVERSION4="$(DESKTOP_WIN_VERSION4)" \
		-DEXE="$(CURDIR)/$(DESKTOP_WIN_EXE)" -DICON="$(CURDIR)/$(DESKTOP_WIN_DIR)/Econumo.ico" -DSIDEBAR="$(CURDIR)/$(DESKTOP_WIN_DIR)/sidebar.bmp" \
		-DOUTFILE="$(CURDIR)/$(DESKTOP_WIN_SETUP)" deploy/desktop/windows/econumo.nsi
	@$(call DESKTOP_WIN_SIGN,$(DESKTOP_WIN_SETUP))
	@echo "Built $(DESKTOP_WIN_SETUP) ($(DESKTOP_VERSION)$$([ -n "$$WINDOWS_SIGN_CMD" ] && echo ", signed" || echo ", unsigned"))"

# Run the server locally without Docker. All configuration (PORT, DATABASE_URL, …)
# comes from ./.env, which the binary auto-loads — copy .env.example to .env first.
# Migrations run on boot and the JWT keypair is generated if missing.
# Regenerates the OpenAPI docs first (see go-build).
go-run: swagger
	go run ./cmd/econumo serve

# The test suite is split into two tiers:
#
#   make go-test     SMOKE: unit + sqlite + lint + coverage gate. Fast, zero
#                    external dependencies. Run this constantly / before commit.
#   make test        FULL: everything in go-test PLUS the sqlite-vs-pgsql
#                    engine comparison against a real PostgreSQL PLUS the
#                    release upgrade suite (linux; needs network and the git
#                    tags) PLUS the frontend suite. Run before merging / releasing.
#
# The granular targets below (test-cover, test-engines, go-lint) remain as the
# building blocks the two tiers compose.

# ---- SMOKE (unit + sqlite, no dependencies) -------------------------------

# Smoke suite: lint + the sqlite-only tests with a coverage gate. The everyday
# command; no external dependencies.
go-test: go-lint test-cover
	@echo "SMOKE suite passed (unit + sqlite, no external deps)."

# Coverage threshold for test-cover (true cross-package %). Override on the
# command line: make test-cover GO_COVER_MIN=70
GO_COVER_MIN ?= 80

# Coverage denominator: all internal packages EXCEPT the sqlc-generated code
# (internal/infra/storage/sqlc/gen/**). That code is machine-generated and its
# PostgreSQL half runs only under `make test` (which the smoke gate does
# not), so counting it here measured the codegen, not our code, and diluted the
# gate by ~5 points. Excluding generated code from coverage is standard; the
# gen packages are still built and exercised — just not scored here.
# tr+sed instead of `paste -sd,`: BSD paste (macOS) rejects the GNU-style
# combined flags and a missing file operand, silently emptying the list.
COVERPKG := $(shell go list ./internal/... | grep -v '/sqlc/gen/' | tr '\n' ',' | sed 's/,$$//')

# Fast suite WITH a coverage gate: measures true cross-package coverage of all
# non-generated internal packages and fails if it drops below GO_COVER_MIN.
#
# -count=1 forces every package's tests to actually run. Without it, `go test`
# replays cached results — and a cached package's coverage is printed but NOT
# merged into -coverprofile, so the total silently undercounts whenever the test
# cache is warm (e.g. CI restoring the Go build cache between runs). That made the
# gate nondeterministic: the same commit scored ~66% cold and ~63% warm. Forcing
# a fresh run keeps the merged profile complete and the gate reproducible.
test-cover:
	CGO_ENABLED=0 go test -count=1 ./... -coverpkg=$(COVERPKG) -coverprofile=coverage.out
	go tool cover -func=coverage.out | tail -1
	@pct=$$(go tool cover -func=coverage.out | tail -1 | grep -oE '[0-9]+\.[0-9]+' | tail -1); \
		echo "total coverage: $$pct% (min $(GO_COVER_MIN)%)"; \
		awk "BEGIN{exit !($$pct >= $(GO_COVER_MIN))}" || \
		{ echo "FAIL: coverage $$pct% is below the $(GO_COVER_MIN)% gate"; exit 1; }

# Lint gate: build, vet, gofmt check (fails if any file is unformatted), and an
# OpenAPI-docs-fresh check (fails if the committed docs are stale vs the current
# annotations — keeps the published spec honest; run `make swagger` to fix).
go-lint: swagger-check
	CGO_ENABLED=0 go build ./...
	CGO_ENABLED=0 go vet ./...
	@unformatted=$$(gofmt -l . | grep -v '/gen/' || true); \
		if [ -n "$$unformatted" ]; then echo "gofmt needed:"; echo "$$unformatted"; exit 1; fi; \
		echo "gofmt: clean"

# ---- OpenAPI docs (swaggo/swag) -------------------------------------------

# swag is pinned to the version in go.mod so generation is reproducible (the
# go:generate directive in internal/web/apidoc/doc.go uses @latest for ad-hoc
# runs; the build pipeline uses this pinned version). `go run <pkg>@<ver>` needs
# the module cache (network on first use).
SWAG_VERSION := $(shell go list -m -f '{{.Version}}' github.com/swaggo/swag 2>/dev/null || echo v1.16.6)
SWAG_INIT     = go run github.com/swaggo/swag/cmd/swag@$(SWAG_VERSION) init -g doc.go -d .,../../user,../../currency,../../account,../../category,../../tag,../../label,../../payee,../../transaction,../../connection,../../budget,../../recurring,../../system,../../imports,../../oauth,../../authserver,../../audit,../../debt,../../desktop,../../onboarding,../../notification,../../model --parseInternal --parseDependency

# Regenerate the committed OpenAPI docs from the handler/DTO annotations. This is
# a prerequisite of go-build / go-run / publish-dev / up so a built artifact never
# embeds stale docs.
swagger:
	@echo "Regenerating OpenAPI docs (swag $(SWAG_VERSION))..."
	cd internal/web/apidoc && $(SWAG_INIT) -o ./docs

# Fail if the committed docs differ from a fresh generation (stale annotations
# not regenerated + committed). Generates into a temp dir and diffs, so it never
# mutates the working tree. Wired into go-lint (and thus `make test` / CI).
swagger-check:
	@tmp=$$(mktemp -d); \
		( cd internal/web/apidoc && $(SWAG_INIT) -o "$$tmp" >/dev/null 2>&1 ) || \
			{ echo "FAIL: could not run swag (need network/module cache for swag $(SWAG_VERSION))"; rm -rf "$$tmp"; exit 1; }; \
		if ! diff -q "$$tmp/swagger.json" internal/web/apidoc/docs/swagger.json >/dev/null 2>&1; then \
			echo "FAIL: OpenAPI docs are stale — run 'make swagger' and commit the result"; rm -rf "$$tmp"; exit 1; fi; \
		rm -rf "$$tmp"; echo "swagger: docs up to date"

# ---- REGRESSION building blocks (sqlite-vs-pgsql comparison) --------------

# Where the pgsql tiers find PostgreSQL. If DATABASE_TEST_PGSQL_URL is set
# in the environment it is used as-is; otherwise it points at the compose
# `postgres` service (which ships commented out — see pg-ensure / docker-compose.yml).
DATABASE_TEST_PGSQL_URL ?= postgres://econumo:econumo@localhost:5432/econumo_test?sslmode=disable

# Ensure the throwaway `econumo_test` database exists in the compose `postgres`
# service. That service ships commented out (the app defaults to SQLite), so this
# is best-effort: if it isn't enabled, print an actionable NOTE and continue —
# the pgsql tiers then use whatever DATABASE_TEST_PGSQL_URL points at (and SKIP if
# it's unreachable). When the service IS enabled, start it and create the DB.
pg-ensure:
	@if ! docker compose config --services 2>/dev/null | grep -qx postgres; then \
		echo "NOTE: the compose 'postgres' service is disabled (commented out in docker-compose.yml)."; \
		echo "      Uncomment it to auto-provision here, or set DATABASE_TEST_PGSQL_URL to an existing Postgres."; \
	else \
		docker compose up -d postgres >/dev/null 2>&1 || true; \
		docker compose exec -T postgres psql -U econumo -d econumo -tAc \
			"SELECT 1 FROM pg_database WHERE datname='econumo_test'" 2>/dev/null | grep -q 1 \
			|| docker compose exec -T postgres psql -U econumo -d econumo -c "CREATE DATABASE econumo_test" \
			|| echo "NOTE: could not auto-create econumo_test (set DATABASE_TEST_PGSQL_URL to an existing DB)"; \
	fi

# Engine-comparison suite: runs each repo operation against BOTH sqlite and the
# PostgreSQL at DATABASE_TEST_PGSQL_URL and asserts identical results. The pgsql
# half SKIPS if the URL is empty/unreachable; the sqlite half still runs.
# The other tagged tests run in test-repo-pgsql: outside this package a tagged
# test either skips on SQLite or opens both engines itself, so ./... here only
# repeated the SQLite suite.
test-engines:
	CGO_ENABLED=0 DATABASE_TEST_PGSQL_URL='$(DATABASE_TEST_PGSQL_URL)' \
		go test -tags enginecompare -count=1 ./internal/test/enginecompare/

# Run the SAME repo/unit test suite that the smoke gate runs against sqlite, but
# against PostgreSQL: DBTEST_ENGINE=pgsql makes dbtest.New open Postgres (each
# test in its own database, cloned from a pre-migrated template), so every
# repository/integration test exercises the real pgsql adapters + generated
# pgsql queries — the code the sqlite-only smoke gate can't reach. Skips
# per-test when DATABASE_TEST_PGSQL_URL is unreachable. The role needs CREATEDB.
# PG_SHARD=1/2 runs every 2nd package of the sorted list starting at the 1st; CI
# runs the shards in parallel. Empty runs every package.
PG_SHARD ?=

test-repo-pgsql:
	@pkgs=$$(CGO_ENABLED=0 go list -tags enginecompare ./internal/...) || exit 1; \
	pkgs=$$(printf '%s\n' "$$pkgs" | grep -vE '/sqlc/gen/|/test/enginecompare$$' | sort); \
	shard='$(PG_SHARD)'; \
	if [ -n "$$shard" ]; then \
		i=$${shard%%/*}; n=$${shard#*/}; \
		if ! printf '%s\n' "$$shard" | grep -qE '^[1-9][0-9]*/[1-9][0-9]*$$' || [ "$$i" -gt "$$n" ]; then \
			echo "test-repo-pgsql: PG_SHARD must be i/n with 1 <= i <= n, got '$$shard'" >&2; exit 2; \
		fi; \
		pkgs=$$(printf '%s\n' "$$pkgs" | awk -v i="$$i" -v n="$$n" '(NR-1) % n == i-1'); \
	fi; \
	if [ -z "$$pkgs" ]; then \
		echo "test-repo-pgsql: no packages for PG_SHARD='$$shard'" >&2; exit 1; \
	fi; \
	echo "go test -tags enginecompare -count=1" $$pkgs; \
	CGO_ENABLED=0 DBTEST_ENGINE=pgsql DATABASE_TEST_PGSQL_URL='$(DATABASE_TEST_PGSQL_URL)' \
		go test -tags enginecompare -count=1 $$pkgs

# Release upgrade suite: boots the newest patch of every minor line's published
# linux binary on an empty database (SQLite, and PostgreSQL at
# DATABASE_TEST_PGSQL_URL when it answers), seeds it through the API, then
# upgrades it with this checkout's binary and checks schema, migration order,
# credentials, reads and writes (internal/test/upgradetest). Needs the release
# tags (git fetch --tags) and network for the first download of each release;
# binaries are cached in ECONUMO_UPGRADE_CACHE (default: the user cache dir).
# ECONUMO_UPGRADE_FROM=v1.5.2,v1.6.1 picks the source releases by hand. Linux
# only (releases publish linux binaries); elsewhere it skips.
test-upgrade:
	CGO_ENABLED=0 DATABASE_TEST_PGSQL_URL='$(DATABASE_TEST_PGSQL_URL)' \
		go test -tags upgrade -v -timeout 30m -count=1 ./internal/test/upgradetest/

# AI eval suite: sends the real AI prompts to the provider in ECONUMO_AI_DSN
# (an openrouter://<key>@openrouter.ai DSN; without a query the suite adds aieval.EvalQuery) and
# fails an area (per language) that passes under 90% of its cases. Skips
# without the variable. Never part of go-test/test: it costs money and depends
# on a model. AIEVAL_TABLE / AIEVAL_FAILURES name the Markdown files the
# results go to (temporary files by default).
ai-eval:
	@t="$${AIEVAL_TABLE:-$$(mktemp)}"; f="$${AIEVAL_FAILURES:-$$(mktemp)}"; : > "$$t"; : > "$$f"; \
	AIEVAL_TABLE="$$t" AIEVAL_FAILURES="$$f" CGO_ENABLED=0 \
		go test -tags aieval -count=1 -timeout 15m -run AIEval -v ./internal/imports/ ./internal/onboarding/ ./internal/transaction/; s=$$?; \
	printf '\n| Area | Passed | Rate | Threshold | Status |\n|---|---|---|---|---|\n'; cat "$$t"; \
	if [ -s "$$f" ]; then printf '\nFailed cases:\n'; cat "$$f"; fi; exit $$s

# --- Suite & stack (full tests, docker, publishing) ------------------------

# Full suite: the Go smoke suite + the engine-comparison suite against a real
# PostgreSQL + the frontend suite. Provide Postgres one of two ways: uncomment
# the `postgres` service in docker-compose.yml (pg-ensure then starts it and
# creates the test DB), or set DATABASE_TEST_PGSQL_URL to any reachable Postgres.
test: go-test pg-ensure test-engines test-repo-pgsql test-upgrade web-test
	@echo "FULL suite passed (Go smoke + sqlite-vs-pgsql comparison + repo suite on PostgreSQL + release upgrades + frontend)."

# Start the stack locally, building the image from source (host port 8181).
# Regenerates the OpenAPI docs first so the built image embeds the current spec.
docker-up: swagger
	ECONUMO_COMMIT=$(COMMIT) docker compose up -d --build

# Stop the stack.
docker-down:
	docker compose down --remove-orphans

# `make publish-dev` cross-compiles the release binaries and publishes them as
# the "dev" channel to the private R2 bucket (see ship-publish). No docker
# image: images ("latest" + vX.Y.Z) are published by the GitHub release
# workflow only.
publish-dev:
	@$(MAKE) ship-dist
	@$(MAKE) ship-publish VERSION=dev CHANNELS=dev

# --- ship (https://github.com/dmtrkzntsv/ship) -------------------------------

# Publish the linux binaries with the systemd unit template and env example
# (deploy/ship/) to the private R2 bucket with ship, which hosts install and
# update from (`ship install econumo`, `ship update econumo`). Two targets:
#
#   make ship-dist VERSION=v1.2.3                     # build (version stamped) + stage dist/ship/
#   make ship-publish VERSION=v1.2.3 CHANNELS=latest  # immutable version (+ channels)
#   make ship-dist && make ship-publish CHANNELS=dev  # the moving dev channel only
#
# Channels: `latest` (newest release), `dev` (manual, any branch) and `edge`
# (main's head, published by .github/workflows/publish-edge.yml on every push
# to main and on every release of the newest version). ship accepts any channel
# name.
#
# ship-dist runs release-binaries and stages the flat folder ship expects in
# dist/ship/: econumo-linux-{amd64,arm64}, econumo.service and
# econumo.env.example, nothing else (release-out/ also carries the GitHub
# release's SHA256SUMS; ship writes its own). With SHIP_SKIP_BUILD=1 it builds
# nothing: binaries are taken from release-out/ when present there (CI builds
# them in their own step), else they must already be in dist/ship/.
#
# ship-publish does not build. VERSION=dev (the default) publishes no
# immutable version, only the channels; any other VERSION is published as an
# immutable version, refused if it already exists with different files.
# CHANNELS is a comma-separated list of channel names. Credentials come from
# ship's config file or SHIP_R2_ENDPOINT, SHIP_R2_ACCESS_KEY_ID and
# SHIP_R2_SECRET_ACCESS_KEY (Read & Write token); the bucket defaults to `ship`.
#
# The publish workflows run both targets from the workflow's own commit
# (`make -f .ship-tools/Makefile … SHIP_TEMPLATES=.ship-tools/deploy/ship`), so
# a hotfix from a release branch cut before ship still publishes.
CHANNELS       ?=
comma          := ,
SHIP_DIST      := dist/ship
SHIP_BIN_SRC   ?= release-out
SHIP_TEMPLATES ?= deploy/ship
SHIP_BINARIES  := econumo-linux-amd64 econumo-linux-arm64
SHIP_VERSION_FLAG  = $(if $(filter-out dev,$(VERSION)),--version $(VERSION))
SHIP_CHANNELS_FLAG = $(if $(strip $(CHANNELS)),--channels $(strip $(CHANNELS)))

# What ship publishes is an official build: it sends product analytics, and
# the staged binary is booted to prove it (also binaries reused through
# SHIP_SKIP_BUILD). The check script sits next to this Makefile, which in CI
# is the workflow's own sparse checkout.
SHIP_TOOLS_DIR := $(dir $(lastword $(MAKEFILE_LIST)))
ship-dist: override ANALYTICS_STAMP = on
ship-dist: $(if $(SHIP_SKIP_BUILD),,release-binaries)
	$(if $(SHIP_SKIP_BUILD),,rm -rf "$(SHIP_DIST)")
	mkdir -p "$(SHIP_DIST)"
	@for f in $(SHIP_BINARIES); do \
		if [ -f "$(SHIP_BIN_SRC)/$$f" ]; then cp "$(SHIP_BIN_SRC)/$$f" "$(SHIP_DIST)/$$f" || exit 1; fi; \
		test -f "$(SHIP_DIST)/$$f" || { echo "ship-dist: $$f missing (make release-binaries, or put it in $(SHIP_DIST)/)"; exit 1; }; \
	done
	cp "$(SHIP_TEMPLATES)/econumo.service" "$(SHIP_TEMPLATES)/econumo.env.example" "$(SHIP_DIST)/"
	@if [ "$$(uname -s)-$$(uname -m)" = "Linux-x86_64" ]; then \
		bash "$(SHIP_TOOLS_DIR).github/scripts/check-analytics-build.sh" "$(SHIP_DIST)/econumo-linux-amd64"; \
	else \
		echo "ship-dist: not on linux/amd64, analytics stamp not checked"; \
	fi

ship-publish:
	@test -n "$(SHIP_VERSION_FLAG)$(SHIP_CHANNELS_FLAG)" || \
		{ echo "ship-publish: set VERSION=vX.Y.Z and/or CHANNELS=latest|dev (VERSION=dev needs CHANNELS)"; exit 1; }
	@test -n "$(SHIP_VERSION_FLAG)" -o -z "$(filter latest,$(subst $(comma), ,$(CHANNELS)))" || \
		{ echo "ship-publish: CHANNELS=latest needs a release VERSION=vX.Y.Z"; exit 1; }
	@test -d "$(SHIP_DIST)" || { echo "ship-publish: $(SHIP_DIST)/ missing, run make ship-dist first"; exit 1; }
	ship publish econumo --path "$(SHIP_DIST)" $(SHIP_VERSION_FLAG) $(SHIP_CHANNELS_FLAG)
