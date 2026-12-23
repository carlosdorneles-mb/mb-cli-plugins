PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64

.PHONY: release test catalog-check catalog-hash catalog-outdated catalog-update
# The CI runs release before it tags a version, so a catalog that fails the
# check never reaches a tag: one bad file would break every command for
# everyone, and mb plugins validate knows nothing about catalog/.
release: catalog-check
	@for p in $(PLATFORMS); do \
	  os=$${p%/*}; arch=$${p#*/}; \
	  GOOS=$$os GOARCH=$$arch CGO_ENABLED=0 \
	    go build -trimpath -ldflags="-s -w" -o bin/software-$$os-$$arch . || exit 1; \
	done

test:
	go test ./...

catalog-check:
	go test -count=1 ./internal/catalog -run '^TestShippedCatalogIsValid$$'

# Prints the sha256 of an https URL, to paste into a catalog file: make catalog-hash URL=https://...
# tools/ is never built into bin/: release only builds the plugin's main package.
catalog-hash:
	@test -n "$(URL)" || { echo "usage: make catalog-hash URL=<https-url>" >&2; exit 2; }
	@go run ./tools/cataloghash "$(URL)"

# Compares each recommended version with the newest one the vendor publishes.
# Exits 1 only when a source did not answer.
catalog-outdated:
	@go run ./tools/catalogversions catalog

# Moves one software to the newest version, when every download matches the
# hash the vendor publishes: make catalog-update NAME=jq
catalog-update:
	@test -n "$(NAME)" || { echo "usage: make catalog-update NAME=<software>" >&2; exit 2; }
	@go run ./tools/catalogversions catalog "$(NAME)"
